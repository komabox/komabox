package p2p

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/store"
)

// ScanResult summarizes a scan/adopt pass over PermanentStorageDir.
type ScanResult struct {
	ScannedTorrents int `json:"scannedTorrents"`
	AdoptedEntries  int `json:"adoptedEntries"`
}

// ScanPermanentStorage scans PermanentStorageDir for .torrent files and existing folders/archives
// placed by external torrent clients, adopting them for immediate streaming and seeding.
func (m *Manager) ScanPermanentStorage(ctx context.Context) (ScanResult, error) {
	var res ScanResult
	if !m.cfg.HasPermanentStorage() {
		return res, nil
	}
	root := m.cfg.PermanentStorageDir
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return res, err
	}

	now := time.Now().UTC().Unix()

	// First pass: adopt any .torrent files in PermanentStorageDir so Komabox seeds and tracks exact infohashes.
	for _, ent := range entries {
		if ent.IsDir() || strings.ToLower(filepath.Ext(ent.Name())) != ".torrent" {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(root, ent.Name()))
		if readErr != nil {
			continue
		}
		mi, decErr := nyaa.DecodeMetainfo(raw)
		if decErr != nil {
			continue
		}
		res.ScannedTorrents++

		title := mi.Name
		if title == "" {
			title = strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
		}
		_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{{
			InfoHash:    mi.InfoHash,
			Title:       title,
			RawMetainfo: raw,
			Size:        mi.TotalSize,
			UpdatedAt:   now,
		}})
		var fileRecs []store.TorrentFileRecord
		for _, f := range mi.Files {
			fileRecs = append(fileRecs, store.TorrentFileRecord{
				InfoHash:         mi.InfoHash,
				FileIndex:        f.Index,
				Path:             f.Path,
				Size:             f.Size,
				ParsedVolume:     f.Meta.Volume,
				ParsedChapter:    f.Meta.Chapter,
				GroupName:        f.Meta.Group,
				NormalizedSeries: f.Meta.NormalizedTitle,
				IsArchive:        f.IsArchive,
			})
		}
		if len(fileRecs) > 0 {
			_ = m.store.ReplaceTorrentFiles(ctx, mi.InfoHash, fileRecs)
		}

		// Attach to BitTorrent client for seeding if its payload exists under root.
		payloadPath := filepath.Join(root, mi.Name)
		if _, statErr := os.Stat(payloadPath); statErr == nil {
			allIndices := make([]int, len(mi.Files))
			for i := range mi.Files {
				allIndices[i] = i
			}
			_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
				InfoHash:      mi.InfoHash,
				State:         "seeding",
				StorageTier:   config.StorageTierPermanent,
				StoragePath:   payloadPath,
				External:      true,
				SelectedFiles: allIndices,
				BytesDone:     mi.TotalSize,
				LastAccessed:  now,
				CompletedAt:   now,
			})
			_, _ = m.addOrGetTorrent(ctx, mi.InfoHash, "", raw)
			res.AdoptedEntries++
		}
	}

	// Second pass: match top-level folders or archive files against known SQLite torrents,
	// or register synthetic local-only records so external library folders are immediately browsable/streamable.
	knownTorrents, _ := m.store.ListRecentTorrents(ctx, 1000)
	byNormTitle := make(map[string]store.TorrentRecord, len(knownTorrents))
	for _, t := range knownTorrents {
		norm := nyaa.NormalizeTitle(t.Title)
		if norm != "" {
			if _, exists := byNormTitle[norm]; !exists {
				byNormTitle[norm] = t
			}
		}
		byNormTitle[strings.ToLower(strings.TrimSpace(t.Title))] = t
	}

	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") || strings.ToLower(filepath.Ext(name)) == ".torrent" {
			continue
		}
		fullPath := filepath.Join(root, name)
		if !ent.IsDir() && !nyaa.IsArchiveFormat(filepath.Ext(name)) {
			continue
		}

		if existing, ok := matchExistingTorrent(name, byNormTitle); ok {
			if cur, _ := m.store.GetP2PTorrent(ctx, existing.InfoHash); cur == nil {
				_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
					InfoHash:     existing.InfoHash,
					State:        "completed",
					StorageTier:  config.StorageTierPermanent,
					StoragePath:  fullPath,
					External:     true,
					BytesDone:    existing.Size,
					LastAccessed: now,
					CompletedAt:  now,
				})
				res.AdoptedEntries++
			}
			continue
		}

		// No Nyaa record matched yet: adopt as a local external torrent entry keyed deterministically by path.
		syntheticHash := syntheticInfoHash(fullPath)
		if cur, _ := m.store.GetP2PTorrent(ctx, syntheticHash); cur != nil {
			continue
		}
		files, totalSize := scanLocalEntryFiles(syntheticHash, fullPath, ent.IsDir())
		if len(files) == 0 {
			continue
		}
		_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{{
			InfoHash:  syntheticHash,
			Title:     strings.TrimSuffix(name, filepath.Ext(name)),
			Category:  nyaa.CategoryEnglish,
			Size:      totalSize,
			UpdatedAt: now,
		}})
		_ = m.store.ReplaceTorrentFiles(ctx, syntheticHash, files)
		_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
			InfoHash:     syntheticHash,
			State:        "completed",
			StorageTier:  config.StorageTierPermanent,
			StoragePath:  fullPath,
			External:     true,
			BytesDone:    totalSize,
			LastAccessed: now,
			CompletedAt:  now,
		})
		res.AdoptedEntries++
	}

	return res, nil
}

func matchExistingTorrent(entryName string, byNorm map[string]store.TorrentRecord) (store.TorrentRecord, bool) {
	if rec, ok := byNorm[strings.ToLower(strings.TrimSpace(entryName))]; ok {
		return rec, true
	}
	base := strings.TrimSuffix(entryName, filepath.Ext(entryName))
	if rec, ok := byNorm[strings.ToLower(strings.TrimSpace(base))]; ok {
		return rec, true
	}
	if rec, ok := byNorm[nyaa.NormalizeTitle(base)]; ok {
		return rec, true
	}
	return store.TorrentRecord{}, false
}

func syntheticInfoHash(fullPath string) string {
	sum := sha1.Sum([]byte("komabox-external:" + filepath.Clean(fullPath)))
	return hex.EncodeToString(sum[:])
}

func scanLocalEntryFiles(infoHash, fullPath string, isDir bool) ([]store.TorrentFileRecord, int64) {
	if !isDir {
		st, err := os.Stat(fullPath)
		if err != nil {
			return nil, 0
		}
		f := nyaa.BuildTorrentFile(0, filepath.Base(fullPath), filepath.Base(fullPath), st.Size())
		return []store.TorrentFileRecord{{
			InfoHash:         infoHash,
			FileIndex:        0,
			Path:             f.Path,
			Size:             f.Size,
			ParsedVolume:     f.Meta.Volume,
			ParsedChapter:    f.Meta.Chapter,
			GroupName:        f.Meta.Group,
			NormalizedSeries: f.Meta.NormalizedTitle,
			IsArchive:        f.IsArchive,
		}}, st.Size()
	}

	rootName := filepath.Base(fullPath)
	var recs []store.TorrentFileRecord
	var total int64
	idx := 0
	_ = filepath.WalkDir(fullPath, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(fullPath, p)
		if relErr != nil {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		f := nyaa.BuildTorrentFile(idx, slashRel, rootName, info.Size())
		if !f.IsArchive && !f.IsImage {
			return nil
		}
		total += f.Size
		recs = append(recs, store.TorrentFileRecord{
			InfoHash:         infoHash,
			FileIndex:        idx,
			Path:             slashRel,
			Size:             f.Size,
			ParsedVolume:     f.Meta.Volume,
			ParsedChapter:    f.Meta.Chapter,
			GroupName:        f.Meta.Group,
			NormalizedSeries: f.Meta.NormalizedTitle,
			IsArchive:        f.IsArchive,
		})
		idx++
		return nil
	})
	return recs, total
}

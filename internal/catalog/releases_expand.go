// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

func (s *Service) ensureTorrentFiles(ctx context.Context, t store.TorrentRecord) ([]store.TorrentFileRecord, error) {
	has, err := s.store.HasTorrentFiles(ctx, t.InfoHash)
	if err == nil && has {
		files, err := s.store.GetTorrentFiles(ctx, t.InfoHash)
		if err != nil {
			return nil, err
		}
		if len(files) > largeTorrentMaxFiles {
			return nil, ErrTorrentTooLarge
		}
		return files, nil
	}

	var mi *nyaa.Metainfo
	var raw []byte
	if len(t.RawMetainfo) > 0 {
		mi, err = nyaa.DecodeMetainfo(t.RawMetainfo)
		raw = t.RawMetainfo
	} else if s.nyaa != nil && t.NyaaID > 0 {
		torrentURL := fmt.Sprintf("/download/%d.torrent", t.NyaaID)
		mi, raw, err = s.nyaa.FetchMetainfo(ctx, torrentURL)
	}
	if err != nil || mi == nil {
		if err != nil {
			logger.WarnContext(ctx, "failed to inspect torrent file list", "infoHash", t.InfoHash, "nyaaId", t.NyaaID, "err", err)
		}
		return nil, err
	}
	if len(mi.Files) > largeTorrentMaxFiles {
		return nil, ErrTorrentTooLarge
	}

	fileRecs := storage.TorrentFileRecordsFromMetainfo(t.InfoHash, mi.Files)
	if tooManyReleaseUnits(discoverReleaseUnits(t, fileRecs)) {
		return nil, ErrTorrentTooLarge
	}

	if len(raw) > 0 && len(t.RawMetainfo) == 0 {
		_ = s.store.SaveTorrentMetainfo(ctx, t.InfoHash, raw)
	}

	if len(fileRecs) > 0 {
		_ = s.store.ReplaceTorrentFiles(ctx, t.InfoHash, fileRecs)
	}
	return fileRecs, nil
}

// prefetchTorrentFiles inspects uninspected torrents concurrently using a bounded worker pool.
func (s *Service) prefetchTorrentFiles(
	ctx context.Context,
	torrents []store.TorrentRecord,
	alreadyInspected map[string]bool,
) (map[string][]store.TorrentFileRecord, map[string]bool) {
	var toFetch []store.TorrentRecord
	for _, t := range torrents {
		if isLargeTorrentSize(t.Size) {
			continue
		}
		if !alreadyInspected[t.InfoHash] {
			toFetch = append(toFetch, t)
		}
	}
	if len(toFetch) <= 1 {
		return nil, nil
	}

	startedAt := time.Now()
	workers := min(maxInspectConcurrency, len(toFetch))
	jobs := make(chan store.TorrentRecord, len(toFetch))
	for _, t := range toFetch {
		jobs <- t
	}
	close(jobs)

	var (
		mu          sync.Mutex
		wg          sync.WaitGroup
		results     = make(map[string][]store.TorrentFileRecord, len(toFetch))
		tooLargeSet = make(map[string]bool)
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range jobs {
				if ctx.Err() != nil {
					return
				}
				files, err := s.ensureTorrentFiles(ctx, t)
				if err == nil && len(files) > 0 {
					mu.Lock()
					results[t.InfoHash] = files
					mu.Unlock()
					continue
				}
				if errors.Is(err, ErrTorrentTooLarge) {
					mu.Lock()
					tooLargeSet[t.InfoHash] = true
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	logger.DebugContext(ctx, "parallel torrent inspection completed",
		"requested", len(toFetch),
		"inspected", len(results),
		"tooLarge", len(tooLargeSet),
		"workers", workers,
		"durationMs", time.Since(startedAt).Milliseconds(),
	)
	return results, tooLargeSet
}

func (s *Service) expandFilesToReleases(
	ctx context.Context,
	t store.TorrentRecord,
	files []store.TorrentFileRecord,
	avail string,
	filterNorms map[string]struct{},
) []ReleaseItem {
	discovered := discoverReleaseUnits(t, files)
	if tooManyReleaseUnits(discovered) {
		return nil
	}
	torrentMeta := discovered.torrentMeta
	isMultiSeries := discovered.isMultiSeries
	includeSeriesTitle := isMultiSeries && len(filterNorms) == 0

	overrides, err := s.store.ListReleaseOverrides(ctx, t.InfoHash)
	if err != nil {
		logger.WarnContext(ctx, "failed to load release overrides", "infoHash", t.InfoHash, "err", err)
		overrides = map[string]store.ReleaseOverrideRecord{}
	}

	items := make([]ReleaseItem, 0)
	for _, u := range discovered.archives {
		if len(filterNorms) > 0 {
			if _, ok := filterNorms[u.SeriesNorm]; !ok {
				continue
			}
		}

		f := u.File
		fileMeta := u.Meta
		group := firstNonEmpty(fileMeta.Group, u.DirGroup, torrentMeta.Group, f.GroupName)
		edition := firstNonEmpty(fileMeta.Edition, torrentMeta.Edition)
		parsedVol, parsedChap := archiveUnitParsedNumbers(u, torrentMeta, isMultiSeries)
		vol, chap := applyReleaseOverride(parsedVol, parsedChap, overrides[u.ReleaseKey])

		tok, err := EncodeReleaseToken(ReleaseTokenPayload{
			InfoHash:  t.InfoHash,
			FileIndex: f.FileIndex,
			Torrent:   t.Title,
		})
		if err != nil {
			continue
		}

		titleSeries := ""
		if includeSeriesTitle {
			titleSeries = u.SeriesName
		}
		title := formatMultiSeriesReleaseTitle(path.Base(f.Path), titleSeries, u.SeriesNorm, vol, chap, edition, group)

		itemAvail, itemProg := s.resolveReleaseAvailability(ctx, t.InfoHash, f.FileIndex, "", avail)
		items = append(items, ReleaseItem{
			ReleaseToken:     tok,
			NyaaID:           t.NyaaID,
			InfoHash:         t.InfoHash,
			FileIndex:        f.FileIndex,
			FilePath:         f.Path,
			SeriesTitle:      titleSeries,
			Title:            title,
			TorrentTitle:     t.Title,
			Group:            group,
			Edition:          edition,
			Volume:           vol,
			Chapter:          chap,
			VolumeNumber:     parseNumberOrNegOne(vol),
			ChapterNumber:    chapterNumberForRelease(vol, chap),
			Category:         t.Category,
			Size:             f.Size,
			TorrentSize:      t.Size,
			Seeders:          t.Seeders,
			Leechers:         t.Leechers,
			Completed:        t.Completed,
			PublishedAt:      t.PublishedAt,
			Availability:     itemAvail,
			DownloadProgress: itemProg,
			Format:           strings.TrimPrefix(strings.ToLower(path.Ext(f.Path)), "."),
		})
	}

	for _, u := range discovered.folders {
		if len(filterNorms) > 0 {
			if _, ok := filterNorms[u.SeriesNorm]; !ok {
				continue
			}
		}

		label := u.Path
		if label == "." || label == "" {
			label = t.Title
		}
		pm := u.Meta
		group := firstNonEmpty(pm.Group, u.DirGroup, torrentMeta.Group)
		edition := firstNonEmpty(pm.Edition, torrentMeta.Edition)
		parsedVol, parsedChap := folderUnitParsedNumbers(u, torrentMeta, isMultiSeries)
		vol, chap := applyReleaseOverride(parsedVol, parsedChap, overrides[u.ReleaseKey])

		tok, err := EncodeReleaseToken(ReleaseTokenPayload{
			InfoHash:  t.InfoHash,
			FileIndex: u.FileIndex,
			DirPrefix: u.Path,
			Torrent:   t.Title,
		})
		if err != nil {
			continue
		}

		titleSeries := ""
		if includeSeriesTitle {
			titleSeries = u.SeriesName
		}
		title := fmt.Sprintf("%s (%d pages)", formatMultiSeriesReleaseTitle(path.Base(label), titleSeries, u.SeriesNorm, vol, chap, edition, group), u.PageCount)

		itemAvail, itemProg := s.resolveReleaseAvailability(ctx, t.InfoHash, u.FileIndex, u.Path, avail)
		items = append(items, ReleaseItem{
			ReleaseToken:     tok,
			NyaaID:           t.NyaaID,
			InfoHash:         t.InfoHash,
			FileIndex:        u.FileIndex,
			FilePath:         u.Path,
			SeriesTitle:      titleSeries,
			Title:            title,
			TorrentTitle:     t.Title,
			Group:            group,
			Edition:          edition,
			Volume:           vol,
			Chapter:          chap,
			VolumeNumber:     parseNumberOrNegOne(vol),
			ChapterNumber:    chapterNumberForRelease(vol, chap),
			Category:         t.Category,
			Size:             u.Size,
			TorrentSize:      t.Size,
			Seeders:          t.Seeders,
			Leechers:         t.Leechers,
			Completed:        t.Completed,
			PublishedAt:      t.PublishedAt,
			Availability:     itemAvail,
			DownloadProgress: itemProg,
			Format:           "dir",
		})
	}

	// When metainfo has been inspected (len(files) > 0) and yielded no supported comic archives
	// or image directories (e.g. an EPUB-only light novel torrent), return empty instead of falling
	// back to releaseFromTorrentOnly.
	return items
}

func formatMultiSeriesReleaseTitle(fallback, seriesTitle, seriesNorm, vol, chap, edition, group string) string {
	base := formatReleaseTitle(fallback, vol, chap, edition, group)
	if seriesTitle == "" {
		return base
	}
	if vol != "" || chap != "" || edition != "" {
		return seriesTitle + " — " + base
	}
	if seriesNorm != "" && strings.Contains(nyaa.NormalizeTitle(base), seriesNorm) {
		return base
	}
	return seriesTitle + " — " + base
}

func (s *Service) releaseFromTorrentOnly(ctx context.Context, t store.TorrentRecord, avail string) (ReleaseItem, bool) {
	pm := nyaa.ParseTitleWithCategory(t.Title, t.Category)
	if isDisregardedRelease(pm) {
		return ReleaseItem{}, false
	}
	tok, err := EncodeReleaseToken(ReleaseTokenPayload{
		InfoHash:  t.InfoHash,
		FileIndex: 0,
		Torrent:   t.Title,
	})
	if err != nil {
		return ReleaseItem{}, false
	}
	itemAvail, itemProg := s.resolveReleaseAvailability(ctx, t.InfoHash, 0, "", avail)
	return ReleaseItem{
		ReleaseToken:     tok,
		NyaaID:           t.NyaaID,
		InfoHash:         t.InfoHash,
		FileIndex:        0,
		Title:            formatReleaseTitle(t.Title, pm.Volume, pm.Chapter, pm.Edition, pm.Group),
		TorrentTitle:     t.Title,
		Group:            pm.Group,
		Edition:          pm.Edition,
		Volume:           pm.Volume,
		Chapter:          pm.Chapter,
		VolumeNumber:     parseNumberOrNegOne(pm.Volume),
		ChapterNumber:    chapterNumberForRelease(pm.Volume, pm.Chapter),
		Category:         t.Category,
		Size:             t.Size,
		TorrentSize:      t.Size,
		Seeders:          t.Seeders,
		Leechers:         t.Leechers,
		Completed:        t.Completed,
		PublishedAt:      t.PublishedAt,
		Availability:     itemAvail,
		DownloadProgress: itemProg,
		Format:           pm.Format,
	}, true
}

func (s *Service) resolveReleaseAvailability(
	ctx context.Context,
	infoHash string,
	fileIndex int,
	dirPrefix, defaultAvail string,
) (avail string, progress float64) {
	if s.local != nil {
		ls := s.local.CheckReleaseAvailability(ctx, infoHash, fileIndex, dirPrefix)
		switch ls.Availability {
		case AvailLocal:
			return AvailLocal, 0
		case AvailDownloading:
			return AvailDownloading, ls.Progress
		}
	}
	return defaultAvail, 0
}

func classifyFallbackAvailability(t store.TorrentRecord, isDebridCached bool) string {
	if isDebridCached {
		return AvailDebridCached
	}
	if t.Seeders > 0 {
		return AvailP2PSeeded
	}
	return AvailUncached
}

func availabilityRank(avail string) int {
	switch avail {
	case AvailLocal:
		return 0
	case AvailDebridCached:
		return 1
	case AvailDownloading:
		return 2
	case AvailP2PSeeded:
		return 3
	default:
		return 4
	}
}

func isChapterRelease(item ReleaseItem) bool {
	return item.Chapter != "" || item.ChapterNumber >= 0
}

func isVolumeRelease(item ReleaseItem) bool {
	return !isChapterRelease(item) && (item.Volume != "" || item.VolumeNumber >= 0)
}

func hasVolumeRelease(items []ReleaseItem) bool {
	for _, item := range items {
		if isVolumeRelease(item) {
			return true
		}
	}
	return false
}

func filterOutChapterReleases(items []ReleaseItem) []ReleaseItem {
	out := make([]ReleaseItem, 0, len(items))
	for _, item := range items {
		if isChapterRelease(item) {
			continue
		}
		out = append(out, item)
	}
	return out
}

type releaseDedupKey struct {
	isChapter bool
	number    float64
}

func dedupReleases(items []ReleaseItem) []ReleaseItem {
	// Releases are scoped to one series, so key by release type (volume vs chapter)
	// and number only. SeriesTitle is empty for single-series torrents and would
	// otherwise prevent matching.
	bestIdx := make(map[releaseDedupKey]int)
	out := make([]ReleaseItem, 0, len(items))

	for _, item := range items {
		isChapter := isChapterRelease(item)
		var key releaseDedupKey
		if isChapter {
			if item.ChapterNumber < 0 {
				out = append(out, item)
				continue
			}
			key = releaseDedupKey{isChapter: true, number: item.ChapterNumber}
		} else {
			if item.VolumeNumber < 0 {
				out = append(out, item)
				continue
			}
			key = releaseDedupKey{isChapter: false, number: item.VolumeNumber}
		}
		idx, exists := bestIdx[key]
		if !exists {
			bestIdx[key] = len(out)
			out = append(out, item)
			continue
		}
		if prefersReleaseCandidate(item, out[idx]) {
			out[idx] = item
		}
	}
	return out
}

func isCompilationRelease(item ReleaseItem) bool {
	return strings.EqualFold(strings.TrimSpace(item.Edition), "Compilation")
}

func prefersReleaseCandidate(candidate, current ReleaseItem) bool {
	// Prefer a regular release over a Compilation edition for the same volume/chapter.
	if isCompilationRelease(candidate) != isCompilationRelease(current) {
		return !isCompilationRelease(candidate)
	}
	if ra, rb := availabilityRank(candidate.Availability), availabilityRank(current.Availability); ra != rb {
		return ra < rb
	}
	if candidate.Seeders != current.Seeders {
		return candidate.Seeders > current.Seeders
	}
	return candidate.PublishedAt > current.PublishedAt
}

// sortReleases orders releases by canonical availability/reading metadata:
// available releases first, uncached last; within each bucket chapter desc,
// volume desc, newest published release desc, then availability rank, seeders,
// and same-torrent fileIndex; remaining ties preserve expansion order.
func sortReleases(items []ReleaseItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.SeriesTitle != b.SeriesTitle {
			if a.SeriesTitle == "" || b.SeriesTitle == "" {
				return a.SeriesTitle != ""
			}
			la, lb := strings.ToLower(a.SeriesTitle), strings.ToLower(b.SeriesTitle)
			if la != lb {
				return la < lb
			}
		}
		aUncached := a.Availability == AvailUncached
		bUncached := b.Availability == AvailUncached
		if aUncached != bUncached {
			return !aUncached
		}
		if a.ChapterNumber != b.ChapterNumber {
			return a.ChapterNumber > b.ChapterNumber
		}
		if a.VolumeNumber != b.VolumeNumber {
			return a.VolumeNumber > b.VolumeNumber
		}
		if a.PublishedAt != b.PublishedAt {
			return a.PublishedAt > b.PublishedAt
		}
		if ra, rb := availabilityRank(a.Availability), availabilityRank(b.Availability); ra != rb {
			return ra < rb
		}
		if a.Seeders != b.Seeders {
			return a.Seeders > b.Seeders
		}
		if a.InfoHash == b.InfoHash && a.FileIndex != b.FileIndex {
			return a.FileIndex < b.FileIndex
		}
		return false
	})
}

func chapterNumberForRelease(vol, chap string) float64 {
	// Volume-only releases keep chapter_number = -1 so Vol. 1 never collides with Ch. 1.
	if chap == "" {
		return -1
	}
	return parseNumberOrNegOne(chap)
}

func parseNumberOrNegOne(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return -1
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return -1
	}
	return v
}

func formatReleaseTitle(fallback, vol, chap, edition, group string) string {
	var parts []string
	if vol != "" {
		parts = append(parts, "Vol. "+vol)
	}
	if chap != "" {
		parts = append(parts, "Ch. "+chap)
	}
	if len(parts) == 0 && edition == "" {
		return fallback
	}
	if edition != "" {
		if len(parts) > 0 {
			parts = append(parts, "("+edition+")")
		} else {
			parts = append(parts, edition)
		}
	}
	label := strings.Join(parts, " ")
	if group != "" {
		label += " [" + group + "]"
	}
	return label
}

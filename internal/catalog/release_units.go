// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

var (
	// ErrTorrentNotFound reports a missing torrent record.
	ErrTorrentNotFound = errors.New("torrent not found")
	// ErrReleaseUnitNotFound reports an unknown release unit key for a torrent.
	ErrReleaseUnitNotFound = errors.New("release unit not found")
)

var releaseUnitNumberRe = regexp.MustCompile(`^\d{1,4}(?:\.\d{1,2})?$`)

var nonSeriesFolderNorms = map[string]bool{
	"extra": true, "extras": true, "bonus": true, "omake": true,
	"special": true, "specials": true, "cover": true, "covers": true,
	"art": true, "artbook": true, "artbooks": true,
}

// ReleaseUnit describes one archive file or loose-image chapter folder with its
// parser-derived numbers, explicit overrides, and effective numbers.
type ReleaseUnit struct {
	ReleaseKey         string `json:"releaseKey"`
	Path               string `json:"path"`
	Kind               string `json:"kind"`
	FileIndex          int    `json:"fileIndex"`
	PageCount          int    `json:"pageCount,omitempty"`
	Size               int64  `json:"size"`
	Volume             string `json:"volume"`
	Chapter            string `json:"chapter"`
	ParsedVolume       string `json:"parsedVolume"`
	ParsedChapter      string `json:"parsedChapter"`
	VolumeOverride     string `json:"volumeOverride"`
	ChapterOverride    string `json:"chapterOverride"`
	VolumeOverrideSet  bool   `json:"volumeOverrideSet"`
	ChapterOverrideSet bool   `json:"chapterOverrideSet"`
}

// ReleaseUnitsResponse is the admin API payload for a torrent's release units.
type ReleaseUnitsResponse struct {
	InfoHash string        `json:"infoHash"`
	Units    []ReleaseUnit `json:"units"`
	Large    bool          `json:"large,omitempty"`
}

type releaseUnitInternal struct {
	ReleaseKey string
	Path       string
	Kind       string
	FileIndex  int
	PageCount  int
	Size       int64
	File       store.TorrentFileRecord
	Meta       nyaa.ReleaseMeta
	SeriesName string
	SeriesNorm string
	DirGroup   string
}

type discoveredReleaseUnits struct {
	torrentMeta   nyaa.ReleaseMeta
	archives      []releaseUnitInternal
	folders       []releaseUnitInternal
	isMultiSeries bool
}

func archiveReleaseKey(fileIndex int) string {
	return fmt.Sprintf("file:%d", fileIndex)
}

func folderReleaseKey(dir string) string {
	return "dir:" + dir
}

func discoverReleaseUnits(t store.TorrentRecord, files []store.TorrentFileRecord) discoveredReleaseUnits {
	torrentMeta := nyaa.ParseTitleWithCategory(t.Title, t.Category)
	rootHint := ""
	if torrentMeta.SeriesTitle != "" {
		rootHint = t.Title
	}

	var archives []releaseUnitInternal
	dirs := make(map[string]*releaseUnitInternal)
	var dirOrder []string
	distinctNorms := make(map[string]struct{})
	recordNorm := func(norm string) {
		if norm != "" && !nonSeriesFolderNorms[norm] {
			distinctNorms[norm] = struct{}{}
		}
	}

	for _, f := range files {
		if f.IsArchive {
			fileMeta := nyaa.ParseTitle(path.Base(f.Path))
			seriesName, seriesNorm, dirGroup := nyaa.ResolvePathSeriesMeta(f.Path, rootHint, fileMeta)
			if seriesNorm == "" && f.NormalizedSeries != "" {
				seriesNorm = f.NormalizedSeries
			}
			recordNorm(seriesNorm)
			archives = append(archives, releaseUnitInternal{
				ReleaseKey: archiveReleaseKey(f.FileIndex),
				Path:       f.Path,
				Kind:       "archive",
				FileIndex:  f.FileIndex,
				Size:       f.Size,
				File:       f,
				Meta:       fileMeta,
				SeriesName: seriesName,
				SeriesNorm: seriesNorm,
				DirGroup:   dirGroup,
			})
			continue
		}

		if nyaa.IsImagePath(f.Path) {
			dir := path.Dir(f.Path)
			b, ok := dirs[dir]
			if !ok {
				label := dir
				if label == "." || label == "" {
					label = t.Title
				}
				pm := nyaa.ParseTitle(path.Base(label))
				seriesName, seriesNorm, dirGroup := nyaa.ResolvePathSeriesMeta(dir+"/page.jpg", rootHint, pm)
				if dir == "." || dir == "" {
					seriesName = torrentMeta.SeriesTitle
					seriesNorm = torrentMeta.NormalizedTitle
				}
				recordNorm(seriesNorm)
				b = &releaseUnitInternal{
					ReleaseKey: folderReleaseKey(dir),
					Path:       dir,
					Kind:       "folder",
					FileIndex:  f.FileIndex,
					Meta:       pm,
					SeriesName: seriesName,
					SeriesNorm: seriesNorm,
					DirGroup:   dirGroup,
				}
				dirs[dir] = b
				dirOrder = append(dirOrder, dir)
			}
			b.Size += f.Size
			b.PageCount++
		}
	}

	folders := make([]releaseUnitInternal, 0, len(dirOrder))
	for _, dir := range dirOrder {
		folders = append(folders, *dirs[dir])
	}
	isMultiSeries := torrentMeta.SeriesTitle == ""
	if !isMultiSeries && len(distinctNorms) > 1 {
		rootNorm := torrentMeta.NormalizedTitle
		prefix := rootNorm + " "
		allUnderRoot := rootNorm != ""
		for norm := range distinctNorms {
			if norm != rootNorm && !strings.HasPrefix(norm, prefix) {
				allUnderRoot = false
				break
			}
		}
		isMultiSeries = !allUnderRoot
	}
	return discoveredReleaseUnits{
		torrentMeta:   torrentMeta,
		archives:      archives,
		folders:       folders,
		isMultiSeries: isMultiSeries,
	}
}

func archiveUnitParsedNumbers(u releaseUnitInternal, torrentMeta nyaa.ReleaseMeta, isMultiSeries bool) (string, string) {
	vol := firstNonEmpty(u.File.ParsedVolume, u.Meta.Volume)
	chap := firstNonEmpty(u.File.ParsedChapter, u.Meta.Chapter)
	if vol == "" && chap == "" && !torrentMeta.IsBatch && !isMultiSeries {
		vol = torrentMeta.Volume
		chap = torrentMeta.Chapter
	}
	return vol, chap
}

func folderUnitParsedNumbers(u releaseUnitInternal, torrentMeta nyaa.ReleaseMeta, isMultiSeries bool) (string, string) {
	vol := u.Meta.Volume
	chap := u.Meta.Chapter
	if !isMultiSeries {
		vol = firstNonEmpty(vol, torrentMeta.Volume)
		chap = firstNonEmpty(chap, torrentMeta.Chapter)
	}
	return vol, chap
}

func applyReleaseOverride(parsedVol, parsedChap string, override store.ReleaseOverrideRecord) (string, string) {
	vol, chap := parsedVol, parsedChap
	if override.VolumeSet {
		vol = override.VolumeOverride
	}
	if override.ChapterSet {
		chap = override.ChapterOverride
	}
	return vol, chap
}

func makeReleaseUnit(u releaseUnitInternal, parsedVol, parsedChap string, override store.ReleaseOverrideRecord) ReleaseUnit {
	vol, chap := applyReleaseOverride(parsedVol, parsedChap, override)
	return ReleaseUnit{
		ReleaseKey:         u.ReleaseKey,
		Path:               u.Path,
		Kind:               u.Kind,
		FileIndex:          u.FileIndex,
		PageCount:          u.PageCount,
		Size:               u.Size,
		Volume:             vol,
		Chapter:            chap,
		ParsedVolume:       parsedVol,
		ParsedChapter:      parsedChap,
		VolumeOverride:     strings.TrimSpace(override.VolumeOverride),
		ChapterOverride:    strings.TrimSpace(override.ChapterOverride),
		VolumeOverrideSet:  override.VolumeSet,
		ChapterOverrideSet: override.ChapterSet,
	}
}

// ListReleaseUnits returns the archive/folder release units for a torrent, with
// parsed metadata and any saved overrides.
func (s *Service) ListReleaseUnits(ctx context.Context, infoHash string) ([]ReleaseUnit, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return nil, errors.New("infoHash is required")
	}
	rec, err := s.store.GetTorrentByInfoHash(ctx, hash)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, ErrTorrentNotFound
	}
	if isLargeTorrentSize(rec.Size) {
		return nil, ErrTorrentTooLarge
	}
	files, err := s.ensureTorrentFiles(ctx, *rec)
	if err != nil {
		return nil, err
	}
	overrides, err := s.store.ListReleaseOverrides(ctx, hash)
	if err != nil {
		return nil, err
	}
	discovered := discoverReleaseUnits(*rec, files)
	if tooManyReleaseUnits(discovered) {
		return nil, ErrTorrentTooLarge
	}
	units := make([]ReleaseUnit, 0, len(discovered.archives)+len(discovered.folders))
	for _, u := range discovered.archives {
		parsedVol, parsedChap := archiveUnitParsedNumbers(u, discovered.torrentMeta, discovered.isMultiSeries)
		units = append(units, makeReleaseUnit(u, parsedVol, parsedChap, overrides[u.ReleaseKey]))
	}
	for _, u := range discovered.folders {
		parsedVol, parsedChap := folderUnitParsedNumbers(u, discovered.torrentMeta, discovered.isMultiSeries)
		units = append(units, makeReleaseUnit(u, parsedVol, parsedChap, overrides[u.ReleaseKey]))
	}
	return units, nil
}

func validateReleaseUnitNumber(kind, value string) error {
	if value == "" {
		return nil
	}
	if !releaseUnitNumberRe.MatchString(value) {
		return fmt.Errorf("%s must be a non-negative number (up to 2 decimals)", kind)
	}
	return nil
}

// UpdateReleaseUnitOverride saves or clears explicit volume/chapter overrides for
// one release unit. A nil field falls back to parser-derived metadata; an empty
// string explicitly clears that number.
func (s *Service) UpdateReleaseUnitOverride(ctx context.Context, infoHash, releaseKey string, volume, chapter *string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	key := strings.TrimSpace(releaseKey)
	if key == "" {
		return errors.New("releaseKey is required")
	}
	var vol, chap string
	if volume != nil {
		vol = strings.TrimSpace(*volume)
		if err := validateReleaseUnitNumber("volume", vol); err != nil {
			return err
		}
	}
	if chapter != nil {
		chap = strings.TrimSpace(*chapter)
		if err := validateReleaseUnitNumber("chapter", chap); err != nil {
			return err
		}
	}
	units, err := s.ListReleaseUnits(ctx, hash)
	if err != nil {
		return err
	}
	found := false
	for _, u := range units {
		if u.ReleaseKey == key {
			found = true
			break
		}
	}
	if !found {
		return ErrReleaseUnitNotFound
	}
	if volume == nil && chapter == nil {
		return s.store.DeleteReleaseOverride(ctx, hash, key)
	}
	return s.store.UpsertReleaseOverride(ctx, store.ReleaseOverrideRecord{
		InfoHash:        hash,
		ReleaseKey:      key,
		VolumeOverride:  vol,
		ChapterOverride: chap,
		VolumeSet:       volume != nil,
		ChapterSet:      chapter != nil,
		UpdatedAt:       time.Now().UTC().Unix(),
	})
}

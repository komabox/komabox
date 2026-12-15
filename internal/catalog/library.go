// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

func validTorrentCategory(category string) bool {
	switch category {
	case "", nyaa.CategoryEnglish, nyaa.CategoryNonEnglish, nyaa.CategoryRaw:
		return true
	default:
		return false
	}
}

// UpdateTorrentCategory changes a torrent's category and carries its title mapping
// across if the parser produces a different normalized key.
func (s *Service) UpdateTorrentCategory(ctx context.Context, infoHash, category string) error {
	cat := strings.TrimSpace(category)
	if !validTorrentCategory(cat) {
		return errors.New("invalid category")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	rec, err := s.store.GetTorrentByInfoHash(ctx, hash)
	if err != nil {
		return err
	}
	if rec == nil {
		return errors.New("torrent not found")
	}
	oldNorm := parseNormalizedTorrent(*rec).norm
	if err := s.store.UpdateTorrentCategory(ctx, hash, cat); err != nil {
		return err
	}
	rec.Category = cat
	newNorm := parseNormalizedTorrent(*rec).norm
	if oldNorm != "" && newNorm != "" && oldNorm != newNorm {
		if err := s.migrateTitleMapping(ctx, oldNorm, newNorm); err != nil {
			return err
		}
		if err := s.deleteTitleMappingIfUnused(ctx, oldNorm, hash); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) migrateTitleMapping(ctx context.Context, oldNorm, newNorm string) error {
	oldNorm = strings.TrimSpace(strings.ToLower(oldNorm))
	newNorm = strings.TrimSpace(strings.ToLower(newNorm))
	if oldNorm == "" || newNorm == "" || oldNorm == newNorm {
		return nil
	}
	oldMapping, err := s.store.GetTitleMapping(ctx, oldNorm)
	if err != nil {
		return err
	}
	if oldMapping == nil {
		return nil
	}
	existing, err := s.store.GetTitleMapping(ctx, newNorm)
	if err != nil {
		return err
	}
	shouldCopy := existing == nil || (oldMapping.ManualOverride && !existing.ManualOverride)
	if !shouldCopy {
		return nil
	}
	return s.store.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: newNorm,
		AniListID:       oldMapping.AniListID,
		ManualOverride:  oldMapping.ManualOverride,
		CustomCoverURL:  oldMapping.CustomCoverURL,
		DisplayTitle:    oldMapping.DisplayTitle,
		UpdatedAt:       oldMapping.UpdatedAt,
	})
}

func (s *Service) deleteTitleMappingIfUnused(ctx context.Context, norm, currentHash string) error {
	norm = strings.TrimSpace(strings.ToLower(norm))
	if norm == "" {
		return nil
	}
	all, err := s.store.ListAllTorrents(ctx)
	if err != nil {
		return err
	}
	for _, rec := range all {
		if strings.EqualFold(rec.InfoHash, currentHash) {
			continue
		}
		if parseNormalizedTorrent(rec).norm == norm {
			return nil
		}
	}
	return s.store.DeleteTitleMapping(ctx, norm)
}

// LibraryQuery filters and paginates the admin Library listing.
type LibraryQuery struct {
	Scope  string
	Query  string
	Filter string
	Page   int
	Limit  int
}

// LibraryEntry describes one tracked local torrent supplied by the API layer.
type LibraryEntry struct {
	InfoHash  string
	Title     string
	Category  string
	Pinned    bool
	State     string
	External  bool
	Missing   bool
	Size      int64
	BytesDone int64
}

// LibraryTorrent is one torrent row inside a Library series group.
type LibraryTorrent struct {
	InfoHash           string `json:"infoHash"`
	Title              string `json:"title"`
	Category           string `json:"category"`
	Pinned             bool   `json:"pinned"`
	State              string `json:"state"`
	External           bool   `json:"external"`
	Missing            bool   `json:"missing"`
	Size               int64  `json:"size"`
	BytesDone          int64  `json:"bytesDone"`
	AniListID          int    `json:"anilistId,omitempty"`
	HasTorrentOverride bool   `json:"hasTorrentOverride"`
}

// LibrarySeries is one series group in the organizer.
type LibrarySeries struct {
	ID             string           `json:"id"`
	NormalizedKey  string           `json:"normalizedKey"`
	NormalizedKeys []string         `json:"normalizedKeys"`
	AniListID      int              `json:"anilistId,omitempty"`
	Title          string           `json:"title"`
	AniListTitle   string           `json:"anilistTitle,omitempty"`
	DisplayTitle   string           `json:"displayTitle,omitempty"`
	CustomCoverURL string           `json:"customCoverUrl,omitempty"`
	CoverURL       string           `json:"coverUrl"`
	Matched        bool             `json:"matched"`
	ManualOverride bool             `json:"manualOverride"`
	HasMapping     bool             `json:"hasMapping"`
	TorrentCount   int              `json:"torrentCount"`
	TotalBytes     int64            `json:"totalBytes"`
	Torrents       []LibraryTorrent `json:"torrents"`
}

// LibraryPage is a paginated Library listing for the admin UI.
type LibraryPage struct {
	Items              []LibrarySeries `json:"items"`
	Total              int             `json:"total"`
	Page               int             `json:"page"`
	Limit              int             `json:"limit"`
	HasNextPage        bool            `json:"hasNextPage"`
	UncategorizedCount int             `json:"uncategorizedCount"`
}

type libraryGroup struct {
	id            string
	anilistID     int
	keys          []string
	keySet        map[string]bool
	fallbackTitle string
	torrents      []LibraryTorrent
	totalBytes    int64
}

func librarySeriesIDForMapping(m store.TitleMappingRecord) (string, int) {
	if m.AniListID > 0 {
		return fmt.Sprintf("al:%d", m.AniListID), m.AniListID
	}
	return FormatNyaaSeriesID(m.NormalizedTitle), 0
}

// ListLibrary builds series-grouped organizer rows from local entries and, when
// scope=all, mapping-only rows from title_mappings.
func (s *Service) ListLibrary(ctx context.Context, entries []LibraryEntry, q LibraryQuery) (LibraryPage, error) {
	torrentMappings, err := s.store.ListTorrentMappings(ctx)
	if err != nil {
		return LibraryPage{}, err
	}
	mappingCache := make(map[string]*store.TitleMappingRecord)
	getMapping := func(norm string) *store.TitleMappingRecord {
		norm = strings.TrimSpace(strings.ToLower(norm))
		if norm == "" {
			return nil
		}
		if m, ok := mappingCache[norm]; ok {
			return m
		}
		m, _ := s.store.GetTitleMapping(ctx, norm)
		mappingCache[norm] = m
		return m
	}

	groups := make(map[string]*libraryGroup)
	var order []string
	ensureGroup := func(id string, anilistID int) *libraryGroup {
		if g, ok := groups[id]; ok {
			return g
		}
		g := &libraryGroup{
			id:        id,
			anilistID: anilistID,
			keySet:    make(map[string]bool),
			torrents:  make([]LibraryTorrent, 0),
		}
		groups[id] = g
		order = append(order, id)
		return g
	}
	addKey := func(g *libraryGroup, key string) {
		key = strings.TrimSpace(strings.ToLower(key))
		if key == "" || g.keySet[key] {
			return
		}
		g.keySet[key] = true
		g.keys = append(g.keys, key)
	}

	for _, e := range entries {
		meta := nyaa.ParseTitleWithCategory(e.Title, e.Category)
		norm := meta.NormalizedTitle
		if norm == "" {
			norm = nyaa.NormalizeTitle(e.Title)
		}
		if norm == "" {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(e.InfoHash))
		mapping := getMapping(norm)
		torrentOverride, hasOverride := torrentMappings[hash]
		anilistID := 0
		if hasOverride {
			anilistID = torrentOverride.AniListID
		} else if mapping != nil && mapping.AniListID > 0 {
			anilistID = mapping.AniListID
		}
		id := FormatNyaaSeriesID(norm)
		if anilistID > 0 {
			id = fmt.Sprintf("al:%d", anilistID)
		}
		g := ensureGroup(id, anilistID)
		addKey(g, norm)
		title := strings.TrimSpace(meta.SeriesTitle)
		if title == "" {
			title = strings.TrimSpace(e.Title)
		}
		if mapping != nil {
			if dt := strings.TrimSpace(mapping.DisplayTitle); dt != "" {
				title = dt
			}
		}
		if g.fallbackTitle == "" {
			g.fallbackTitle = title
		}
		g.torrents = append(g.torrents, LibraryTorrent{
			InfoHash:           hash,
			Title:              e.Title,
			Category:           e.Category,
			Pinned:             e.Pinned,
			State:              e.State,
			External:           e.External,
			Missing:            e.Missing,
			Size:               e.Size,
			BytesDone:          e.BytesDone,
			AniListID:          anilistID,
			HasTorrentOverride: hasOverride,
		})
		g.totalBytes += e.Size
	}

	if strings.EqualFold(strings.TrimSpace(q.Scope), "all") {
		mappings, err := s.store.ListTitleMappings(ctx)
		if err != nil {
			return LibraryPage{}, err
		}
		for i := range mappings {
			m := mappings[i]
			key := strings.TrimSpace(strings.ToLower(m.NormalizedTitle))
			if key == "" {
				continue
			}
			mappingCache[key] = &m
			id, anilistID := librarySeriesIDForMapping(m)
			g := ensureGroup(id, anilistID)
			addKey(g, key)
			if g.fallbackTitle == "" {
				if dt := strings.TrimSpace(m.DisplayTitle); dt != "" {
					g.fallbackTitle = dt
				} else {
					g.fallbackTitle = key
				}
			}
		}
	}

	filtered := make([]LibrarySeries, 0, len(order))
	queryLower := strings.ToLower(strings.TrimSpace(q.Query))
	filter := strings.ToLower(strings.TrimSpace(q.Filter))
	for _, id := range order {
		g := groups[id]
		if len(g.keys) == 0 {
			continue
		}
		series := s.finalizeLibraryGroup(ctx, g, getMapping)
		if !librarySeriesMatches(series, queryLower, filter) {
			continue
		}
		filtered = append(filtered, series)
	}

	page := q.Page
	if page <= 0 {
		page = 1
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 50
	} else if limit > 200 {
		limit = 200
	}
	uncategorizedCount := 0
	for _, e := range entries {
		if strings.TrimSpace(e.Category) == "" {
			uncategorizedCount++
		}
	}
	total := len(filtered)
	start := (page - 1) * limit
	if start > total {
		start = total
	}
	end := start + limit
	if end > total {
		end = total
	}
	return LibraryPage{
		Items:              filtered[start:end],
		Total:              total,
		Page:               page,
		Limit:              limit,
		HasNextPage:        end < total,
		UncategorizedCount: uncategorizedCount,
	}, nil
}

func (s *Service) finalizeLibraryGroup(
	ctx context.Context,
	g *libraryGroup,
	getMapping func(string) *store.TitleMappingRecord,
) LibrarySeries {
	keys := append([]string(nil), g.keys...)
	sort.Strings(keys)

	var preferredCover string
	var preferredCoverManual bool
	var preferredCoverUpdated int64
	var preferredDisplay string
	var preferredDisplayManual bool
	var preferredDisplayUpdated int64
	manual := false
	hasMapping := false
	for _, key := range keys {
		m := getMapping(key)
		if m == nil {
			continue
		}
		if g.anilistID > 0 && m.AniListID != g.anilistID {
			continue
		}
		if g.anilistID == 0 && m.AniListID > 0 {
			continue
		}
		hasMapping = true
		if m.ManualOverride {
			manual = true
		}
		if cover := strings.TrimSpace(m.CustomCoverURL); cover != "" &&
			(preferredCover == "" || (m.ManualOverride && !preferredCoverManual) ||
				(m.ManualOverride == preferredCoverManual && m.UpdatedAt > preferredCoverUpdated)) {
			preferredCover = cover
			preferredCoverManual = m.ManualOverride
			preferredCoverUpdated = m.UpdatedAt
		}
		if display := strings.TrimSpace(m.DisplayTitle); display != "" &&
			(preferredDisplay == "" || (m.ManualOverride && !preferredDisplayManual) ||
				(m.ManualOverride == preferredDisplayManual && m.UpdatedAt > preferredDisplayUpdated)) {
			preferredDisplay = display
			preferredDisplayManual = m.ManualOverride
			preferredDisplayUpdated = m.UpdatedAt
		}
	}

	normalizedKeys := append([]string(nil), g.keys...)
	torrents := g.torrents
	if torrents == nil {
		torrents = make([]LibraryTorrent, 0)
	}

	if g.anilistID > 0 {
		var cached *store.MetadataRecord
		if meta, _, err := s.store.GetMetadata(ctx, g.anilistID, s.nowFn()); err == nil {
			cached = meta
		}
		anilistTitle := ""
		canonicalTitle := ""
		metaCover := ""
		if cached != nil {
			anilistTitle = cached.Title
			canonicalTitle = cached.Title
			metaCover = cached.CoverURL
		}
		title := strings.TrimSpace(canonicalTitle)
		if title == "" {
			title = preferredDisplay
		}
		if title == "" {
			title = g.fallbackTitle
		}
		if title == "" && len(g.keys) > 0 {
			title = g.keys[0]
		}
		cover := preferredCover
		if cover == "" {
			cover = metaCover
		}
		return LibrarySeries{
			ID:             g.id,
			NormalizedKey:  g.keys[0],
			NormalizedKeys: normalizedKeys,
			AniListID:      g.anilistID,
			Title:          title,
			AniListTitle:   anilistTitle,
			DisplayTitle:   preferredDisplay,
			CustomCoverURL: preferredCover,
			CoverURL:       cover,
			Matched:        true,
			ManualOverride: manual,
			HasMapping:     hasMapping,
			TorrentCount:   len(torrents),
			TotalBytes:     g.totalBytes,
			Torrents:       torrents,
		}
	}

	title := preferredDisplay
	if title == "" {
		title = g.fallbackTitle
	}
	if title == "" && len(g.keys) > 0 {
		title = g.keys[0]
	}
	return LibrarySeries{
		ID:             g.id,
		NormalizedKey:  g.keys[0],
		NormalizedKeys: normalizedKeys,
		Title:          title,
		DisplayTitle:   preferredDisplay,
		CustomCoverURL: preferredCover,
		CoverURL:       preferredCover,
		Matched:        false,
		ManualOverride: manual,
		HasMapping:     hasMapping,
		TorrentCount:   len(torrents),
		TotalBytes:     g.totalBytes,
		Torrents:       torrents,
	}
}

func librarySeriesMatches(series LibrarySeries, queryLower, filter string) bool {
	switch filter {
	case "unmatched":
		if series.Matched {
			return false
		}
	case "manual":
		if !series.ManualOverride {
			return false
		}
	case "uncategorized":
		uncategorized := false
		for _, t := range series.Torrents {
			if t.Category == "" {
				uncategorized = true
				break
			}
		}
		if !uncategorized {
			return false
		}
	}
	if queryLower == "" {
		return true
	}
	haystack := []string{
		series.Title,
		series.AniListTitle,
		series.DisplayTitle,
		series.NormalizedKey,
		strings.Join(series.NormalizedKeys, " "),
		strconv.Itoa(series.AniListID),
	}
	for _, t := range series.Torrents {
		haystack = append(haystack, t.Title)
	}
	for _, s := range haystack {
		if s != "" && strings.Contains(strings.ToLower(s), queryLower) {
			return true
		}
	}
	return false
}

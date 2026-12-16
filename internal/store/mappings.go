// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MetadataRecord stores cached canonical AniList manga metadata.
type MetadataRecord struct {
	AniListID   int      `json:"anilistId"`
	Title       string   `json:"title"`
	AltTitles   []string `json:"altTitles"`
	CoverURL    string   `json:"coverUrl"`
	Description string   `json:"description"`
	Genres      []string `json:"genres"`
	Status      string   `json:"status"`
	ExpiresAt   int64    `json:"expiresAt"`
}

// TitleMappingRecord maps a normalized Nyaa series title to an AniList ID and optional custom cover.
type TitleMappingRecord struct {
	NormalizedTitle string `json:"normalizedTitle"`
	AniListID       int    `json:"anilistId"`
	ManualOverride  bool   `json:"manualOverride"`
	CustomCoverURL  string `json:"customCoverUrl"`
	DisplayTitle    string `json:"displayTitle"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// TorrentMappingRecord stores a per-torrent AniList override.
type TorrentMappingRecord struct {
	InfoHash  string `json:"infoHash"`
	AniListID int    `json:"anilistId"`
	UpdatedAt int64  `json:"updatedAt"`
}

// TitleMappingView joins a TitleMappingRecord with optional cached AniList metadata.
type TitleMappingView struct {
	TitleMappingRecord
	MatchedTitle string `json:"matchedTitle,omitempty"`
	MatchedCover string `json:"matchedCover,omitempty"`
}

// TitleMappingQuery filters and paginates title mappings.
type TitleMappingQuery struct {
	Query  string
	Filter string
	Page   int
	Limit  int
}

// TitleMappingPage is a paginated result of title mapping views.
type TitleMappingPage struct {
	Items       []TitleMappingView `json:"mappings"`
	Total       int                `json:"total"`
	Page        int                `json:"page"`
	Limit       int                `json:"limit"`
	HasNextPage bool               `json:"hasNextPage"`
}

// UpsertMetadata inserts or updates cached AniList metadata.
func (s *Store) UpsertMetadata(ctx context.Context, rec MetadataRecord) error {
	if rec.AniListID <= 0 {
		return errors.New("anilistId must be positive")
	}
	altJSON, err := json.Marshal(rec.AltTitles)
	if err != nil {
		return err
	}
	if rec.AltTitles == nil {
		altJSON = []byte("[]")
	}
	genresJSON, err := json.Marshal(rec.Genres)
	if err != nil {
		return err
	}
	if rec.Genres == nil {
		genresJSON = []byte("[]")
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO metadata_cache (
	anilist_id, title, alt_titles_json, cover_url, description, genres_json, status, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(anilist_id) DO UPDATE SET
	title = excluded.title,
	alt_titles_json = excluded.alt_titles_json,
	cover_url = excluded.cover_url,
	description = excluded.description,
	genres_json = excluded.genres_json,
	status = excluded.status,
	expires_at = excluded.expires_at
`, rec.AniListID, rec.Title, string(altJSON), rec.CoverURL, rec.Description, string(genresJSON), rec.Status, rec.ExpiresAt)
	return err
}

// GetMetadata retrieves cached AniList metadata and indicates whether its TTL has expired.
func (s *Store) GetMetadata(ctx context.Context, anilistID int, now time.Time) (*MetadataRecord, bool, error) {
	var rec MetadataRecord
	var altJSON, genresJSON string
	err := s.db.QueryRowContext(ctx, `
SELECT anilist_id, title, alt_titles_json, cover_url, description, genres_json, status, expires_at
FROM metadata_cache
WHERE anilist_id = ?
`, anilistID).Scan(
		&rec.AniListID, &rec.Title, &altJSON, &rec.CoverURL,
		&rec.Description, &genresJSON, &rec.Status, &rec.ExpiresAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	_ = json.Unmarshal([]byte(altJSON), &rec.AltTitles)
	_ = json.Unmarshal([]byte(genresJSON), &rec.Genres)
	expired := rec.ExpiresAt <= now.UTC().Unix()
	return &rec, expired, nil
}

// ListMetadataByIDs retrieves cached AniList metadata for the given IDs in batched queries.
func (s *Store) ListMetadataByIDs(ctx context.Context, ids []int) (map[int]MetadataRecord, error) {
	out := make(map[int]MetadataRecord)
	unique := make([]int, 0, len(ids))
	seen := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	const chunkSize = 500
	for start := 0; start < len(unique); start += chunkSize {
		end := start + chunkSize
		if end > len(unique) {
			end = len(unique)
		}
		chunk := unique[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			placeholders[i] = "?"
			args[i] = id
		}
		rows, err := s.db.QueryContext(ctx, `
SELECT anilist_id, title, alt_titles_json, cover_url, description, genres_json, status, expires_at
FROM metadata_cache
WHERE anilist_id IN (`+strings.Join(placeholders, ",")+`)
`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rec MetadataRecord
			var altJSON, genresJSON string
			if err := rows.Scan(
				&rec.AniListID, &rec.Title, &altJSON, &rec.CoverURL,
				&rec.Description, &genresJSON, &rec.Status, &rec.ExpiresAt,
			); err != nil {
				_ = rows.Close()
				return nil, err
			}
			_ = json.Unmarshal([]byte(altJSON), &rec.AltTitles)
			_ = json.Unmarshal([]byte(genresJSON), &rec.Genres)
			out[rec.AniListID] = rec
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// GetTitleMapping retrieves a normalized-title -> AniList mapping if present.
func (s *Store) GetTitleMapping(ctx context.Context, normalizedTitle string) (*TitleMappingRecord, error) {
	key := strings.TrimSpace(strings.ToLower(normalizedTitle))
	if key == "" {
		return nil, nil
	}
	var rec TitleMappingRecord
	var manualInt int
	err := s.db.QueryRowContext(ctx, `
SELECT normalized_title, anilist_id, manual_override, custom_cover_url, display_title, updated_at
FROM title_mappings
WHERE normalized_title = ?
`, key).Scan(&rec.NormalizedTitle, &rec.AniListID, &manualInt, &rec.CustomCoverURL, &rec.DisplayTitle, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.ManualOverride = manualInt != 0
	return &rec, nil
}

// ListTitleMappingsForAniList returns all title mappings linked to an AniList ID.
func (s *Store) ListTitleMappingsForAniList(ctx context.Context, anilistID int) ([]TitleMappingRecord, error) {
	if anilistID <= 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT normalized_title, anilist_id, manual_override, custom_cover_url, display_title, updated_at
FROM title_mappings
WHERE anilist_id = ?
ORDER BY manual_override DESC, updated_at DESC, normalized_title ASC
`, anilistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TitleMappingRecord
	for rows.Next() {
		var rec TitleMappingRecord
		var manualInt int
		if err := rows.Scan(&rec.NormalizedTitle, &rec.AniListID, &manualInt, &rec.CustomCoverURL, &rec.DisplayTitle, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.ManualOverride = manualInt != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// UpsertTitleMappings atomically stores multiple title mappings in a single transaction.
func (s *Store) UpsertTitleMappings(ctx context.Context, recs []TitleMappingRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, rec := range recs {
		if err := upsertTitleMappingExec(ctx, tx, rec); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UpsertTitleMapping stores a title mapping; automatic updates never overwrite manual overrides.
func (s *Store) UpsertTitleMapping(ctx context.Context, rec TitleMappingRecord) error {
	return upsertTitleMappingExec(ctx, s.db, rec)
}

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func upsertTitleMappingExec(ctx context.Context, exec sqlExecer, rec TitleMappingRecord) error {
	key := strings.TrimSpace(strings.ToLower(rec.NormalizedTitle))
	if key == "" {
		return errors.New("normalizedTitle is required")
	}
	manualInt := 0
	if rec.ManualOverride {
		manualInt = 1
	}
	updated := rec.UpdatedAt
	if updated == 0 {
		updated = time.Now().UTC().Unix()
	}

	if rec.ManualOverride {
		_, err := exec.ExecContext(ctx, `
INSERT INTO title_mappings (normalized_title, anilist_id, manual_override, custom_cover_url, display_title, updated_at)
VALUES (?, ?, 1, ?, ?, ?)
ON CONFLICT(normalized_title) DO UPDATE SET
	anilist_id = excluded.anilist_id,
	manual_override = 1,
	custom_cover_url = excluded.custom_cover_url,
	display_title = excluded.display_title,
	updated_at = excluded.updated_at
`, key, rec.AniListID, rec.CustomCoverURL, rec.DisplayTitle, updated)
		return err
	}

	_, err := exec.ExecContext(ctx, `
INSERT INTO title_mappings (normalized_title, anilist_id, manual_override, custom_cover_url, display_title, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(normalized_title) DO UPDATE SET
	anilist_id = excluded.anilist_id,
	custom_cover_url = CASE WHEN excluded.custom_cover_url != '' THEN excluded.custom_cover_url ELSE title_mappings.custom_cover_url END,
	display_title = CASE WHEN title_mappings.display_title != '' THEN title_mappings.display_title ELSE excluded.display_title END,
	updated_at = excluded.updated_at
WHERE title_mappings.manual_override = 0
`, key, rec.AniListID, manualInt, rec.CustomCoverURL, rec.DisplayTitle, updated)
	return err
}

// ListTitleMappings returns all stored title mappings ordered by updated_at descending.
func (s *Store) ListTitleMappings(ctx context.Context) ([]TitleMappingRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT normalized_title, anilist_id, manual_override, custom_cover_url, display_title, updated_at
FROM title_mappings
ORDER BY updated_at DESC, normalized_title ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TitleMappingRecord
	for rows.Next() {
		var rec TitleMappingRecord
		var manualInt int
		if err := rows.Scan(&rec.NormalizedTitle, &rec.AniListID, &manualInt, &rec.CustomCoverURL, &rec.DisplayTitle, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		rec.ManualOverride = manualInt != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// QueryTitleMappings returns filtered, paginated title mappings joined with cached AniList metadata.
func (s *Store) QueryTitleMappings(ctx context.Context, q TitleMappingQuery) (TitleMappingPage, error) {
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

	var where []string
	var args []any

	switch strings.ToLower(strings.TrimSpace(q.Filter)) {
	case "manual":
		where = append(where, "tm.manual_override != 0")
	case "auto":
		where = append(where, "tm.manual_override = 0 AND tm.anilist_id > 0")
	case "unmatched":
		where = append(where, "tm.anilist_id = 0")
	}

	if search := strings.ToLower(strings.TrimSpace(q.Query)); search != "" {
		pat := "%" + escapeLike(search) + "%"
		where = append(where, `(LOWER(tm.normalized_title) LIKE ? ESCAPE '\' OR LOWER(COALESCE(mc.title, '')) LIKE ? ESCAPE '\' OR CAST(tm.anilist_id AS TEXT) = ?)`)
		args = append(args, pat, pat, search)
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = "WHERE " + strings.Join(where, " AND ")
	}

	const fromClause = `
FROM title_mappings tm
LEFT JOIN metadata_cache mc ON mc.anilist_id = tm.anilist_id AND tm.anilist_id > 0
`

	var total int
	countSQL := "SELECT COUNT(*)" + fromClause + whereClause
	if err := s.db.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return TitleMappingPage{}, err
	}

	offset := (page - 1) * limit
	selectSQL := `SELECT tm.normalized_title, tm.anilist_id, tm.manual_override, tm.custom_cover_url, tm.display_title, tm.updated_at, COALESCE(mc.title, ''), COALESCE(mc.cover_url, '')` +
		fromClause + whereClause + `
ORDER BY tm.updated_at DESC, tm.normalized_title ASC
LIMIT ? OFFSET ?`
	queryArgs := append(append([]any{}, args...), limit, offset)

	rows, err := s.db.QueryContext(ctx, selectSQL, queryArgs...)
	if err != nil {
		return TitleMappingPage{}, err
	}
	defer rows.Close()

	items := make([]TitleMappingView, 0)
	for rows.Next() {
		var item TitleMappingView
		var manualInt int
		if err := rows.Scan(
			&item.NormalizedTitle,
			&item.AniListID,
			&manualInt,
			&item.CustomCoverURL,
			&item.DisplayTitle,
			&item.UpdatedAt,
			&item.MatchedTitle,
			&item.MatchedCover,
		); err != nil {
			return TitleMappingPage{}, err
		}
		item.ManualOverride = manualInt != 0
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return TitleMappingPage{}, err
	}

	return TitleMappingPage{
		Items:       items,
		Total:       total,
		Page:        page,
		Limit:       limit,
		HasNextPage: offset+len(items) < total,
	}, nil
}

// ListNormalizedTitlesForAniList returns all normalized_title keys mapped to anilistID.
func (s *Store) ListNormalizedTitlesForAniList(ctx context.Context, anilistID int) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT normalized_title
FROM title_mappings
WHERE anilist_id = ?
`, anilistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTitleMapping deletes a title mapping by normalized title key.
func (s *Store) DeleteTitleMapping(ctx context.Context, normalizedTitle string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM title_mappings WHERE normalized_title = ?`, strings.TrimSpace(strings.ToLower(normalizedTitle)))
	return err
}

// GetTorrentMapping retrieves a per-torrent AniList override if present.
func (s *Store) GetTorrentMapping(ctx context.Context, infoHash string) (*TorrentMappingRecord, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return nil, nil
	}
	var rec TorrentMappingRecord
	err := s.db.QueryRowContext(ctx, `
SELECT info_hash, anilist_id, updated_at
FROM torrent_mappings
WHERE info_hash = ?
`, hash).Scan(&rec.InfoHash, &rec.AniListID, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// UpsertTorrentMapping stores a per-torrent AniList override (0 = explicitly unmatched).
func (s *Store) UpsertTorrentMapping(ctx context.Context, rec TorrentMappingRecord) error {
	hash := strings.ToLower(strings.TrimSpace(rec.InfoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	if rec.AniListID < 0 {
		return errors.New("anilistId must be non-negative")
	}
	updated := rec.UpdatedAt
	if updated == 0 {
		updated = time.Now().UTC().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO torrent_mappings (info_hash, anilist_id, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(info_hash) DO UPDATE SET
	anilist_id = excluded.anilist_id,
	updated_at = excluded.updated_at
`, hash, rec.AniListID, updated)
	return err
}

// DeleteTorrentMapping removes a per-torrent AniList override.
func (s *Store) DeleteTorrentMapping(ctx context.Context, infoHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM torrent_mappings WHERE info_hash = ?`, strings.ToLower(strings.TrimSpace(infoHash)))
	return err
}

// ListTorrentMappings returns all per-torrent AniList overrides keyed by infohash.
func (s *Store) ListTorrentMappings(ctx context.Context) (map[string]TorrentMappingRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT info_hash, anilist_id, updated_at
FROM torrent_mappings
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]TorrentMappingRecord)
	for rows.Next() {
		var rec TorrentMappingRecord
		if err := rows.Scan(&rec.InfoHash, &rec.AniListID, &rec.UpdatedAt); err != nil {
			return nil, err
		}
		out[rec.InfoHash] = rec
	}
	return out, rows.Err()
}

// ListTorrentsByMappingAniList returns torrents explicitly mapped to an AniList ID.
func (s *Store) ListTorrentsByMappingAniList(ctx context.Context, anilistID int, limit int) ([]TorrentRecord, error) {
	if anilistID <= 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	return s.queryTorrents(ctx, `
SELECT t.info_hash, t.nyaa_id, t.title, t.raw_metainfo, t.category, t.size, t.size_label,
       t.seeders, t.leechers, t.completed, t.published_at, t.updated_at
FROM torrents t
JOIN torrent_mappings tm ON tm.info_hash = t.info_hash
WHERE tm.anilist_id = ?
ORDER BY t.published_at DESC, t.updated_at DESC
LIMIT ?
`, anilistID, limit)
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// TorrentRecord stores Nyaa release metadata and optional raw .torrent metainfo bytes.
type TorrentRecord struct {
	NyaaID      int64  `json:"nyaaId"`
	InfoHash    string `json:"infoHash"`
	Title       string `json:"title"`
	RawMetainfo []byte `json:"-"`
	Category    string `json:"category"`
	Size        int64  `json:"size"`
	SizeLabel   string `json:"sizeLabel"`
	Seeders     int    `json:"seeders"`
	Leechers    int    `json:"leechers"`
	Completed   int    `json:"completed"`
	PublishedAt int64  `json:"publishedAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

// TorrentFileRecord represents a single file inside a multi-file or single-file torrent.
type TorrentFileRecord struct {
	InfoHash         string `json:"infoHash"`
	FileIndex        int    `json:"fileIndex"`
	Path             string `json:"path"`
	Size             int64  `json:"size"`
	ModTime          int64  `json:"modTime,omitempty"`
	ParsedVolume     string `json:"parsedVolume"`
	ParsedChapter    string `json:"parsedChapter"`
	GroupName        string `json:"groupName"`
	NormalizedSeries string `json:"normalizedSeries,omitempty"`
	IsArchive        bool   `json:"isArchive"`
}

// ReleaseOverrideRecord stores explicit volume/chapter overrides for one release unit.
type ReleaseOverrideRecord struct {
	InfoHash        string `json:"infoHash"`
	ReleaseKey      string `json:"releaseKey"`
	VolumeOverride  string `json:"volumeOverride"`
	ChapterOverride string `json:"chapterOverride"`
	VolumeSet       bool   `json:"volumeSet"`
	ChapterSet      bool   `json:"chapterSet"`
	UpdatedAt       int64  `json:"updatedAt"`
}

// NyaaQueryCache stores cached Nyaa search/browse page results.
type NyaaQueryCache struct {
	CacheKey  string  `json:"cacheKey"`
	NyaaIDs   []int64 `json:"nyaaIds"`
	HasNext   bool    `json:"hasNext"`
	ExpiresAt int64   `json:"expiresAt"`
}

// SeriesDiscoveryRecord tracks when a series was last seen in browse vs search/discover.
type SeriesDiscoveryRecord struct {
	SeriesID       string `json:"seriesId"`
	LastBrowsedAt  int64  `json:"lastBrowsedAt"`
	LastSearchedAt int64  `json:"lastSearchedAt"`
}

// TorrentCatalogStatus summarizes local SQLite presence for a batch of infohashes.
type TorrentCatalogStatus struct {
	InCatalog map[string]bool
	Inspected map[string]bool
	P2PStates map[string]string
}

// UpsertTorrents inserts or refreshes Nyaa torrent records while preserving existing raw_metainfo bytes.
func (s *Store) UpsertTorrents(ctx context.Context, records []TorrentRecord) error {
	if len(records) == 0 {
		return nil
	}
	now := time.Now().UTC().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin upsert torrents tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO torrents (
	info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
	seeders, leechers, completed, published_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(info_hash) DO UPDATE SET
	nyaa_id = CASE WHEN excluded.nyaa_id > 0 THEN excluded.nyaa_id ELSE torrents.nyaa_id END,
	title = CASE WHEN excluded.title != '' THEN excluded.title ELSE torrents.title END,
	raw_metainfo = CASE
		WHEN torrents.raw_metainfo IS NOT NULL AND length(torrents.raw_metainfo) > 0 THEN torrents.raw_metainfo
		ELSE excluded.raw_metainfo
	END,
	category = CASE WHEN excluded.category != '' THEN excluded.category ELSE torrents.category END,
	size = CASE WHEN excluded.size > 0 THEN excluded.size ELSE torrents.size END,
	size_label = CASE WHEN excluded.size_label != '' THEN excluded.size_label ELSE torrents.size_label END,
	seeders = excluded.seeders,
	leechers = excluded.leechers,
	completed = excluded.completed,
	published_at = CASE WHEN excluded.published_at > 0 THEN excluded.published_at ELSE torrents.published_at END,
	updated_at = excluded.updated_at
`)
	if err != nil {
		return fmt.Errorf("prepare upsert torrents: %w", err)
	}
	defer stmt.Close()

	for _, r := range records {
		hash := strings.ToLower(strings.TrimSpace(r.InfoHash))
		if hash == "" {
			continue
		}
		updated := r.UpdatedAt
		if updated == 0 {
			updated = now
		}
		if _, err := stmt.ExecContext(ctx,
			hash, r.NyaaID, r.Title, r.RawMetainfo, r.Category, r.Size, r.SizeLabel,
			r.Seeders, r.Leechers, r.Completed, r.PublishedAt, updated,
		); err != nil {
			return fmt.Errorf("upsert torrent %s: %w", hash, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit upsert torrents: %w", err)
	}
	return nil
}

// GetTorrentByInfoHash retrieves a single torrent record by lowercase hex infohash.
func (s *Store) GetTorrentByInfoHash(ctx context.Context, infoHash string) (*TorrentRecord, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	row := s.db.QueryRowContext(ctx, `
SELECT info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
       seeders, leechers, completed, published_at, updated_at
FROM torrents
WHERE info_hash = ?
`, hash)
	rec, err := scanTorrentRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// GetTorrentByNyaaID retrieves a torrent record by Nyaa ID.
func (s *Store) GetTorrentByNyaaID(ctx context.Context, nyaaID int64) (*TorrentRecord, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
       seeders, leechers, completed, published_at, updated_at
FROM torrents
WHERE nyaa_id = ?
ORDER BY updated_at DESC
LIMIT 1
`, nyaaID)
	rec, err := scanTorrentRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// GetTorrentsByNyaaIDs returns torrent records matching nyaaIDs in the same order as nyaaIDs.
func (s *Store) GetTorrentsByNyaaIDs(ctx context.Context, nyaaIDs []int64) ([]TorrentRecord, error) {
	if len(nyaaIDs) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(nyaaIDs))
	args := make([]any, len(nyaaIDs))
	for i, id := range nyaaIDs {
		placeholders[i] = "?"
		args[i] = id
	}
	query := fmt.Sprintf(`
SELECT info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
       seeders, leechers, completed, published_at, updated_at
FROM torrents
WHERE nyaa_id IN (%s)
`, strings.Join(placeholders, ","))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	byID := make(map[int64]TorrentRecord, len(nyaaIDs))
	for rows.Next() {
		rec, err := scanTorrentRecord(rows)
		if err != nil {
			return nil, err
		}
		if _, exists := byID[rec.NyaaID]; !exists {
			byID[rec.NyaaID] = rec
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]TorrentRecord, 0, len(byID))
	for _, id := range nyaaIDs {
		if rec, ok := byID[id]; ok {
			out = append(out, rec)
		}
	}
	return out, nil
}

// ListRecentTorrents returns up to limit torrents ordered by published date descending.
func (s *Store) ListRecentTorrents(ctx context.Context, limit int) ([]TorrentRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
       seeders, leechers, completed, published_at, updated_at
FROM torrents
ORDER BY published_at DESC, updated_at DESC
LIMIT ?
`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TorrentRecord
	for rows.Next() {
		rec, err := scanTorrentRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListAllTorrents returns every stored torrent record.
func (s *Store) ListAllTorrents(ctx context.Context) ([]TorrentRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
       seeders, leechers, completed, published_at, updated_at
FROM torrents
ORDER BY updated_at DESC, info_hash ASC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TorrentRecord
	for rows.Next() {
		rec, err := scanTorrentRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// SearchTorrentsByNorms searches all stored torrents regardless of age for rows whose title
// contains all whitespace-separated tokens of at least one normalized title, ordered by seeders
// and publish date descending. Callers should verify exact normalized-title matching afterward.
func (s *Store) SearchTorrentsByNorms(ctx context.Context, norms []string, limit int) ([]TorrentRecord, error) {
	if len(norms) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}

	const (
		maxNorms  = 8
		maxTokens = 8
	)

	var clauses []string
	var args []any
	seenNorm := make(map[string]struct{}, len(norms))
	for _, raw := range norms {
		norm := strings.ToLower(strings.TrimSpace(raw))
		if norm == "" {
			continue
		}
		if _, dup := seenNorm[norm]; dup {
			continue
		}
		seenNorm[norm] = struct{}{}
		tokens := strings.Fields(norm)
		if len(tokens) == 0 {
			continue
		}
		if len(tokens) > maxTokens {
			tokens = tokens[:maxTokens]
		}
		parts := make([]string, 0, len(tokens))
		for _, tok := range tokens {
			parts = append(parts, `LOWER(title) LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(tok)+"%")
		}
		clauses = append(clauses, "("+strings.Join(parts, " AND ")+")")
		if len(clauses) >= maxNorms {
			break
		}
	}
	if len(clauses) == 0 {
		return nil, nil
	}

	args = append(args, limit)
	query := fmt.Sprintf(`
SELECT info_hash, nyaa_id, title, raw_metainfo, category, size, size_label,
       seeders, leechers, completed, published_at, updated_at
FROM torrents
WHERE %s
ORDER BY seeders DESC, published_at DESC
LIMIT ?
`, strings.Join(clauses, " OR "))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("search torrents by norms: %w", err)
	}
	defer rows.Close()

	var out []TorrentRecord
	for rows.Next() {
		rec, err := scanTorrentRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// GetTorrentCatalogStatus batch-loads catalog presence, file inspection, and P2P state for hashes.
func (s *Store) GetTorrentCatalogStatus(ctx context.Context, hashes []string) (TorrentCatalogStatus, error) {
	status := TorrentCatalogStatus{
		InCatalog: make(map[string]bool, len(hashes)),
		Inspected: make(map[string]bool, len(hashes)),
		P2PStates: make(map[string]string, len(hashes)),
	}
	clean := make([]string, 0, len(hashes))
	seen := make(map[string]struct{}, len(hashes))
	for _, h := range hashes {
		lh := strings.ToLower(strings.TrimSpace(h))
		if lh == "" {
			continue
		}
		if _, ok := seen[lh]; ok {
			continue
		}
		seen[lh] = struct{}{}
		clean = append(clean, lh)
	}
	if len(clean) == 0 {
		return status, nil
	}

	placeholders := make([]string, len(clean))
	args := make([]any, len(clean))
	for i, h := range clean {
		placeholders[i] = "?"
		args[i] = h
	}
	inClause := strings.Join(placeholders, ",")

	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT info_hash FROM torrents WHERE info_hash IN (%s)`, inClause), args...)
	if err != nil {
		return status, fmt.Errorf("query catalog status torrents: %w", err)
	}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			_ = rows.Close()
			return status, err
		}
		status.InCatalog[h] = true
	}
	if err := rows.Close(); err != nil {
		return status, err
	}

	fileRows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT DISTINCT info_hash FROM torrent_files WHERE info_hash IN (%s)`, inClause), args...)
	if err != nil {
		return status, fmt.Errorf("query catalog status files: %w", err)
	}
	for fileRows.Next() {
		var h string
		if err := fileRows.Scan(&h); err != nil {
			_ = fileRows.Close()
			return status, err
		}
		status.Inspected[h] = true
	}
	if err := fileRows.Close(); err != nil {
		return status, err
	}

	p2pRows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT info_hash, state FROM p2p_torrents WHERE info_hash IN (%s)`, inClause), args...)
	if err != nil {
		return status, fmt.Errorf("query catalog status p2p: %w", err)
	}
	for p2pRows.Next() {
		var h, state string
		if err := p2pRows.Scan(&h, &state); err != nil {
			_ = p2pRows.Close()
			return status, err
		}
		status.P2PStates[h] = state
	}
	if err := p2pRows.Close(); err != nil {
		return status, err
	}

	return status, nil
}

// SaveTorrentMetainfo stores immutable raw .torrent bytes for an infohash if not already stored.
func (s *Store) SaveTorrentMetainfo(ctx context.Context, infoHash string, raw []byte) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" || len(raw) == 0 {
		return errors.New("infoHash and raw metainfo are required")
	}
	now := time.Now().UTC().Unix()
	_, err := s.db.ExecContext(ctx, `
INSERT INTO torrents (info_hash, title, raw_metainfo, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(info_hash) DO UPDATE SET
	raw_metainfo = CASE
		WHEN torrents.raw_metainfo IS NOT NULL AND length(torrents.raw_metainfo) > 0 THEN torrents.raw_metainfo
		ELSE excluded.raw_metainfo
	END,
	updated_at = excluded.updated_at
`, hash, hash, raw, now)
	if err != nil {
		return fmt.Errorf("save metainfo %s: %w", hash, err)
	}
	return nil
}

// ReplaceTorrentFiles stores parsed file entries for a torrent infohash.
func (s *Store) ReplaceTorrentFiles(ctx context.Context, infoHash string, files []TorrentFileRecord) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin replace torrent files tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM torrent_files WHERE info_hash = ?`, hash); err != nil {
		return fmt.Errorf("delete old torrent files %s: %w", hash, err)
	}

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO torrent_files (
	info_hash, file_index, path, size, parsed_volume, parsed_chapter, group_name, normalized_series, is_archive
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
`)
	if err != nil {
		return fmt.Errorf("prepare insert torrent file: %w", err)
	}
	defer stmt.Close()

	for _, f := range files {
		isArc := 0
		if f.IsArchive {
			isArc = 1
		}
		if _, err := stmt.ExecContext(ctx,
			hash, f.FileIndex, f.Path, f.Size, f.ParsedVolume, f.ParsedChapter, f.GroupName, f.NormalizedSeries, isArc,
		); err != nil {
			return fmt.Errorf("insert torrent file %s#%d: %w", hash, f.FileIndex, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit torrent files: %w", err)
	}
	return nil
}

// GetTorrentFiles returns ordered parsed file entries for an infohash.
func (s *Store) GetTorrentFiles(ctx context.Context, infoHash string) ([]TorrentFileRecord, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rows, err := s.db.QueryContext(ctx, `
SELECT info_hash, file_index, path, size, parsed_volume, parsed_chapter, group_name, normalized_series, is_archive
FROM torrent_files
WHERE info_hash = ?
ORDER BY file_index ASC
`, hash)
	if err != nil {
		return nil, fmt.Errorf("query torrent files: %w", err)
	}
	defer rows.Close()

	var out []TorrentFileRecord
	for rows.Next() {
		var rec TorrentFileRecord
		var isArc int
		if err := rows.Scan(
			&rec.InfoHash, &rec.FileIndex, &rec.Path, &rec.Size,
			&rec.ParsedVolume, &rec.ParsedChapter, &rec.GroupName, &rec.NormalizedSeries, &isArc,
		); err != nil {
			return nil, fmt.Errorf("scan torrent file: %w", err)
		}
		rec.IsArchive = isArc != 0
		out = append(out, rec)
	}
	return out, rows.Err()
}

// ListReleaseOverrides returns explicit volume/chapter overrides keyed by release unit for an infohash.
func (s *Store) ListReleaseOverrides(ctx context.Context, infoHash string) (map[string]ReleaseOverrideRecord, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rows, err := s.db.QueryContext(ctx, `
SELECT info_hash, release_key, volume_override, chapter_override, volume_set, chapter_set, updated_at
FROM release_overrides
WHERE info_hash = ?
`, hash)
	if err != nil {
		return nil, fmt.Errorf("query release overrides: %w", err)
	}
	defer rows.Close()

	out := make(map[string]ReleaseOverrideRecord)
	for rows.Next() {
		var rec ReleaseOverrideRecord
		var volumeSet, chapterSet int
		if err := rows.Scan(&rec.InfoHash, &rec.ReleaseKey, &rec.VolumeOverride, &rec.ChapterOverride, &volumeSet, &chapterSet, &rec.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan release override: %w", err)
		}
		rec.VolumeSet = volumeSet != 0
		rec.ChapterSet = chapterSet != 0
		out[rec.ReleaseKey] = rec
	}
	return out, rows.Err()
}

// UpsertReleaseOverride stores an explicit volume/chapter override for one release unit.
func (s *Store) UpsertReleaseOverride(ctx context.Context, rec ReleaseOverrideRecord) error {
	hash := strings.ToLower(strings.TrimSpace(rec.InfoHash))
	key := strings.TrimSpace(rec.ReleaseKey)
	if hash == "" || key == "" {
		return errors.New("infoHash and releaseKey are required")
	}
	if rec.UpdatedAt <= 0 {
		rec.UpdatedAt = time.Now().UTC().Unix()
	}
	volumeSet, chapterSet := 0, 0
	if rec.VolumeSet {
		volumeSet = 1
	}
	if rec.ChapterSet {
		chapterSet = 1
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO release_overrides (info_hash, release_key, volume_override, chapter_override, volume_set, chapter_set, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(info_hash, release_key) DO UPDATE SET
	volume_override = excluded.volume_override,
	chapter_override = excluded.chapter_override,
	volume_set = excluded.volume_set,
	chapter_set = excluded.chapter_set,
	updated_at = excluded.updated_at
`, hash, key, strings.TrimSpace(rec.VolumeOverride), strings.TrimSpace(rec.ChapterOverride), volumeSet, chapterSet, rec.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upsert release override: %w", err)
	}
	return nil
}

// DeleteReleaseOverride clears an explicit override for one release unit.
func (s *Store) DeleteReleaseOverride(ctx context.Context, infoHash, releaseKey string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	key := strings.TrimSpace(releaseKey)
	if hash == "" || key == "" {
		return errors.New("infoHash and releaseKey are required")
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM release_overrides WHERE info_hash = ? AND release_key = ?`, hash, key); err != nil {
		return fmt.Errorf("delete release override: %w", err)
	}
	return nil
}

// ListTorrentsByFileNormalizedSeries returns torrents that contain at least one file matching any normalized series key.
func (s *Store) ListTorrentsByFileNormalizedSeries(ctx context.Context, norms []string, limit int) ([]TorrentRecord, error) {
	if len(norms) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 200
	}
	placeholders := make([]string, len(norms))
	args := make([]any, 0, len(norms)+1)
	for i, n := range norms {
		placeholders[i] = "?"
		args = append(args, n)
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
SELECT t.info_hash, t.nyaa_id, t.title, t.raw_metainfo, t.category, t.size, t.size_label,
       t.seeders, t.leechers, t.completed, t.published_at, t.updated_at
FROM torrents t
WHERE EXISTS (
	SELECT 1 FROM torrent_files tf
	WHERE tf.info_hash = t.info_hash AND tf.normalized_series IN (%s)
)
ORDER BY t.published_at DESC, t.updated_at DESC
LIMIT ?
`, strings.Join(placeholders, ","))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TorrentRecord
	for rows.Next() {
		rec, err := scanTorrentRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// HasTorrentFiles reports whether file-list metadata is already cached for an infohash.
func (s *Store) HasTorrentFiles(ctx context.Context, infoHash string) (bool, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(1) FROM torrent_files WHERE info_hash = ?`, hash).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// GetNyaaQueryCache fetches a non-expired cached Nyaa query page.
func (s *Store) GetNyaaQueryCache(ctx context.Context, cacheKey string, now time.Time) (*NyaaQueryCache, error) {
	var rawIDs string
	var hasNext int
	var expiresAt int64
	err := s.db.QueryRowContext(ctx, `
SELECT nyaa_ids_json, has_next, expires_at
FROM nyaa_query_cache
WHERE cache_key = ?
`, cacheKey).Scan(&rawIDs, &hasNext, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiresAt <= now.UTC().Unix() {
		return nil, nil
	}

	var ids []int64
	if err := json.Unmarshal([]byte(rawIDs), &ids); err != nil {
		return nil, fmt.Errorf("unmarshal cached nyaa_ids: %w", err)
	}
	return &NyaaQueryCache{
		CacheKey:  cacheKey,
		NyaaIDs:   ids,
		HasNext:   hasNext != 0,
		ExpiresAt: expiresAt,
	}, nil
}

// SetNyaaQueryCache saves a Nyaa search/browse query cache entry with TTL.
func (s *Store) SetNyaaQueryCache(ctx context.Context, cacheKey string, nyaaIDs []int64, hasNext bool, expiresAt time.Time) error {
	rawIDs, err := json.Marshal(nyaaIDs)
	if err != nil {
		return err
	}
	nextInt := 0
	if hasNext {
		nextInt = 1
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO nyaa_query_cache (cache_key, nyaa_ids_json, has_next, expires_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(cache_key) DO UPDATE SET
	nyaa_ids_json = excluded.nyaa_ids_json,
	has_next = excluded.has_next,
	expires_at = excluded.expires_at
`, cacheKey, string(rawIDs), nextInt, expiresAt.UTC().Unix())
	return err
}

// DeleteTorrent deletes a torrent catalog record (and cascading torrent_files) by infohash.
func (s *Store) DeleteTorrent(ctx context.Context, infoHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM torrents WHERE info_hash = ?`, strings.ToLower(strings.TrimSpace(infoHash)))
	return err
}

// UpdateTorrentCategory updates a torrent's category, allowing the explicit empty Uncategorized value.
func (s *Store) UpdateTorrentCategory(ctx context.Context, infoHash, category string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	cat := strings.TrimSpace(category)
	switch cat {
	case "", "3_1", "3_2", "3_3":
	default:
		return fmt.Errorf("invalid category %q", category)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE torrents SET category = ?, updated_at = ? WHERE info_hash = ?`, cat, time.Now().UTC().Unix(), hash)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return fmt.Errorf("torrent %s not found", hash)
	}
	return nil
}

// PruneUnusedTorrents deletes catalog torrents (and cascaded torrent_files) not referenced by
// p2p_torrents or debrid_downloads, and clears nyaa_query_cache so cached queries do not point
// to deleted torrent IDs. Title mappings are never modified.
func (s *Store) PruneUnusedTorrents(ctx context.Context) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, `
		DELETE FROM torrents
		WHERE LOWER(info_hash) NOT IN (SELECT LOWER(info_hash) FROM p2p_torrents)
		  AND LOWER(info_hash) NOT IN (SELECT LOWER(info_hash) FROM debrid_downloads)
	`)
	if err != nil {
		return 0, err
	}
	pruned, _ := res.RowsAffected()

	if _, err := tx.ExecContext(ctx, `DELETE FROM nyaa_query_cache`); err != nil {
		return 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return pruned, nil
}

// MarkSeriesBrowsed records the last time each series appeared in a non-search browse listing.
func (s *Store) MarkSeriesBrowsed(ctx context.Context, seriesIDs []string, at time.Time) error {
	return s.markSeriesDiscovery(ctx, seriesIDs, false, at)
}

// MarkSeriesSearched records the last time each series was seen via search or explicit discovery.
func (s *Store) MarkSeriesSearched(ctx context.Context, seriesIDs []string, at time.Time) error {
	return s.markSeriesDiscovery(ctx, seriesIDs, true, at)
}

func (s *Store) markSeriesDiscovery(ctx context.Context, seriesIDs []string, searched bool, at time.Time) error {
	if len(seriesIDs) == 0 {
		return nil
	}
	ts := at.UTC().Unix()
	query := `
INSERT INTO series_discovery (series_id, last_browsed_at)
VALUES (?, ?)
ON CONFLICT(series_id) DO UPDATE SET
	last_browsed_at = excluded.last_browsed_at`
	if searched {
		query = `
INSERT INTO series_discovery (series_id, last_searched_at)
VALUES (?, ?)
ON CONFLICT(series_id) DO UPDATE SET
	last_searched_at = excluded.last_searched_at`
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer stmt.Close()

	seen := make(map[string]struct{}, len(seriesIDs))
	for _, raw := range seriesIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		if _, err := stmt.ExecContext(ctx, id, ts); err != nil {
			return fmt.Errorf("mark series discovery %s: %w", id, err)
		}
	}
	return tx.Commit()
}

// GetSeriesDiscovery retrieves browse and search timestamps for a canonical series ID.
func (s *Store) GetSeriesDiscovery(ctx context.Context, seriesID string) (*SeriesDiscoveryRecord, error) {
	id := strings.TrimSpace(seriesID)
	if id == "" {
		return nil, nil
	}
	var rec SeriesDiscoveryRecord
	err := s.db.QueryRowContext(ctx, `
SELECT series_id, last_browsed_at, last_searched_at
FROM series_discovery
WHERE series_id = ?
`, id).Scan(&rec.SeriesID, &rec.LastBrowsedAt, &rec.LastSearchedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store provides SQLite WAL persistence for Nyaa torrents, file lists, caches, mappings, P2P state, and settings.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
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

// P2PTorrentRecord tracks P2P / Debrid-to-local download/seeding state and retention flags.
type P2PTorrentRecord struct {
	InfoHash      string `json:"infoHash"`
	State         string `json:"state"`
	Source        string `json:"source,omitempty"`
	Provider      string `json:"provider,omitempty"`
	StoragePath   string `json:"storagePath"`
	External      bool   `json:"external"`
	SelectedFiles []int  `json:"selectedFiles"`
	BytesDone     int64  `json:"bytesDone"`
	BytesUploaded int64  `json:"bytesUploaded"`
	Pinned        bool   `json:"pinned"`
	AddedAt       int64  `json:"addedAt"`
	LastAccessed  int64  `json:"lastAccessedAt"`
	CompletedAt   int64  `json:"completedAt"`
}

// P2PTorrentWithMeta pairs a tracked local torrent row with its joined catalog metadata.
type P2PTorrentWithMeta struct {
	P2PTorrentRecord
	Title     string
	Category  string
	TotalSize int64
}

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

// DebridCacheRecord stores cached Debrid torrent availability and file metadata scoped per provider.
type DebridCacheRecord struct {
	Provider  string            `json:"provider"`
	InfoHash  string            `json:"infoHash"`
	Cached    bool              `json:"cached"`
	FilesJSON json.RawMessage   `json:"filesJson"`
	CDNURLs   map[string]string `json:"cdnUrls"`
	ExpiresAt int64             `json:"expiresAt"`
}

// SeriesDiscoveryRecord tracks when a series was last seen in browse vs search/discover.
type SeriesDiscoveryRecord struct {
	SeriesID       string `json:"seriesId"`
	LastBrowsedAt  int64  `json:"lastBrowsedAt"`
	LastSearchedAt int64  `json:"lastSearchedAt"`
}

// CacheStats summarizes SQLite cache row counts and P2P storage footprint.
type CacheStats struct {
	TorrentsCount      int64 `json:"torrentsCount"`
	MetainfoCount      int64 `json:"metainfoCount"`
	TorrentFilesCount  int64 `json:"torrentFilesCount"`
	NyaaQueryCache     int64 `json:"nyaaQueryCacheCount"`
	MetadataCacheCount int64 `json:"metadataCacheCount"`
	DebridCacheCount   int64 `json:"debridCacheCount"`
	TitleMappingsCount int64 `json:"titleMappingsCount"`
	P2PUnpinnedCount   int64 `json:"p2pUnpinnedCount"`
	P2PUnpinnedBytes   int64 `json:"p2pUnpinnedBytes"`
	P2PPinnedCount     int64 `json:"p2pPinnedCount"`
	P2PPinnedBytes     int64 `json:"p2pPinnedBytes"`
}

// Store wraps SQLite state operations.
type Store struct {
	db *sql.DB
}

// Open opens or initializes the SQLite database at dbPath in WAL mode and runs schema migrations.
func Open(dbPath string) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("dbPath is required")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}

	dsn := dbPath
	if dsn != ":memory:" && !strings.Contains(dsn, "?") {
		dsn = fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)", dbPath)
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		_ = os.Chmod(dbPath, 0o600)
	}
	return s, nil
}

// Close closes the underlying SQLite database connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Ping verifies database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("store is not initialized")
	}
	return s.db.PingContext(ctx)
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS torrents (
	info_hash TEXT PRIMARY KEY,
	nyaa_id INTEGER NOT NULL DEFAULT 0,
	title TEXT NOT NULL,
	raw_metainfo BLOB,
	category TEXT NOT NULL DEFAULT '3_1',
	size INTEGER NOT NULL DEFAULT 0,
	size_label TEXT NOT NULL DEFAULT '',
	seeders INTEGER NOT NULL DEFAULT 0,
	leechers INTEGER NOT NULL DEFAULT 0,
	completed INTEGER NOT NULL DEFAULT 0,
	published_at INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_torrents_nyaa_id ON torrents(nyaa_id);
CREATE INDEX IF NOT EXISTS idx_torrents_published_at ON torrents(published_at DESC);

CREATE TABLE IF NOT EXISTS torrent_files (
	info_hash TEXT NOT NULL,
	file_index INTEGER NOT NULL,
	path TEXT NOT NULL,
	size INTEGER NOT NULL DEFAULT 0,
	parsed_volume TEXT NOT NULL DEFAULT '',
	parsed_chapter TEXT NOT NULL DEFAULT '',
	group_name TEXT NOT NULL DEFAULT '',
	normalized_series TEXT NOT NULL DEFAULT '',
	is_archive INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (info_hash, file_index),
	FOREIGN KEY (info_hash) REFERENCES torrents(info_hash) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS release_overrides (
	info_hash TEXT NOT NULL,
	release_key TEXT NOT NULL,
	volume_override TEXT NOT NULL DEFAULT '',
	chapter_override TEXT NOT NULL DEFAULT '',
	volume_set INTEGER NOT NULL DEFAULT 0,
	chapter_set INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (info_hash, release_key),
	FOREIGN KEY (info_hash) REFERENCES torrents(info_hash) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS nyaa_query_cache (
	cache_key TEXT PRIMARY KEY,
	nyaa_ids_json TEXT NOT NULL DEFAULT '[]',
	has_next INTEGER NOT NULL DEFAULT 0,
	expires_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_nyaa_query_cache_expires ON nyaa_query_cache(expires_at);

CREATE TABLE IF NOT EXISTS metadata_cache (
	anilist_id INTEGER PRIMARY KEY,
	title TEXT NOT NULL,
	alt_titles_json TEXT NOT NULL DEFAULT '[]',
	cover_url TEXT NOT NULL DEFAULT '',
	description TEXT NOT NULL DEFAULT '',
	genres_json TEXT NOT NULL DEFAULT '[]',
	status TEXT NOT NULL DEFAULT '',
	expires_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_metadata_cache_expires ON metadata_cache(expires_at);

CREATE TABLE IF NOT EXISTS title_mappings (
	normalized_title TEXT PRIMARY KEY,
	anilist_id INTEGER NOT NULL DEFAULT 0,
	manual_override INTEGER NOT NULL DEFAULT 0,
	custom_cover_url TEXT NOT NULL DEFAULT '',
	display_title TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS torrent_mappings (
	info_hash TEXT PRIMARY KEY,
	anilist_id INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY (info_hash) REFERENCES torrents(info_hash) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS debrid_cache (
	provider TEXT NOT NULL DEFAULT 'torbox',
	info_hash TEXT NOT NULL,
	cached INTEGER NOT NULL DEFAULT 0,
	files_json TEXT NOT NULL DEFAULT '[]',
	cdn_urls_json TEXT NOT NULL DEFAULT '{}',
	expires_at INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (provider, info_hash)
);

CREATE INDEX IF NOT EXISTS idx_debrid_cache_expires ON debrid_cache(expires_at);

CREATE TABLE IF NOT EXISTS p2p_torrents (
	info_hash TEXT PRIMARY KEY,
	state TEXT NOT NULL DEFAULT 'idle',
	source TEXT NOT NULL DEFAULT '',
	provider TEXT NOT NULL DEFAULT '',
	storage_path TEXT NOT NULL DEFAULT '',
	external INTEGER NOT NULL DEFAULT 0,
	selected_files_json TEXT NOT NULL DEFAULT '[]',
	bytes_done INTEGER NOT NULL DEFAULT 0,
	bytes_uploaded INTEGER NOT NULL DEFAULT 0,
	pinned INTEGER NOT NULL DEFAULT 0,
	added_at INTEGER NOT NULL DEFAULT 0,
	last_accessed_at INTEGER NOT NULL DEFAULT 0,
	completed_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS debrid_downloads (
	info_hash TEXT PRIMARY KEY,
	added_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_debrid_downloads_added_at ON debrid_downloads(added_at DESC);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value_json TEXT NOT NULL,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS series_discovery (
	series_id TEXT PRIMARY KEY,
	last_browsed_at INTEGER NOT NULL DEFAULT 0,
	last_searched_at INTEGER NOT NULL DEFAULT 0
);
`
	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("run sqlite migrations: %w", err)
	}
	if err := s.ensureTableColumns("p2p_torrents", []columnMigration{
		{"storage_path", `ALTER TABLE p2p_torrents ADD COLUMN storage_path TEXT NOT NULL DEFAULT ''`},
		{"external", `ALTER TABLE p2p_torrents ADD COLUMN external INTEGER NOT NULL DEFAULT 0`},
		{"added_at", `ALTER TABLE p2p_torrents ADD COLUMN added_at INTEGER NOT NULL DEFAULT 0`},
		{"source", `ALTER TABLE p2p_torrents ADD COLUMN source TEXT NOT NULL DEFAULT ''`},
		{"provider", `ALTER TABLE p2p_torrents ADD COLUMN provider TEXT NOT NULL DEFAULT ''`},
	}); err != nil {
		return fmt.Errorf("migrate p2p_torrents columns: %w", err)
	}
	if err := s.ensureTableColumns("torrent_files", []columnMigration{
		{"normalized_series", `ALTER TABLE torrent_files ADD COLUMN normalized_series TEXT NOT NULL DEFAULT ''`},
	}); err != nil {
		return fmt.Errorf("migrate torrent_files columns: %w", err)
	}
	if err := s.ensureTableColumns("title_mappings", []columnMigration{
		{"display_title", `ALTER TABLE title_mappings ADD COLUMN display_title TEXT NOT NULL DEFAULT ''`},
	}); err != nil {
		return fmt.Errorf("migrate title_mappings columns: %w", err)
	}
	if err := s.ensureTableColumns("release_overrides", []columnMigration{
		{"volume_set", `ALTER TABLE release_overrides ADD COLUMN volume_set INTEGER NOT NULL DEFAULT 0`},
		{"chapter_set", `ALTER TABLE release_overrides ADD COLUMN chapter_set INTEGER NOT NULL DEFAULT 0`},
	}); err != nil {
		return fmt.Errorf("migrate release_overrides columns: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE release_overrides SET volume_set = 1 WHERE volume_set = 0 AND volume_override != ''`); err != nil {
		return fmt.Errorf("backfill release_overrides volume_set: %w", err)
	}
	if _, err := s.db.Exec(`UPDATE release_overrides SET chapter_set = 1 WHERE chapter_set = 0 AND chapter_override != ''`); err != nil {
		return fmt.Errorf("backfill release_overrides chapter_set: %w", err)
	}
	if err := s.migrateDebridCacheTable(); err != nil {
		return fmt.Errorf("migrate debrid_cache table: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_p2p_torrents_lru ON p2p_torrents(pinned, last_accessed_at)`); err != nil {
		return fmt.Errorf("create p2p lru index: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_torrent_files_norm_series ON torrent_files(normalized_series)`); err != nil {
		return fmt.Errorf("create torrent_files normalized_series index: %w", err)
	}
	return nil
}

type columnMigration struct {
	col string
	sql string
}

func (s *Store) migrateDebridCacheTable() error {
	rows, err := s.db.Query(`PRAGMA table_info(debrid_cache)`)
	if err != nil {
		return err
	}
	hasProvider := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "provider" {
			hasProvider = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	if hasProvider {
		return nil
	}
	// debrid_cache is a short-lived transient cache (15m TTL); recreate with composite (provider, info_hash) key.
	_, err = s.db.Exec(`
DROP TABLE IF EXISTS debrid_cache;
CREATE TABLE debrid_cache (
	provider TEXT NOT NULL DEFAULT 'torbox',
	info_hash TEXT NOT NULL,
	cached INTEGER NOT NULL DEFAULT 0,
	files_json TEXT NOT NULL DEFAULT '[]',
	cdn_urls_json TEXT NOT NULL DEFAULT '{}',
	expires_at INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (provider, info_hash)
);
CREATE INDEX IF NOT EXISTS idx_debrid_cache_expires ON debrid_cache(expires_at);
`)
	return err
}

func (s *Store) ensureTableColumns(table string, alterStmts []columnMigration) error {
	existing := make(map[string]bool)
	rows, err := s.db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, a := range alterStmts {
		if !existing[a.col] {
			if _, err := s.db.Exec(a.sql); err != nil {
				return err
			}
		}
	}
	return nil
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

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// TorrentCatalogStatus summarizes local SQLite presence for a batch of infohashes.
type TorrentCatalogStatus struct {
	InCatalog map[string]bool
	Inspected map[string]bool
	P2PStates map[string]string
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

// GetSetting retrieves a single JSON-encoded setting value by key.
func (s *Store) GetSetting(ctx context.Context, key string) (json.RawMessage, bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value_json FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw), true, nil
}

// SetSetting persists a JSON-encoded setting value by key.
func (s *Store) SetSetting(ctx context.Context, key string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal setting %q: %w", key, err)
	}
	_, err = s.db.ExecContext(ctx, `
INSERT INTO settings (key, value_json, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET
	value_json = excluded.value_json,
	updated_at = excluded.updated_at
`, key, string(encoded), time.Now().UTC().Unix())
	return err
}

// SetSettings atomically persists set (JSON-encoded) and removes del within one transaction.
func (s *Store) SetSettings(ctx context.Context, set map[string]any, del []string) error {
	if len(set) == 0 && len(del) == 0 {
		return nil
	}
	encoded := make(map[string]string, len(set))
	for key, value := range set {
		raw, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("marshal setting %q: %w", key, err)
		}
		encoded[key] = string(raw)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin settings tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC().Unix()
	for key, raw := range encoded {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO settings (key, value_json, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET
	value_json = excluded.value_json,
	updated_at = excluded.updated_at
`, key, raw, now); err != nil {
			return fmt.Errorf("save setting %q: %w", key, err)
		}
	}
	for _, key := range del {
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key); err != nil {
			return fmt.Errorf("delete setting %q: %w", key, err)
		}
	}
	return tx.Commit()
}

// GetAllSettings returns all persisted settings keyed by setting name.
func (s *Store) GetAllSettings(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value_json FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]json.RawMessage)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = json.RawMessage(v)
	}
	return out, rows.Err()
}

// DeleteSetting removes a setting key.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// UpsertP2PTorrent persists P2P torrent download/seeding state and retention flags.
func (s *Store) UpsertP2PTorrent(ctx context.Context, rec P2PTorrentRecord) error {
	hash := strings.ToLower(strings.TrimSpace(rec.InfoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	state := strings.TrimSpace(rec.State)
	if state == "" {
		state = "idle"
	}
	selectedJSON, err := json.Marshal(rec.SelectedFiles)
	if err != nil {
		return fmt.Errorf("marshal selected files: %w", err)
	}
	if rec.SelectedFiles == nil {
		selectedJSON = []byte("[]")
	}
	pinnedInt := 0
	if rec.Pinned {
		pinnedInt = 1
	}
	extInt := 0
	if rec.External {
		extInt = 1
	}
	addedAt := rec.AddedAt
	if addedAt == 0 {
		switch {
		case rec.CompletedAt > 0:
			addedAt = rec.CompletedAt
		case rec.LastAccessed > 0:
			addedAt = rec.LastAccessed
		default:
			addedAt = time.Now().UTC().Unix()
		}
	}

	_, err = s.db.ExecContext(ctx, `
INSERT INTO p2p_torrents (
	info_hash, state, source, provider, storage_path, external, selected_files_json,
	bytes_done, bytes_uploaded, pinned, added_at, last_accessed_at, completed_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(info_hash) DO UPDATE SET
	state = excluded.state,
	source = CASE WHEN excluded.source != '' THEN excluded.source ELSE p2p_torrents.source END,
	provider = CASE WHEN excluded.source != '' THEN excluded.provider WHEN excluded.provider != '' THEN excluded.provider ELSE p2p_torrents.provider END,
	storage_path = CASE WHEN excluded.storage_path != '' THEN excluded.storage_path ELSE p2p_torrents.storage_path END,
	external = excluded.external,
	selected_files_json = excluded.selected_files_json,
	bytes_done = excluded.bytes_done,
	bytes_uploaded = excluded.bytes_uploaded,
	pinned = excluded.pinned,
	added_at = CASE WHEN p2p_torrents.added_at > 0 THEN p2p_torrents.added_at ELSE excluded.added_at END,
	last_accessed_at = excluded.last_accessed_at,
	completed_at = CASE WHEN excluded.completed_at > 0 THEN excluded.completed_at ELSE p2p_torrents.completed_at END
`, hash, state, strings.TrimSpace(rec.Source), strings.TrimSpace(rec.Provider), rec.StoragePath, extInt, string(selectedJSON), rec.BytesDone, rec.BytesUploaded, pinnedInt, addedAt, rec.LastAccessed, rec.CompletedAt)
	return err
}

// GetP2PTorrent fetches P2P state for a single infohash.
func (s *Store) GetP2PTorrent(ctx context.Context, infoHash string) (*P2PTorrentRecord, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	row := s.db.QueryRowContext(ctx, `
SELECT info_hash, state, source, provider, storage_path, external, selected_files_json,
       bytes_done, bytes_uploaded, pinned, added_at, last_accessed_at, completed_at
FROM p2p_torrents
WHERE info_hash = ?
`, hash)
	rec, err := scanP2PTorrentRecord(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListP2PTorrents returns all tracked P2P torrents ordered by most recently accessed first.
func (s *Store) ListP2PTorrents(ctx context.Context) ([]P2PTorrentRecord, error) {
	return s.queryP2PTorrents(ctx, `
SELECT info_hash, state, source, provider, storage_path, external, selected_files_json,
       bytes_done, bytes_uploaded, pinned, added_at, last_accessed_at, completed_at
FROM p2p_torrents
ORDER BY last_accessed_at DESC
`)
}

// ListP2PTorrentsWithMeta returns all tracked local torrents joined with torrent title, category,
// and total size in a single query (avoiding per-row GetTorrentByInfoHash lookups).
func (s *Store) ListP2PTorrentsWithMeta(ctx context.Context) ([]P2PTorrentWithMeta, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT p.info_hash, p.state, p.source, p.provider, p.storage_path, p.external, p.selected_files_json,
       p.bytes_done, p.bytes_uploaded, p.pinned, p.added_at, p.last_accessed_at, p.completed_at,
       COALESCE(t.title, ''), COALESCE(t.category, ''), COALESCE(t.size, 0)
FROM p2p_torrents p
LEFT JOIN torrents t ON t.info_hash = p.info_hash
ORDER BY p.last_accessed_at DESC
`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []P2PTorrentWithMeta
	for rows.Next() {
		var (
			item         P2PTorrentWithMeta
			externalInt  int
			pinnedInt    int
			selectedJSON string
		)
		if err := rows.Scan(
			&item.InfoHash, &item.State, &item.Source, &item.Provider, &item.StoragePath,
			&externalInt, &selectedJSON, &item.BytesDone, &item.BytesUploaded, &pinnedInt,
			&item.AddedAt, &item.LastAccessed, &item.CompletedAt,
			&item.Title, &item.Category, &item.TotalSize,
		); err != nil {
			return nil, err
		}
		item.External = externalInt != 0
		item.Pinned = pinnedInt != 0
		if selectedJSON != "" {
			_ = json.Unmarshal([]byte(selectedJSON), &item.SelectedFiles)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListEvictableTorrents returns unpinned torrents ordered oldest-accessed first for LRU eviction.
func (s *Store) ListEvictableTorrents(ctx context.Context) ([]P2PTorrentRecord, error) {
	return s.queryP2PTorrents(ctx, `
SELECT info_hash, state, source, provider, storage_path, external, selected_files_json,
       bytes_done, bytes_uploaded, pinned, added_at, last_accessed_at, completed_at
FROM p2p_torrents
WHERE pinned = 0
ORDER BY last_accessed_at ASC
`)
}

// RecordDebridDownload records that a user triggered a Debrid download or stream for infoHash.
// Preserves the original added_at timestamp if already recorded.
func (s *Store) RecordDebridDownload(ctx context.Context, infoHash string, addedAt time.Time) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	ts := addedAt.UTC().Unix()
	if addedAt.IsZero() {
		ts = time.Now().UTC().Unix()
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO debrid_downloads (info_hash, added_at)
VALUES (?, ?)
ON CONFLICT(info_hash) DO NOTHING
`, hash, ts)
	return err
}

// DeleteDebridDownload removes infoHash from the server's tracked debrid_downloads table.
func (s *Store) DeleteDebridDownload(ctx context.Context, infoHash string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM debrid_downloads WHERE info_hash = ?`, hash)
	return err
}

// ListDebridDownloadHashes returns the set of lowercase infohashes initiated via Debrid by this server.
func (s *Store) ListDebridDownloadHashes(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT info_hash FROM debrid_downloads`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]struct{})
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return nil, err
		}
		if h := strings.ToLower(strings.TrimSpace(hash)); h != "" {
			out[h] = struct{}{}
		}
	}
	return out, rows.Err()
}

// ListRecentDownloadTorrents returns torrents that have been downloaded/cached via P2P (excluding missing)
// or triggered via Debrid, ordered newest added_at first.
func (s *Store) ListRecentDownloadTorrents(ctx context.Context) ([]TorrentRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT t.info_hash, t.nyaa_id, t.title, t.raw_metainfo, t.category,
       t.size, t.size_label, t.seeders, t.leechers, t.completed,
       t.published_at, t.updated_at
FROM torrents t
INNER JOIN (
	SELECT info_hash, MAX(added_at) AS added_at
	FROM (
		SELECT info_hash,
		       COALESCE(NULLIF(added_at, 0), NULLIF(completed_at, 0), last_accessed_at) AS added_at
		FROM p2p_torrents
		WHERE state != 'missing'
		UNION ALL
		SELECT info_hash, added_at
		FROM debrid_downloads
	)
	GROUP BY info_hash
) r ON r.info_hash = t.info_hash
ORDER BY r.added_at DESC, t.updated_at DESC, t.info_hash ASC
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

// DeleteP2PTorrent deletes a P2P tracking row by infohash.
func (s *Store) DeleteP2PTorrent(ctx context.Context, infoHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM p2p_torrents WHERE info_hash = ?`, strings.ToLower(strings.TrimSpace(infoHash)))
	return err
}

// DeleteTorrent deletes a torrent catalog record (and cascading torrent_files) by infohash.
func (s *Store) DeleteTorrent(ctx context.Context, infoHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM torrents WHERE info_hash = ?`, strings.ToLower(strings.TrimSpace(infoHash)))
	return err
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

// GetManualMappingForAniList returns the preferred manual/custom-cover mapping for an AniList ID.
func (s *Store) GetManualMappingForAniList(ctx context.Context, anilistID int) (*TitleMappingRecord, error) {
	if anilistID <= 0 {
		return nil, nil
	}
	var rec TitleMappingRecord
	var manualInt int
	err := s.db.QueryRowContext(ctx, `
SELECT normalized_title, anilist_id, manual_override, custom_cover_url, display_title, updated_at
FROM title_mappings
WHERE anilist_id = ? AND (manual_override = 1 OR custom_cover_url != '')
ORDER BY manual_override DESC, updated_at DESC, normalized_title ASC
LIMIT 1
`, anilistID).Scan(&rec.NormalizedTitle, &rec.AniListID, &manualInt, &rec.CustomCoverURL, &rec.DisplayTitle, &rec.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.ManualOverride = manualInt != 0
	return &rec, nil
}

// UpsertTitleMapping stores a title mapping; automatic updates never overwrite manual overrides.
func (s *Store) UpsertTitleMapping(ctx context.Context, rec TitleMappingRecord) error {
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
		_, err := s.db.ExecContext(ctx, `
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

	_, err := s.db.ExecContext(ctx, `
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

func escapeLikePattern(raw string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(raw) + "%"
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
		pat := escapeLikePattern(search)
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
	rows, err := s.db.QueryContext(ctx, `
SELECT t.info_hash, t.nyaa_id, t.title, t.raw_metainfo, t.category, t.size, t.size_label,
       t.seeders, t.leechers, t.completed, t.published_at, t.updated_at
FROM torrents t
JOIN torrent_mappings tm ON tm.info_hash = t.info_hash
WHERE tm.anilist_id = ?
ORDER BY t.published_at DESC, t.updated_at DESC
LIMIT ?
`, anilistID, limit)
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

// GetDebridCacheBatch fetches non-expired cached Debrid entries for a provider and batch of infohashes.
func (s *Store) GetDebridCacheBatch(ctx context.Context, provider string, hashes []string, now time.Time) (map[string]DebridCacheRecord, error) {
	out := make(map[string]DebridCacheRecord)
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" || len(hashes) == 0 {
		return out, nil
	}
	placeholders := make([]string, 0, len(hashes))
	args := make([]any, 0, len(hashes)+2)
	args = append(args, prov)
	for _, h := range hashes {
		norm := strings.ToLower(strings.TrimSpace(h))
		if norm == "" {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, norm)
	}
	if len(placeholders) == 0 {
		return out, nil
	}
	args = append(args, now.UTC().Unix())

	query := fmt.Sprintf(`
SELECT provider, info_hash, cached, files_json, cdn_urls_json, expires_at
FROM debrid_cache
WHERE provider = ? AND info_hash IN (%s) AND expires_at > ?
`, strings.Join(placeholders, ","))
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var rec DebridCacheRecord
		var cachedInt int
		var filesRaw, cdnRaw string
		if err := rows.Scan(&rec.Provider, &rec.InfoHash, &cachedInt, &filesRaw, &cdnRaw, &rec.ExpiresAt); err != nil {
			return nil, err
		}
		rec.Cached = cachedInt != 0
		if filesRaw != "" {
			rec.FilesJSON = json.RawMessage(filesRaw)
		}
		if cdnRaw != "" {
			_ = json.Unmarshal([]byte(cdnRaw), &rec.CDNURLs)
		}
		out[rec.InfoHash] = rec
	}
	return out, rows.Err()
}

// UpsertDebridCache inserts or updates provider-scoped Debrid cache records.
func (s *Store) UpsertDebridCache(ctx context.Context, recs []DebridCacheRecord) error {
	if len(recs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO debrid_cache (provider, info_hash, cached, files_json, cdn_urls_json, expires_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(provider, info_hash) DO UPDATE SET
	cached = excluded.cached,
	files_json = excluded.files_json,
	cdn_urls_json = excluded.cdn_urls_json,
	expires_at = excluded.expires_at
`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range recs {
		prov := strings.ToLower(strings.TrimSpace(r.Provider))
		hash := strings.ToLower(strings.TrimSpace(r.InfoHash))
		if prov == "" || hash == "" {
			continue
		}
		cachedInt := 0
		if r.Cached {
			cachedInt = 1
		}
		filesStr := "[]"
		if len(r.FilesJSON) > 0 {
			filesStr = string(r.FilesJSON)
		}
		cdnBytes, err := json.Marshal(r.CDNURLs)
		if err != nil || r.CDNURLs == nil {
			cdnBytes = []byte("{}")
		}
		if _, err := stmt.ExecContext(ctx, prov, hash, cachedInt, filesStr, string(cdnBytes), r.ExpiresAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetCacheStats returns aggregate counts and byte totals across caches and P2P storage.
func (s *Store) GetCacheStats(ctx context.Context) (CacheStats, error) {
	var st CacheStats
	queries := []struct {
		sql string
		dst *int64
	}{
		{`SELECT COUNT(1) FROM torrents`, &st.TorrentsCount},
		{`SELECT COUNT(1) FROM torrents WHERE raw_metainfo IS NOT NULL AND length(raw_metainfo) > 0`, &st.MetainfoCount},
		{`SELECT COUNT(1) FROM torrent_files`, &st.TorrentFilesCount},
		{`SELECT COUNT(1) FROM nyaa_query_cache`, &st.NyaaQueryCache},
		{`SELECT COUNT(1) FROM metadata_cache`, &st.MetadataCacheCount},
		{`SELECT COUNT(1) FROM debrid_cache`, &st.DebridCacheCount},
		{`SELECT COUNT(1) FROM title_mappings`, &st.TitleMappingsCount},
		{`SELECT COUNT(1) FROM p2p_torrents WHERE pinned = 0`, &st.P2PUnpinnedCount},
		{`SELECT COALESCE(SUM(bytes_done), 0) FROM p2p_torrents WHERE pinned = 0`, &st.P2PUnpinnedBytes},
		{`SELECT COUNT(1) FROM p2p_torrents WHERE pinned = 1`, &st.P2PPinnedCount},
		{`SELECT COALESCE(SUM(bytes_done), 0) FROM p2p_torrents WHERE pinned = 1`, &st.P2PPinnedBytes},
	}
	for _, q := range queries {
		if err := s.db.QueryRowContext(ctx, q.sql).Scan(q.dst); err != nil {
			return st, err
		}
	}
	return st, nil
}

// PurgeCache clears transient caches ("nyaa", "metadata", "debrid", or "all") without touching manual mappings.
func (s *Store) PurgeCache(ctx context.Context, scope string) error {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "nyaa":
		for _, stmt := range []string{
			`DELETE FROM nyaa_query_cache`,
			`DELETE FROM series_discovery`,
		} {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	case "metadata":
		for _, stmt := range []string{
			`DELETE FROM metadata_cache`,
			`DELETE FROM title_mappings WHERE manual_override = 0 AND anilist_id = 0`,
		} {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	case "debrid":
		_, err := s.db.ExecContext(ctx, `DELETE FROM debrid_cache`)
		return err
	case "all", "all_caches":
		for _, stmt := range []string{
			`DELETE FROM nyaa_query_cache`,
			`DELETE FROM series_discovery`,
			`DELETE FROM metadata_cache`,
			`DELETE FROM title_mappings WHERE manual_override = 0 AND anilist_id = 0`,
			`DELETE FROM debrid_cache`,
		} {
			if _, err := s.db.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown purge scope %q", scope)
	}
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

func (s *Store) queryP2PTorrents(ctx context.Context, query string, args ...any) ([]P2PTorrentRecord, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []P2PTorrentRecord
	for rows.Next() {
		rec, err := scanP2PTorrentRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTorrentRecord(row rowScanner) (TorrentRecord, error) {
	var rec TorrentRecord
	err := row.Scan(
		&rec.InfoHash, &rec.NyaaID, &rec.Title, &rec.RawMetainfo, &rec.Category,
		&rec.Size, &rec.SizeLabel, &rec.Seeders, &rec.Leechers, &rec.Completed,
		&rec.PublishedAt, &rec.UpdatedAt,
	)
	return rec, err
}

func scanP2PTorrentRecord(row rowScanner) (P2PTorrentRecord, error) {
	var rec P2PTorrentRecord
	var extInt, pinnedInt int
	var selectedJSON string
	err := row.Scan(
		&rec.InfoHash, &rec.State, &rec.Source, &rec.Provider, &rec.StoragePath, &extInt,
		&selectedJSON, &rec.BytesDone, &rec.BytesUploaded, &pinnedInt,
		&rec.AddedAt, &rec.LastAccessed, &rec.CompletedAt,
	)
	if err != nil {
		return rec, err
	}
	rec.External = extInt != 0
	rec.Pinned = pinnedInt != 0
	if selectedJSON != "" {
		_ = json.Unmarshal([]byte(selectedJSON), &rec.SelectedFiles)
	}
	return rec, nil
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package store provides SQLite WAL persistence for Nyaa torrents, file lists, caches, mappings, P2P state, and settings.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"strings"
)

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
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_title_mappings_anilist_id ON title_mappings(anilist_id)`); err != nil {
		return fmt.Errorf("create title_mappings anilist_id index: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_torrent_mappings_anilist_id ON torrent_mappings(anilist_id)`); err != nil {
		return fmt.Errorf("create torrent_mappings anilist_id index: %w", err)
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

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string {
	return likeEscaper.Replace(s)
}

const sqlInChunkSize = 500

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

func (s *Store) queryTorrents(ctx context.Context, query string, args ...any) ([]TorrentRecord, error) {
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

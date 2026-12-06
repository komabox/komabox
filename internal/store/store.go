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
	InfoHash      string `json:"infoHash"`
	FileIndex     int    `json:"fileIndex"`
	Path          string `json:"path"`
	Size          int64  `json:"size"`
	ParsedVolume  string `json:"parsedVolume"`
	ParsedChapter string `json:"parsedChapter"`
	GroupName     string `json:"groupName"`
	IsArchive     bool   `json:"isArchive"`
}

// NyaaQueryCache stores cached Nyaa search/browse page results.
type NyaaQueryCache struct {
	CacheKey  string  `json:"cacheKey"`
	NyaaIDs   []int64 `json:"nyaaIds"`
	HasNext   bool    `json:"hasNext"`
	ExpiresAt int64   `json:"expiresAt"`
}

// P2PTorrentRecord tracks P2P download/seeding state and storage tier ("cache" or "permanent").
type P2PTorrentRecord struct {
	InfoHash      string `json:"infoHash"`
	State         string `json:"state"`
	StorageTier   string `json:"storageTier"`
	StoragePath   string `json:"storagePath"`
	External      bool   `json:"external"`
	SelectedFiles []int  `json:"selectedFiles"`
	BytesDone     int64  `json:"bytesDone"`
	BytesUploaded int64  `json:"bytesUploaded"`
	Pinned        bool   `json:"pinned"`
	LastAccessed  int64  `json:"lastAccessedAt"`
	CompletedAt   int64  `json:"completedAt"`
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
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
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
	is_archive INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (info_hash, file_index),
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
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS debrid_cache (
	info_hash TEXT PRIMARY KEY,
	cached INTEGER NOT NULL DEFAULT 0,
	files_json TEXT NOT NULL DEFAULT '[]',
	cdn_urls_json TEXT NOT NULL DEFAULT '{}',
	expires_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_debrid_cache_expires ON debrid_cache(expires_at);

CREATE TABLE IF NOT EXISTS p2p_torrents (
	info_hash TEXT PRIMARY KEY,
	state TEXT NOT NULL DEFAULT 'idle',
	storage_tier TEXT NOT NULL DEFAULT 'cache',
	storage_path TEXT NOT NULL DEFAULT '',
	external INTEGER NOT NULL DEFAULT 0,
	selected_files_json TEXT NOT NULL DEFAULT '[]',
	bytes_done INTEGER NOT NULL DEFAULT 0,
	bytes_uploaded INTEGER NOT NULL DEFAULT 0,
	pinned INTEGER NOT NULL DEFAULT 0,
	last_accessed_at INTEGER NOT NULL DEFAULT 0,
	completed_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value_json TEXT NOT NULL,
	updated_at INTEGER NOT NULL DEFAULT 0
);
`
	_, err := s.db.Exec(schema)
	if err != nil {
		return fmt.Errorf("run sqlite migrations: %w", err)
	}
	if err := s.ensureP2PColumns(); err != nil {
		return fmt.Errorf("migrate p2p_torrents columns: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_p2p_torrents_lru ON p2p_torrents(storage_tier, pinned, last_accessed_at)`); err != nil {
		return fmt.Errorf("create p2p lru index: %w", err)
	}
	return nil
}

func (s *Store) ensureP2PColumns() error {
	existing := make(map[string]bool)
	rows, err := s.db.Query(`PRAGMA table_info(p2p_torrents)`)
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

	alterStmts := []struct {
		col string
		sql string
	}{
		{"storage_tier", `ALTER TABLE p2p_torrents ADD COLUMN storage_tier TEXT NOT NULL DEFAULT 'cache'`},
		{"storage_path", `ALTER TABLE p2p_torrents ADD COLUMN storage_path TEXT NOT NULL DEFAULT ''`},
		{"external", `ALTER TABLE p2p_torrents ADD COLUMN external INTEGER NOT NULL DEFAULT 0`},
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
	info_hash, file_index, path, size, parsed_volume, parsed_chapter, group_name, is_archive
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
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
			hash, f.FileIndex, f.Path, f.Size, f.ParsedVolume, f.ParsedChapter, f.GroupName, isArc,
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
SELECT info_hash, file_index, path, size, parsed_volume, parsed_chapter, group_name, is_archive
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
			&rec.ParsedVolume, &rec.ParsedChapter, &rec.GroupName, &isArc,
		); err != nil {
			return nil, fmt.Errorf("scan torrent file: %w", err)
		}
		rec.IsArchive = isArc != 0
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

// UpsertP2PTorrent persists P2P torrent download/seeding state and storage tier.
func (s *Store) UpsertP2PTorrent(ctx context.Context, rec P2PTorrentRecord) error {
	hash := strings.ToLower(strings.TrimSpace(rec.InfoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	tier := strings.ToLower(strings.TrimSpace(rec.StorageTier))
	if tier != "permanent" {
		tier = "cache"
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
	lastAcc := rec.LastAccessed
	if lastAcc == 0 {
		lastAcc = time.Now().UTC().Unix()
	}

	_, err = s.db.ExecContext(ctx, `
INSERT INTO p2p_torrents (
	info_hash, state, storage_tier, storage_path, external, selected_files_json,
	bytes_done, bytes_uploaded, pinned, last_accessed_at, completed_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(info_hash) DO UPDATE SET
	state = excluded.state,
	storage_tier = excluded.storage_tier,
	storage_path = CASE WHEN excluded.storage_path != '' THEN excluded.storage_path ELSE p2p_torrents.storage_path END,
	external = excluded.external,
	selected_files_json = excluded.selected_files_json,
	bytes_done = excluded.bytes_done,
	bytes_uploaded = excluded.bytes_uploaded,
	pinned = excluded.pinned,
	last_accessed_at = excluded.last_accessed_at,
	completed_at = CASE WHEN excluded.completed_at > 0 THEN excluded.completed_at ELSE p2p_torrents.completed_at END
`, hash, state, tier, rec.StoragePath, extInt, string(selectedJSON), rec.BytesDone, rec.BytesUploaded, pinnedInt, lastAcc, rec.CompletedAt)
	return err
}

// GetP2PTorrent fetches P2P state for a single infohash.
func (s *Store) GetP2PTorrent(ctx context.Context, infoHash string) (*P2PTorrentRecord, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	row := s.db.QueryRowContext(ctx, `
SELECT info_hash, state, storage_tier, storage_path, external, selected_files_json,
       bytes_done, bytes_uploaded, pinned, last_accessed_at, completed_at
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
SELECT info_hash, state, storage_tier, storage_path, external, selected_files_json,
       bytes_done, bytes_uploaded, pinned, last_accessed_at, completed_at
FROM p2p_torrents
ORDER BY last_accessed_at DESC
`)
}

// ListEvictableCacheTorrents returns unpinned cache-tier torrents ordered oldest-accessed first for LRU eviction.
// Permanent-tier torrents are never returned.
func (s *Store) ListEvictableCacheTorrents(ctx context.Context) ([]P2PTorrentRecord, error) {
	return s.queryP2PTorrents(ctx, `
SELECT info_hash, state, storage_tier, storage_path, external, selected_files_json,
       bytes_done, bytes_uploaded, pinned, last_accessed_at, completed_at
FROM p2p_torrents
WHERE storage_tier = 'cache' AND pinned = 0
ORDER BY last_accessed_at ASC
`)
}

// DeleteP2PTorrent deletes a P2P tracking row by infohash.
func (s *Store) DeleteP2PTorrent(ctx context.Context, infoHash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM p2p_torrents WHERE info_hash = ?`, strings.ToLower(strings.TrimSpace(infoHash)))
	return err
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
		&rec.InfoHash, &rec.State, &rec.StorageTier, &rec.StoragePath, &extInt,
		&selectedJSON, &rec.BytesDone, &rec.BytesUploaded, &pinnedInt,
		&rec.LastAccessed, &rec.CompletedAt,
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

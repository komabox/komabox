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

// GetCacheStats returns aggregate counts and byte totals across caches and P2P storage.
func (s *Store) GetCacheStats(ctx context.Context) (CacheStats, error) {
	var st CacheStats
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return st, err
	}
	defer func() { _ = tx.Rollback() }()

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
		if err := tx.QueryRowContext(ctx, q.sql).Scan(q.dst); err != nil {
			return st, err
		}
	}
	if err := tx.Commit(); err != nil {
		return st, err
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

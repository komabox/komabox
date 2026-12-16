// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DebridCacheRecord stores cached Debrid torrent availability and file metadata scoped per provider.
type DebridCacheRecord struct {
	Provider  string            `json:"provider"`
	InfoHash  string            `json:"infoHash"`
	Cached    bool              `json:"cached"`
	FilesJSON json.RawMessage   `json:"filesJson"`
	CDNURLs   map[string]string `json:"cdnUrls"`
	ExpiresAt int64             `json:"expiresAt"`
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
	return s.queryTorrents(ctx, `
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
}

// GetDebridCacheBatch fetches non-expired cached Debrid entries for a provider and batch of infohashes.
func (s *Store) GetDebridCacheBatch(ctx context.Context, provider string, hashes []string, now time.Time) (map[string]DebridCacheRecord, error) {
	out := make(map[string]DebridCacheRecord)
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" || len(hashes) == 0 {
		return out, nil
	}
	clean := make([]string, 0, len(hashes))
	seen := make(map[string]struct{}, len(hashes))
	for _, h := range hashes {
		norm := strings.ToLower(strings.TrimSpace(h))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		clean = append(clean, norm)
	}
	if len(clean) == 0 {
		return out, nil
	}
	nowUnix := now.UTC().Unix()
	for start := 0; start < len(clean); start += sqlInChunkSize {
		end := min(start+sqlInChunkSize, len(clean))
		chunk := clean[start:end]
		placeholders := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)+2)
		args = append(args, prov)
		for i, norm := range chunk {
			placeholders[i] = "?"
			args = append(args, norm)
		}
		args = append(args, nowUnix)

		query := fmt.Sprintf(`
SELECT provider, info_hash, cached, files_json, cdn_urls_json, expires_at
FROM debrid_cache
WHERE provider = ? AND info_hash IN (%s) AND expires_at > ?
`, strings.Join(placeholders, ","))
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var rec DebridCacheRecord
			var cachedInt int
			var filesRaw, cdnRaw string
			if err := rows.Scan(&rec.Provider, &rec.InfoHash, &cachedInt, &filesRaw, &cdnRaw, &rec.ExpiresAt); err != nil {
				_ = rows.Close()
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
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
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

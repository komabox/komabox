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

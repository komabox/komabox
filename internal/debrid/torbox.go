// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TorBoxClient implements DebridClient against the TorBox v1 API.
type TorBoxClient struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
	queueMu   sync.Mutex
}

// NewTorBoxClient creates a TorBox v1 client.
func NewTorBoxClient(baseURL, apiKey, userAgent string, httpClient *http.Client) *TorBoxClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.torbox.app"
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &TorBoxClient{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:    strings.TrimSpace(apiKey),
		userAgent: userAgent,
		http:      httpClient,
	}
}

// Name returns the Debrid provider identifier ("torbox").
func (c *TorBoxClient) Name() string {
	return "torbox"
}

// Enabled reports whether an API key is configured.
func (c *TorBoxClient) Enabled() bool {
	return c != nil && c.apiKey != ""
}

// SupportsCacheCheck reports that TorBox supports bulk hash cache checks.
func (c *TorBoxClient) SupportsCacheCheck() bool {
	return true
}

type torboxEnvelope struct {
	Success bool            `json:"success"`
	Error   any             `json:"error"`
	Detail  string          `json:"detail"`
	Data    json.RawMessage `json:"data"`
}

type torboxFile struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"short_name"`
	Size      int64  `json:"size"`
}

type torboxTorrent struct {
	ID               int          `json:"id"`
	Hash             string       `json:"hash"`
	Name             string       `json:"name"`
	Size             int64        `json:"size"`
	DownloadPresent  *bool        `json:"download_present"`
	DownloadFinished *bool        `json:"download_finished"`
	DownloadState    string       `json:"download_state"`
	Progress         float64      `json:"progress"`
	Files            []torboxFile `json:"files"`
}

// CheckCached queries TorBox for cached status and file listings in batches of 100.
func (c *TorBoxClient) CheckCached(ctx context.Context, hashes []string) (map[string]CachedTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("torbox api key not configured")
	}
	result := make(map[string]CachedTorrent)
	if len(hashes) == 0 {
		return result, nil
	}

	const batchSize = 100
	for start := 0; start < len(hashes); start += batchSize {
		end := start + batchSize
		if end > len(hashes) {
			end = len(hashes)
		}

		params := url.Values{}
		params.Set("hash", strings.Join(hashes[start:end], ","))
		params.Set("format", "list")
		params.Set("list_files", "true")

		var env torboxEnvelope
		if err := c.doJSON(ctx, http.MethodGet, "/v1/api/torrents/checkcached?"+params.Encode(), nil, "", true, &env); err != nil {
			return nil, err
		}
		if len(env.Data) == 0 || string(env.Data) == "null" {
			continue
		}

		var items []torboxTorrent
		if err := json.Unmarshal(env.Data, &items); err != nil {
			return nil, fmt.Errorf("decode torbox checkcached data: %w", err)
		}
		for _, item := range items {
			h := strings.ToLower(strings.TrimSpace(item.Hash))
			if h == "" {
				continue
			}
			result[h] = CachedTorrent{
				Hash:  h,
				Name:  item.Name,
				Size:  item.Size,
				Files: convertTorBoxFiles(item.Files),
			}
		}
	}
	return result, nil
}

// ListUserTorrents returns torrents currently in the user's TorBox account.
func (c *TorBoxClient) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	return c.listUserTorrents(ctx, false)
}

// ListUserTorrentsFresh returns torrents currently in the user's TorBox account, bypassing TorBox's API cache.
func (c *TorBoxClient) ListUserTorrentsFresh(ctx context.Context) ([]UserTorrent, error) {
	return c.listUserTorrents(ctx, true)
}

func (c *TorBoxClient) listUserTorrents(ctx context.Context, bypassCache bool) ([]UserTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("torbox api key not configured")
	}
	items, err := c.fetchUserTorrents(ctx, true, bypassCache)
	if err != nil {
		return nil, err
	}
	out := make([]UserTorrent, 0, len(items))
	for _, item := range items {
		out = append(out, UserTorrent{
			ID:       strconv.Itoa(item.ID),
			Hash:     strings.ToLower(strings.TrimSpace(item.Hash)),
			Name:     item.Name,
			Size:     item.Size,
			Progress: normalizeProgress(item.Progress),
			State:    strings.TrimSpace(item.DownloadState),
			Ready:    isTorBoxReady(item),
			Files:    convertTorBoxFiles(item.Files),
		})
	}
	return out, nil
}

// ResolveOrQueueFile resolves a CDN URL for a cached file or queues an uncached torrent when allowUncached is true.
func (c *TorBoxClient) ResolveOrQueueFile(
	ctx context.Context,
	magnet, infoHash, filePath string,
	allowUncached bool,
) (ResolveResult, error) {
	if !c.Enabled() {
		return ResolveResult{}, errors.New("torbox api key not configured")
	}
	targetHash := strings.ToLower(strings.TrimSpace(infoHash))

	c.queueMu.Lock()
	t, found, err := c.findUserTorrentByHash(ctx, targetHash)
	if err != nil {
		c.queueMu.Unlock()
		return ResolveResult{}, err
	}

	if !found {
		tid, err := c.createTorrent(ctx, magnet, targetHash, allowUncached)
		if err != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, err
		}
		t, err = c.getUserTorrentByID(ctx, tid)
		if err != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, err
		}
	}
	c.queueMu.Unlock()

	if !isTorBoxReady(t) {
		return ResolveResult{
			Ready:    false,
			Progress: normalizeProgress(t.Progress),
			State:    strings.TrimSpace(t.DownloadState),
		}, nil
	}

	if len(t.Files) == 0 && t.ID > 0 {
		detailed, err := c.getUserTorrentByID(ctx, t.ID)
		if err != nil {
			return ResolveResult{}, err
		}
		t = detailed
	}
	if len(t.Files) == 0 {
		return ResolveResult{
			Ready:    false,
			Progress: normalizeProgress(t.Progress),
			State:    strings.TrimSpace(t.DownloadState),
		}, nil
	}

	fileID, err := selectTorBoxFileID(t.Files, filePath)
	if err != nil {
		return ResolveResult{}, err
	}

	dlURL, err := c.requestDownloadLink(ctx, t.ID, fileID)
	if err != nil {
		return ResolveResult{}, err
	}
	return ResolveResult{
		Ready:    true,
		URL:      dlURL,
		Progress: 1,
		State:    strings.TrimSpace(t.DownloadState),
	}, nil
}

func (c *TorBoxClient) fetchUserTorrents(ctx context.Context, includeFiles, bypassCache bool) ([]torboxTorrent, error) {
	params := url.Values{}
	if includeFiles {
		params.Set("files", "true")
	}
	if bypassCache {
		params.Set("bypass_cache", "true")
	}
	endpoint := "/v1/api/torrents/mylist"
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	var env torboxEnvelope
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, "", true, &env); err != nil {
		return nil, err
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return nil, nil
	}
	var items []torboxTorrent
	if err := json.Unmarshal(env.Data, &items); err != nil {
		return nil, fmt.Errorf("decode torbox mylist: %w", err)
	}
	return items, nil
}

func (c *TorBoxClient) findUserTorrentByHash(ctx context.Context, targetHash string) (torboxTorrent, bool, error) {
	items, err := c.fetchUserTorrents(ctx, false, true)
	if err != nil {
		return torboxTorrent{}, false, err
	}
	for _, item := range items {
		if strings.EqualFold(item.Hash, targetHash) {
			return item, true, nil
		}
	}
	return torboxTorrent{}, false, nil
}

func (c *TorBoxClient) getUserTorrentByID(ctx context.Context, torrentID int) (torboxTorrent, error) {
	var env torboxEnvelope
	endpoint := fmt.Sprintf("/v1/api/torrents/mylist?id=%d&files=true&bypass_cache=true", torrentID)
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, "", true, &env); err != nil {
		return torboxTorrent{}, err
	}
	var item torboxTorrent
	if err := json.Unmarshal(env.Data, &item); err != nil {
		return torboxTorrent{}, fmt.Errorf("decode torbox torrent %d: %w", torrentID, err)
	}
	return item, nil
}

func (c *TorBoxClient) createTorrent(ctx context.Context, magnet, infoHash string, allowUncached bool) (int, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("magnet", magnet)
	if name := magnetDisplayName(magnet); name != "" && !strings.EqualFold(name, infoHash) {
		_ = mw.WriteField("name", name)
	}
	_ = mw.WriteField("seed", "1")
	if !allowUncached {
		_ = mw.WriteField("add_only_if_cached", "true")
	}
	if err := mw.Close(); err != nil {
		return 0, fmt.Errorf("build createtorrent form: %w", err)
	}

	var env torboxEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/v1/api/torrents/createtorrent", body.Bytes(), mw.FormDataContentType(), true, &env); err != nil {
		return 0, err
	}
	var created struct {
		TorrentID int `json:"torrent_id"`
	}
	if err := json.Unmarshal(env.Data, &created); err != nil {
		return 0, fmt.Errorf("decode torbox createtorrent: %w", err)
	}
	if created.TorrentID == 0 {
		return 0, errors.New("torbox createtorrent returned torrent_id 0")
	}
	return created.TorrentID, nil
}

func (c *TorBoxClient) requestDownloadLink(ctx context.Context, torrentID, fileID int) (string, error) {
	params := url.Values{}
	params.Set("token", c.apiKey)
	params.Set("torrent_id", strconv.Itoa(torrentID))
	params.Set("file_id", strconv.Itoa(fileID))

	var env torboxEnvelope
	if err := c.doJSON(ctx, http.MethodGet, "/v1/api/torrents/requestdl?"+params.Encode(), nil, "", false, &env); err != nil {
		return "", err
	}
	var dlURL string
	if err := json.Unmarshal(env.Data, &dlURL); err != nil {
		return "", fmt.Errorf("decode torbox requestdl url: %w", err)
	}
	if dlURL == "" {
		return "", errors.New("torbox requestdl returned empty url")
	}
	return dlURL, nil
}

// DeleteTorrent removes a torrent from the user's TorBox account.
func (c *TorBoxClient) DeleteTorrent(ctx context.Context, torrentID string) error {
	if !c.Enabled() {
		return errors.New("torbox api key not configured")
	}
	id, err := strconv.Atoi(strings.TrimSpace(torrentID))
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid torbox torrent id %q", torrentID)
	}
	payload, err := json.Marshal(map[string]any{
		"torrent_id": id,
		"operation":  "delete",
	})
	if err != nil {
		return err
	}
	var env torboxEnvelope
	return c.doJSON(ctx, http.MethodPost, "/v1/api/torrents/controltorrent", payload, "application/json", true, &env)
}

func (c *TorBoxClient) doJSON(
	ctx context.Context,
	method, pathAndQuery string,
	payload []byte,
	contentType string,
	useBearer bool,
	dst *torboxEnvelope,
) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if useBearer {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	endpointPath, _, _ := strings.Cut(pathAndQuery, "?")
	resp, err := c.http.Do(req)
	if err != nil {
		logger.WarnContext(ctx, "torbox request failed", "provider", "torbox", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("torbox request failed: %w", err)
	}
	defer resp.Body.Close()

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			logger.WarnContext(ctx, "torbox error response", "provider", "torbox", "method", method, "path", endpointPath, "status", resp.StatusCode)
			return fmt.Errorf("torbox status %d", resp.StatusCode)
		}
		logger.WarnContext(ctx, "torbox response decode failed", "provider", "torbox", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("decode torbox response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !dst.Success {
		logger.WarnContext(ctx, "torbox api error", "provider", "torbox", "method", method, "path", endpointPath, "status", resp.StatusCode, "detail", dst.Detail, "error", dst.Error)
		return fmt.Errorf("torbox error (status %d): %s (%v)", resp.StatusCode, dst.Detail, dst.Error)
	}
	return nil
}

func convertTorBoxFiles(files []torboxFile) []CachedFile {
	out := make([]CachedFile, 0, len(files))
	for _, f := range files {
		out = append(out, CachedFile{ID: strconv.Itoa(f.ID), Name: f.Name, Size: f.Size})
	}
	return out
}

func selectTorBoxFileID(files []torboxFile, targetPath string) (int, error) {
	candidates := make([]archiveFileCandidate, 0, len(files))
	for i, f := range files {
		candidates = append(candidates, archiveFileCandidate{
			ID:        strconv.Itoa(f.ID),
			Path:      f.Name,
			ShortName: f.ShortName,
			Size:      f.Size,
			Index:     i,
		})
	}
	chosen, err := selectArchiveFile(candidates, targetPath)
	if err != nil {
		return 0, err
	}
	return files[chosen.Index].ID, nil
}

func isTorBoxReady(t torboxTorrent) bool {
	if t.DownloadPresent != nil {
		return *t.DownloadPresent
	}
	switch strings.ToLower(strings.TrimSpace(t.DownloadState)) {
	case "":
		return len(t.Files) > 0
	case "cached", "completed", "uploading", "seeding":
		return len(t.Files) > 0
	default:
		return t.Progress >= 1 && len(t.Files) > 0
	}
}

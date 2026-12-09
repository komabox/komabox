// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DebridLinkClient implements DebridClient against the Debrid-Link v2 API.
type DebridLinkClient struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
	queueMu   sync.Mutex
}

// NewDebridLinkClient creates a Debrid-Link v2 client.
func NewDebridLinkClient(baseURL, apiKey, userAgent string, httpClient *http.Client) *DebridLinkClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://debrid-link.com/api/v2"
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &DebridLinkClient{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:    strings.TrimSpace(apiKey),
		userAgent: userAgent,
		http:      httpClient,
	}
}

// Name returns the Debrid provider identifier ("debridlink").
func (c *DebridLinkClient) Name() string {
	return "debridlink"
}

// Enabled reports whether a Debrid-Link API key is configured.
func (c *DebridLinkClient) Enabled() bool {
	return c != nil && c.apiKey != ""
}

// SupportsCacheCheck reports false because Debrid-Link permanently removed /seedbox/cached.
func (c *DebridLinkClient) SupportsCacheCheck() bool {
	return false
}

type dlEnvelope struct {
	Success    bool            `json:"success"`
	Value      json.RawMessage `json:"value"`
	Error      string          `json:"error"`
	Pagination *struct {
		Next int `json:"next"`
	} `json:"pagination"`
}

type dlFile struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	DownloadURL     string  `json:"downloadUrl"`
	Size            int64   `json:"size"`
	DownloadPercent float64 `json:"downloadPercent"`
}

type dlTorrent struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	HashString      string   `json:"hashString"`
	TotalSize       int64    `json:"totalSize"`
	Status          int      `json:"status"`
	DownloadPercent float64  `json:"downloadPercent"`
	Wait            bool     `json:"wait"`
	Files           []dlFile `json:"files"`
}

// CheckCached returns an empty map because Debrid-Link removed its cache-check endpoint.
func (c *DebridLinkClient) CheckCached(_ context.Context, _ []string) (map[string]CachedTorrent, error) {
	return map[string]CachedTorrent{}, nil
}

// ListUserTorrents returns torrents currently in the user's Debrid-Link seedbox.
func (c *DebridLinkClient) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("debrid-link api key not configured")
	}
	items, err := c.fetchSeedboxList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserTorrent, 0, len(items))
	for _, item := range items {
		files := make([]CachedFile, 0, len(item.Files))
		for _, f := range item.Files {
			files = append(files, CachedFile{
				ID:   f.ID,
				Name: f.Name,
				Size: f.Size,
			})
		}
		out = append(out, UserTorrent{
			ID:       item.ID,
			Hash:     strings.ToLower(strings.TrimSpace(item.HashString)),
			Name:     item.Name,
			Size:     item.TotalSize,
			Progress: normalizeProgress(item.DownloadPercent),
			State:    debridLinkState(item),
			Ready:    isDebridLinkReady(item),
			Files:    files,
		})
	}
	return out, nil
}

// ResolveOrQueueFile probes or resolves a torrent on Debrid-Link and returns the target file's downloadUrl.
func (c *DebridLinkClient) ResolveOrQueueFile(
	ctx context.Context,
	magnet, infoHash, filePath string,
	allowUncached bool,
) (ResolveResult, error) {
	if !c.Enabled() {
		return ResolveResult{}, errors.New("debrid-link api key not configured")
	}
	targetHash := strings.ToLower(strings.TrimSpace(infoHash))

	c.queueMu.Lock()
	items, err := c.fetchSeedboxList(ctx)
	if err != nil {
		c.queueMu.Unlock()
		return ResolveResult{}, err
	}

	t, found := findDebridLinkByHash(items, targetHash)
	createdNew := false
	if !found {
		added, addErr := c.addSeedbox(ctx, magnet)
		if addErr != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, addErr
		}
		t = added
		createdNew = true
	}

	if !isDebridLinkReady(t) {
		if createdNew && !allowUncached {
			delCtx, cancel := cleanupContext(ctx)
			_ = c.removeSeedbox(delCtx, t.ID)
			cancel()
			c.queueMu.Unlock()
			return ResolveResult{}, ErrNotCached
		}
		c.queueMu.Unlock()
		return ResolveResult{
			Ready:    false,
			Progress: normalizeProgress(t.DownloadPercent),
			State:    debridLinkState(t),
		}, nil
	}
	c.queueMu.Unlock()

	candidates := make([]archiveFileCandidate, 0, len(t.Files))
	for i, f := range t.Files {
		if strings.TrimSpace(f.DownloadURL) == "" {
			continue
		}
		candidates = append(candidates, archiveFileCandidate{
			ID:    f.DownloadURL,
			Path:  f.Name,
			Size:  f.Size,
			Index: i,
		})
	}
	if len(candidates) == 0 {
		return ResolveResult{}, errors.New("debrid-link torrent has no downloadable files")
	}
	chosen, err := selectArchiveFile(candidates, filePath)
	if err != nil {
		return ResolveResult{}, err
	}

	return ResolveResult{
		Ready:    true,
		URL:      chosen.ID,
		Progress: 1,
		State:    debridLinkState(t),
	}, nil
}

func (c *DebridLinkClient) fetchSeedboxList(ctx context.Context) ([]dlTorrent, error) {
	var all []dlTorrent
	for page := 0; page < 5; page++ {
		var env dlEnvelope
		endpoint := fmt.Sprintf("/seedbox/list?page=%d&perPage=100", page)
		if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, "", &env); err != nil {
			return nil, err
		}
		if len(env.Value) > 0 && string(env.Value) != "null" {
			var pageItems []dlTorrent
			if err := json.Unmarshal(env.Value, &pageItems); err != nil {
				return nil, fmt.Errorf("decode debrid-link seedbox list: %w", err)
			}
			all = append(all, pageItems...)
		}
		if env.Pagination == nil || env.Pagination.Next < 0 {
			break
		}
	}
	return all, nil
}

func (c *DebridLinkClient) addSeedbox(ctx context.Context, magnet string) (dlTorrent, error) {
	payload, err := json.Marshal(map[string]any{
		"url":   magnet,
		"async": false,
	})
	if err != nil {
		return dlTorrent{}, err
	}
	var env dlEnvelope
	if err := c.doJSON(ctx, http.MethodPost, "/seedbox/add", payload, "application/json", &env); err != nil {
		return dlTorrent{}, err
	}
	var item dlTorrent
	if err := json.Unmarshal(env.Value, &item); err != nil {
		return dlTorrent{}, fmt.Errorf("decode debrid-link seedbox add: %w", err)
	}
	if strings.TrimSpace(item.ID) == "" {
		return dlTorrent{}, errors.New("debrid-link seedbox add returned empty id")
	}
	return item, nil
}

func (c *DebridLinkClient) removeSeedbox(ctx context.Context, torrentID string) error {
	var env dlEnvelope
	return c.doJSON(ctx, http.MethodDelete, "/seedbox/"+url.PathEscape(torrentID)+"/remove", nil, "", &env)
}

// DeleteTorrent removes a seedbox torrent from the user's Debrid-Link account.
func (c *DebridLinkClient) DeleteTorrent(ctx context.Context, torrentID string) error {
	if !c.Enabled() {
		return errors.New("debrid-link api key not configured")
	}
	id := strings.TrimSpace(torrentID)
	if id == "" {
		return errors.New("debrid-link torrent id is required")
	}
	return c.removeSeedbox(ctx, id)
}

func (c *DebridLinkClient) doJSON(ctx context.Context, method, pathAndQuery string, payload []byte, contentType string, dst *dlEnvelope) error {
	var bodyReader io.Reader
	if payload != nil {
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	endpointPath, _, _ := strings.Cut(pathAndQuery, "?")
	resp, err := c.http.Do(req)
	if err != nil {
		logger.WarnContext(ctx, "debrid-link request failed", "provider", "debridlink", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("debrid-link request failed: %w", err)
	}
	defer resp.Body.Close()

	if dst == nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return fmt.Errorf("debrid-link status %d", resp.StatusCode)
		}
		return nil
	}

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			logger.WarnContext(ctx, "debrid-link error response", "provider", "debridlink", "method", method, "path", endpointPath, "status", resp.StatusCode)
			return fmt.Errorf("debrid-link status %d", resp.StatusCode)
		}
		logger.WarnContext(ctx, "debrid-link response decode failed", "provider", "debridlink", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("decode debrid-link response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !dst.Success {
		logger.WarnContext(ctx, "debrid-link api error", "provider", "debridlink", "method", method, "path", endpointPath, "status", resp.StatusCode, "error", dst.Error)
		return fmt.Errorf("debrid-link error (status %d): %s", resp.StatusCode, dst.Error)
	}
	return nil
}

func findDebridLinkByHash(items []dlTorrent, targetHash string) (dlTorrent, bool) {
	var fallback dlTorrent
	var hasFallback bool
	for _, item := range items {
		if !strings.EqualFold(strings.TrimSpace(item.HashString), targetHash) {
			continue
		}
		if isDebridLinkReady(item) {
			return item, true
		}
		if !hasFallback {
			fallback = item
			hasFallback = true
		}
	}
	return fallback, hasFallback
}

func isDebridLinkReady(t dlTorrent) bool {
	return t.DownloadPercent >= 100 && !t.Wait
}

func debridLinkState(t dlTorrent) string {
	if isDebridLinkReady(t) {
		return "completed"
	}
	if t.Wait {
		return "queued"
	}
	return "downloading"
}

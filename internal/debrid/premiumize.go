// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

// PremiumizeClient implements DebridClient against the Premiumize.me API.
type PremiumizeClient struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
	queueMu   sync.Mutex
}

// NewPremiumizeClient creates a Premiumize.me API client.
func NewPremiumizeClient(baseURL, apiKey, userAgent string, httpClient *http.Client) *PremiumizeClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://www.premiumize.me"
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &PremiumizeClient{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:    strings.TrimSpace(apiKey),
		userAgent: userAgent,
		http:      httpClient,
	}
}

// Name returns the Debrid provider identifier ("premiumize").
func (c *PremiumizeClient) Name() string {
	return "premiumize"
}

// Enabled reports whether a Premiumize API key is configured.
func (c *PremiumizeClient) Enabled() bool {
	return c != nil && c.apiKey != ""
}

// SupportsCacheCheck reports that Premiumize supports bulk hash cache checks.
func (c *PremiumizeClient) SupportsCacheCheck() bool {
	return true
}

type pmStatusResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

type pmCacheCheckResponse struct {
	Status   string      `json:"status"`
	Message  string      `json:"message"`
	Response []bool      `json:"response"`
	Filename []string    `json:"filename"`
	Filesize []flexInt64 `json:"filesize"`
}

type pmTransfer struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Progress *float64 `json:"progress"`
	Src      string   `json:"src"`
	FolderID string   `json:"folder_id"`
	FileID   string   `json:"file_id"`
}

type pmTransferListResponse struct {
	Status    string       `json:"status"`
	Message   string       `json:"message"`
	Transfers []pmTransfer `json:"transfers"`
}

type pmDirectDLContent struct {
	Path string    `json:"path"`
	Size flexInt64 `json:"size"`
	Link string    `json:"link"`
}

type pmDirectDLResponse struct {
	Status   string              `json:"status"`
	Message  string              `json:"message"`
	Location string              `json:"location"`
	Filename string              `json:"filename"`
	Filesize flexInt64           `json:"filesize"`
	Content  []pmDirectDLContent `json:"content"`
}

type pmFolderItem struct {
	ID   string    `json:"id"`
	Name string    `json:"name"`
	Type string    `json:"type"`
	Size flexInt64 `json:"size"`
	Link string    `json:"link"`
}

type pmFolderListResponse struct {
	Status  string         `json:"status"`
	Message string         `json:"message"`
	Content []pmFolderItem `json:"content"`
}

type pmItemDetailsResponse struct {
	Status  string    `json:"status"`
	Message string    `json:"message"`
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Size    flexInt64 `json:"size"`
	Link    string    `json:"link"`
}

// CheckCached queries Premiumize for cached torrent status in batches of 100.
func (c *PremiumizeClient) CheckCached(ctx context.Context, hashes []string) (map[string]CachedTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("premiumize api key not configured")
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
		batch := hashes[start:end]

		form := url.Values{}
		for _, h := range batch {
			form.Add("items[]", h)
		}

		var resp pmCacheCheckResponse
		if err := c.doForm(ctx, http.MethodPost, "/api/cache/check", form, &resp); err != nil {
			return nil, err
		}
		if !strings.EqualFold(resp.Status, "success") {
			return nil, fmt.Errorf("premiumize cache check error: %s", resp.Message)
		}
		for i, h := range batch {
			if i >= len(resp.Response) || !resp.Response[i] {
				continue
			}
			nh := strings.ToLower(strings.TrimSpace(h))
			var name string
			if i < len(resp.Filename) {
				name = resp.Filename[i]
			}
			var size int64
			if i < len(resp.Filesize) {
				size = int64(resp.Filesize[i])
			}
			result[nh] = CachedTorrent{
				Hash: nh,
				Name: name,
				Size: size,
			}
		}
	}
	return result, nil
}

// ListUserTorrents returns transfers currently in the user's Premiumize account.
func (c *PremiumizeClient) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("premiumize api key not configured")
	}
	transfers, err := c.fetchTransfers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserTorrent, 0, len(transfers))
	for _, t := range transfers {
		ready := isPremiumizeReady(t.Status)
		var prog float64
		if t.Progress != nil {
			prog = normalizeProgress(*t.Progress)
		}
		if ready {
			prog = 1
		}
		out = append(out, UserTorrent{
			ID:       t.ID,
			Hash:     extractInfoHashFromMagnet(t.Src),
			Name:     t.Name,
			Progress: prog,
			State:    strings.TrimSpace(t.Status),
			Ready:    ready,
		})
	}
	return out, nil
}

// ResolveOrQueueFile resolves a direct download URL via directdl or existing transfers, or queues an uncached magnet.
func (c *PremiumizeClient) ResolveOrQueueFile(
	ctx context.Context,
	magnet, infoHash, filePath string,
	allowUncached bool,
) (ResolveResult, error) {
	if !c.Enabled() {
		return ResolveResult{}, errors.New("premiumize api key not configured")
	}

	// Fast path: directdl resolves cached magnets without creating a persistent cloud transfer.
	if dlURL, ok, err := c.tryDirectDL(ctx, magnet, filePath); err == nil && ok {
		return ResolveResult{
			Ready:    true,
			URL:      dlURL,
			Progress: 1,
			State:    "cached",
		}, nil
	}

	targetHash := strings.ToLower(strings.TrimSpace(infoHash))

	c.queueMu.Lock()
	transfers, err := c.fetchTransfers(ctx)
	if err != nil {
		c.queueMu.Unlock()
		return ResolveResult{}, err
	}
	existing, found := findPremiumizeTransfer(transfers, targetHash)
	if !found {
		if !allowUncached {
			c.queueMu.Unlock()
			return ResolveResult{}, ErrNotCached
		}
		form := url.Values{}
		form.Set("src", magnet)
		var createResp pmStatusResponse
		if err := c.doForm(ctx, http.MethodPost, "/api/transfer/create", form, &createResp); err != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, err
		}
		if !strings.EqualFold(createResp.Status, "success") {
			c.queueMu.Unlock()
			return ResolveResult{}, fmt.Errorf("premiumize transfer create error: %s", createResp.Message)
		}
		c.queueMu.Unlock()
		return ResolveResult{
			Ready:    false,
			Progress: 0,
			State:    "queued",
		}, nil
	}
	c.queueMu.Unlock()

	if !isPremiumizeReady(existing.Status) {
		var prog float64
		if existing.Progress != nil {
			prog = normalizeProgress(*existing.Progress)
		}
		return ResolveResult{
			Ready:    false,
			Progress: prog,
			State:    strings.TrimSpace(existing.Status),
		}, nil
	}

	if existing.FileID != "" {
		var details pmItemDetailsResponse
		if err := c.doGet(ctx, "/api/item/details?id="+url.QueryEscape(existing.FileID), &details); err != nil {
			return ResolveResult{}, err
		}
		if !strings.EqualFold(details.Status, "success") || details.Link == "" {
			return ResolveResult{}, fmt.Errorf("premiumize item details failed: %s", details.Message)
		}
		return ResolveResult{
			Ready:    true,
			URL:      details.Link,
			Progress: 1,
			State:    strings.TrimSpace(existing.Status),
		}, nil
	}

	if existing.FolderID != "" {
		files, err := c.collectFolderFiles(ctx, existing.FolderID, "", 0)
		if err != nil {
			return ResolveResult{}, err
		}
		if len(files) == 0 {
			return ResolveResult{}, errors.New("premiumize transfer folder contains no downloadable files")
		}
		chosen, err := selectArchiveFile(files, filePath)
		if err != nil {
			return ResolveResult{}, err
		}
		return ResolveResult{
			Ready:    true,
			URL:      chosen.ID,
			Progress: 1,
			State:    strings.TrimSpace(existing.Status),
		}, nil
	}

	return ResolveResult{}, errors.New("premiumize transfer ready but has no file or folder id")
}

func (c *PremiumizeClient) tryDirectDL(ctx context.Context, magnet, filePath string) (string, bool, error) {
	form := url.Values{}
	form.Set("src", magnet)

	var resp pmDirectDLResponse
	if err := c.doForm(ctx, http.MethodPost, "/api/transfer/directdl", form, &resp); err != nil {
		return "", false, err
	}
	if !strings.EqualFold(resp.Status, "success") {
		return "", false, fmt.Errorf("premiumize directdl error: %s", resp.Message)
	}
	if len(resp.Content) > 0 {
		candidates := make([]archiveFileCandidate, 0, len(resp.Content))
		for i, item := range resp.Content {
			if strings.TrimSpace(item.Link) == "" {
				continue
			}
			candidates = append(candidates, archiveFileCandidate{
				ID:    item.Link,
				Path:  item.Path,
				Size:  int64(item.Size),
				Index: i,
			})
		}
		if len(candidates) > 0 {
			chosen, err := selectArchiveFile(candidates, filePath)
			if err == nil && chosen.ID != "" {
				return chosen.ID, true, nil
			}
		}
	}
	if strings.TrimSpace(resp.Location) != "" {
		return strings.TrimSpace(resp.Location), true, nil
	}
	return "", false, nil
}

func (c *PremiumizeClient) fetchTransfers(ctx context.Context) ([]pmTransfer, error) {
	var resp pmTransferListResponse
	if err := c.doGet(ctx, "/api/transfer/list", &resp); err != nil {
		return nil, err
	}
	if !strings.EqualFold(resp.Status, "success") {
		return nil, fmt.Errorf("premiumize transfer list error: %s", resp.Message)
	}
	return resp.Transfers, nil
}

// DeleteTorrent removes a transfer from the user's Premiumize account.
func (c *PremiumizeClient) DeleteTorrent(ctx context.Context, torrentID string) error {
	if !c.Enabled() {
		return errors.New("premiumize api key not configured")
	}
	id := strings.TrimSpace(torrentID)
	if id == "" {
		return errors.New("premiumize transfer id is required")
	}
	form := url.Values{}
	form.Set("id", id)
	var resp pmStatusResponse
	if err := c.doForm(ctx, http.MethodPost, "/api/transfer/delete", form, &resp); err != nil {
		return err
	}
	if !strings.EqualFold(resp.Status, "success") {
		return fmt.Errorf("premiumize transfer delete error: %s", resp.Message)
	}
	return nil
}

func (c *PremiumizeClient) collectFolderFiles(ctx context.Context, folderID, prefix string, depth int) ([]archiveFileCandidate, error) {
	if depth >= 4 {
		return nil, nil
	}
	var resp pmFolderListResponse
	if err := c.doGet(ctx, "/api/folder/list?id="+url.QueryEscape(folderID), &resp); err != nil {
		return nil, err
	}
	if !strings.EqualFold(resp.Status, "success") {
		return nil, fmt.Errorf("premiumize folder list error: %s", resp.Message)
	}
	var out []archiveFileCandidate
	for _, item := range resp.Content {
		relPath := item.Name
		if prefix != "" {
			relPath = path.Join(prefix, item.Name)
		}
		if strings.EqualFold(item.Type, "folder") {
			nested, err := c.collectFolderFiles(ctx, item.ID, relPath, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, nested...)
			continue
		}
		if strings.TrimSpace(item.Link) == "" {
			continue
		}
		out = append(out, archiveFileCandidate{
			ID:        item.Link,
			Path:      relPath,
			ShortName: item.Name,
			Size:      int64(item.Size),
			Index:     len(out),
		})
	}
	return out, nil
}

func (c *PremiumizeClient) doGet(ctx context.Context, pathAndQuery string, dst any) error {
	return c.doJSON(ctx, http.MethodGet, pathAndQuery, nil, "", dst)
}

func (c *PremiumizeClient) doForm(ctx context.Context, method, pathAndQuery string, form url.Values, dst any) error {
	return c.doJSON(ctx, method, pathAndQuery, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", dst)
}

func (c *PremiumizeClient) doJSON(ctx context.Context, method, pathAndQuery string, body *strings.Reader, contentType string, dst any) error {
	var req *http.Request
	var err error
	if body != nil {
		req, err = http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, body)
	} else {
		req, err = http.NewRequestWithContext(ctx, method, c.baseURL+pathAndQuery, nil)
	}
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
		logger.WarnContext(ctx, "premiumize request failed", "provider", "premiumize", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("premiumize request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var statusResp pmStatusResponse
		_ = json.NewDecoder(resp.Body).Decode(&statusResp)
		logger.WarnContext(ctx, "premiumize api error", "provider", "premiumize", "method", method, "path", endpointPath, "status", resp.StatusCode, "message", statusResp.Message)
		if statusResp.Message != "" {
			return fmt.Errorf("premiumize error (status %d): %s", resp.StatusCode, statusResp.Message)
		}
		return fmt.Errorf("premiumize status %d", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		logger.WarnContext(ctx, "premiumize response decode failed", "provider", "premiumize", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("decode premiumize response: %w", err)
	}
	return nil
}

func findPremiumizeTransfer(transfers []pmTransfer, targetHash string) (pmTransfer, bool) {
	var fallback pmTransfer
	var hasFallback bool
	for _, t := range transfers {
		if extractInfoHashFromMagnet(t.Src) != targetHash {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(t.Status))
		if st == "error" || st == "deleted" {
			continue
		}
		if isPremiumizeReady(st) {
			return t, true
		}
		if !hasFallback {
			fallback = t
			hasFallback = true
		}
	}
	return fallback, hasFallback
}

func isPremiumizeReady(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "finished", "seeding":
		return true
	default:
		return false
	}
}

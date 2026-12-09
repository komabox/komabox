// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RealDebridClient implements DebridClient against the Real-Debrid REST v1.0 API.
type RealDebridClient struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
	queueMu   sync.Mutex
}

// NewRealDebridClient creates a Real-Debrid REST v1.0 client.
func NewRealDebridClient(baseURL, apiKey, userAgent string, httpClient *http.Client) *RealDebridClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.real-debrid.com/rest/1.0"
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &RealDebridClient{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:    strings.TrimSpace(apiKey),
		userAgent: userAgent,
		http:      httpClient,
	}
}

// Name returns the Debrid provider identifier ("realdebrid").
func (c *RealDebridClient) Name() string {
	return "realdebrid"
}

// Enabled reports whether a Real-Debrid API token is configured.
func (c *RealDebridClient) Enabled() bool {
	return c != nil && c.apiKey != ""
}

// SupportsCacheCheck reports false because Real-Debrid deprecated /torrents/instantAvailability.
func (c *RealDebridClient) SupportsCacheCheck() bool {
	return false
}

type rdErrorResponse struct {
	Error     string `json:"error"`
	ErrorCode int    `json:"error_code"`
}

type rdFile struct {
	ID       int    `json:"id"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
	Selected int    `json:"selected"`
}

type rdTorrent struct {
	ID       string   `json:"id"`
	Filename string   `json:"filename"`
	Hash     string   `json:"hash"`
	Bytes    int64    `json:"bytes"`
	Progress float64  `json:"progress"`
	Status   string   `json:"status"`
	Files    []rdFile `json:"files"`
	Links    []string `json:"links"`
}

type rdAddMagnetResponse struct {
	ID  string `json:"id"`
	URI string `json:"uri"`
}

type rdUnrestrictResponse struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Download string `json:"download"`
}

// CheckCached returns an empty map because Real-Debrid does not provide a bulk instant-availability endpoint.
func (c *RealDebridClient) CheckCached(_ context.Context, _ []string) (map[string]CachedTorrent, error) {
	return map[string]CachedTorrent{}, nil
}

// ListUserTorrents returns torrents currently in the user's Real-Debrid account.
func (c *RealDebridClient) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("real-debrid api token not configured")
	}
	items, err := c.fetchTorrents(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserTorrent, 0, len(items))
	for _, item := range items {
		files := make([]CachedFile, 0, len(item.Files))
		for _, f := range item.Files {
			files = append(files, CachedFile{
				ID:   strconv.Itoa(f.ID),
				Name: normalizeArchivePath(f.Path),
				Size: f.Bytes,
			})
		}
		out = append(out, UserTorrent{
			ID:       item.ID,
			Hash:     strings.ToLower(strings.TrimSpace(item.Hash)),
			Name:     item.Filename,
			Size:     item.Bytes,
			Progress: normalizeProgress(item.Progress),
			State:    strings.TrimSpace(item.Status),
			Ready:    strings.EqualFold(strings.TrimSpace(item.Status), "downloaded"),
			Files:    files,
		})
	}
	return out, nil
}

// ResolveOrQueueFile probes or resolves a torrent on Real-Debrid and unrestricts the target archive link.
func (c *RealDebridClient) ResolveOrQueueFile(
	ctx context.Context,
	magnet, infoHash, filePath string,
	allowUncached bool,
) (ResolveResult, error) {
	if !c.Enabled() {
		return ResolveResult{}, errors.New("real-debrid api token not configured")
	}
	targetHash := strings.ToLower(strings.TrimSpace(infoHash))

	c.queueMu.Lock()
	torrents, err := c.fetchTorrents(ctx)
	if err != nil {
		c.queueMu.Unlock()
		return ResolveResult{}, err
	}

	existing, found := findRDTorrentByHash(torrents, targetHash)
	var torrentID string
	createdNew := false
	if found {
		torrentID = existing.ID
	} else {
		added, addErr := c.addMagnet(ctx, magnet)
		if addErr != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, addErr
		}
		torrentID = added.ID
		createdNew = true
	}

	info, err := c.getTorrentInfo(ctx, torrentID)
	if err != nil {
		c.queueMu.Unlock()
		return ResolveResult{}, err
	}

	for polls := 0; polls < 2 && strings.EqualFold(strings.TrimSpace(info.Status), "magnet_conversion"); polls++ {
		timer := time.NewTimer(300 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			c.queueMu.Unlock()
			return ResolveResult{}, ctx.Err()
		case <-timer.C:
		}
		info, err = c.getTorrentInfo(ctx, torrentID)
		if err != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, err
		}
	}

	if strings.EqualFold(strings.TrimSpace(info.Status), "waiting_files_selection") {
		selection := buildRDFileSelection(info.Files)
		if selErr := c.selectFiles(ctx, torrentID, selection); selErr != nil {
			if createdNew {
				delCtx, cancel := cleanupContext(ctx)
				_ = c.deleteTorrent(delCtx, torrentID)
				cancel()
			}
			c.queueMu.Unlock()
			return ResolveResult{}, selErr
		}
		info, err = c.getTorrentInfo(ctx, torrentID)
		if err != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, err
		}
	}

	status := strings.ToLower(strings.TrimSpace(info.Status))
	if status != "downloaded" {
		if createdNew && !allowUncached {
			delCtx, cancel := cleanupContext(ctx)
			_ = c.deleteTorrent(delCtx, torrentID)
			cancel()
			c.queueMu.Unlock()
			return ResolveResult{}, ErrNotCached
		}
		c.queueMu.Unlock()
		if isRDErrorState(status) {
			return ResolveResult{}, fmt.Errorf("real-debrid torrent failed with status %q", info.Status)
		}
		return ResolveResult{
			Ready:    false,
			Progress: normalizeProgress(info.Progress),
			State:    strings.TrimSpace(info.Status),
		}, nil
	}
	c.queueMu.Unlock()

	restrictedURL, err := selectRDLink(info, filePath)
	if err != nil {
		return ResolveResult{}, err
	}

	unres, err := c.unrestrictLink(ctx, restrictedURL)
	if err != nil {
		return ResolveResult{}, err
	}
	if strings.TrimSpace(unres.Download) == "" {
		return ResolveResult{}, errors.New("real-debrid unrestrict returned empty download url")
	}

	return ResolveResult{
		Ready:    true,
		URL:      unres.Download,
		Progress: 1,
		State:    strings.TrimSpace(info.Status),
	}, nil
}

func (c *RealDebridClient) fetchTorrents(ctx context.Context) ([]rdTorrent, error) {
	var items []rdTorrent
	if err := c.doJSON(ctx, http.MethodGet, "/torrents?limit=100", nil, "", &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *RealDebridClient) addMagnet(ctx context.Context, magnet string) (rdAddMagnetResponse, error) {
	form := url.Values{}
	form.Set("magnet", magnet)
	var resp rdAddMagnetResponse
	if err := c.doForm(ctx, http.MethodPost, "/torrents/addMagnet", form, &resp); err != nil {
		return rdAddMagnetResponse{}, err
	}
	if strings.TrimSpace(resp.ID) == "" {
		return rdAddMagnetResponse{}, errors.New("real-debrid addMagnet returned empty id")
	}
	return resp, nil
}

func (c *RealDebridClient) getTorrentInfo(ctx context.Context, torrentID string) (rdTorrent, error) {
	var info rdTorrent
	if err := c.doJSON(ctx, http.MethodGet, "/torrents/info/"+url.PathEscape(torrentID), nil, "", &info); err != nil {
		return rdTorrent{}, err
	}
	return info, nil
}

func (c *RealDebridClient) selectFiles(ctx context.Context, torrentID, files string) error {
	form := url.Values{}
	form.Set("files", files)
	return c.doForm(ctx, http.MethodPost, "/torrents/selectFiles/"+url.PathEscape(torrentID), form, nil)
}

func (c *RealDebridClient) deleteTorrent(ctx context.Context, torrentID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/torrents/delete/"+url.PathEscape(torrentID), nil, "", nil)
}

// DeleteTorrent removes a torrent from the user's Real-Debrid account.
func (c *RealDebridClient) DeleteTorrent(ctx context.Context, torrentID string) error {
	if !c.Enabled() {
		return errors.New("realdebrid api key not configured")
	}
	id := strings.TrimSpace(torrentID)
	if id == "" {
		return errors.New("realdebrid torrent id is required")
	}
	return c.deleteTorrent(ctx, id)
}

func (c *RealDebridClient) unrestrictLink(ctx context.Context, link string) (rdUnrestrictResponse, error) {
	form := url.Values{}
	form.Set("link", link)
	var resp rdUnrestrictResponse
	if err := c.doForm(ctx, http.MethodPost, "/unrestrict/link", form, &resp); err != nil {
		return rdUnrestrictResponse{}, err
	}
	return resp, nil
}

func (c *RealDebridClient) doForm(ctx context.Context, method, pathAndQuery string, form url.Values, dst any) error {
	return c.doJSON(ctx, method, pathAndQuery, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", dst)
}

func (c *RealDebridClient) doJSON(ctx context.Context, method, pathAndQuery string, body *strings.Reader, contentType string, dst any) error {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = body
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
		logger.WarnContext(ctx, "real-debrid request failed", "provider", "realdebrid", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("real-debrid request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var rdErr rdErrorResponse
		_ = json.NewDecoder(resp.Body).Decode(&rdErr)
		logger.WarnContext(ctx, "real-debrid api error", "provider", "realdebrid", "method", method, "path", endpointPath, "status", resp.StatusCode, "errorCode", rdErr.ErrorCode, "error", rdErr.Error)
		if rdErr.Error != "" {
			return fmt.Errorf("real-debrid error (status %d, code %d): %s", resp.StatusCode, rdErr.ErrorCode, rdErr.Error)
		}
		return fmt.Errorf("real-debrid status %d", resp.StatusCode)
	}

	if dst == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		logger.WarnContext(ctx, "real-debrid response decode failed", "provider", "realdebrid", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("decode real-debrid response: %w", err)
	}
	return nil
}

func findRDTorrentByHash(torrents []rdTorrent, targetHash string) (rdTorrent, bool) {
	var fallback rdTorrent
	var hasFallback bool
	for _, t := range torrents {
		if !strings.EqualFold(strings.TrimSpace(t.Hash), targetHash) {
			continue
		}
		st := strings.ToLower(strings.TrimSpace(t.Status))
		if isRDErrorState(st) {
			continue
		}
		if st == "downloaded" {
			return t, true
		}
		if !hasFallback {
			fallback = t
			hasFallback = true
		}
	}
	return fallback, hasFallback
}

func isRDErrorState(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "magnet_error", "error", "virus", "dead":
		return true
	default:
		return false
	}
}

func buildRDFileSelection(files []rdFile) string {
	var archiveIDs []string
	for _, f := range files {
		if isArchiveExt(f.Path) {
			archiveIDs = append(archiveIDs, strconv.Itoa(f.ID))
		}
	}
	if len(archiveIDs) == 0 {
		return "all"
	}
	return strings.Join(archiveIDs, ",")
}

func selectRDLink(info rdTorrent, filePath string) (string, error) {
	if len(info.Links) == 0 {
		return "", errors.New("real-debrid torrent has no download links")
	}
	if len(info.Links) == 1 {
		return info.Links[0], nil
	}
	var selectedFiles []rdFile
	for _, f := range info.Files {
		if f.Selected == 1 {
			selectedFiles = append(selectedFiles, f)
		}
	}
	if len(selectedFiles) == 0 {
		return info.Links[0], nil
	}
	candidates := make([]archiveFileCandidate, 0, len(selectedFiles))
	for i, f := range selectedFiles {
		candidates = append(candidates, archiveFileCandidate{
			ID:    strconv.Itoa(f.ID),
			Path:  normalizeArchivePath(f.Path),
			Size:  f.Bytes,
			Index: i,
		})
	}
	chosen, err := selectArchiveFile(candidates, filePath)
	if err != nil {
		return info.Links[0], nil
	}
	if chosen.Index >= 0 && chosen.Index < len(info.Links) {
		return info.Links[chosen.Index], nil
	}
	return info.Links[0], nil
}

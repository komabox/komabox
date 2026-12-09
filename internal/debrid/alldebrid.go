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
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AllDebridClient implements DebridClient against the AllDebrid v4 / v4.1 API.
type AllDebridClient struct {
	baseURL   string
	apiKey    string
	userAgent string
	http      *http.Client
	queueMu   sync.Mutex
}

// NewAllDebridClient creates an AllDebrid API client.
func NewAllDebridClient(baseURL, apiKey, userAgent string, httpClient *http.Client) *AllDebridClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.alldebrid.com"
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &AllDebridClient{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:    strings.TrimSpace(apiKey),
		userAgent: userAgent,
		http:      httpClient,
	}
}

// Name returns the Debrid provider identifier ("alldebrid").
func (c *AllDebridClient) Name() string {
	return "alldebrid"
}

// Enabled reports whether an AllDebrid API key is configured.
func (c *AllDebridClient) Enabled() bool {
	return c != nil && c.apiKey != ""
}

// SupportsCacheCheck reports false because AllDebrid restricts instant-availability checks.
func (c *AllDebridClient) SupportsCacheCheck() bool {
	return false
}

type adAPIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type adEnvelope struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  *adAPIError     `json:"error"`
}

type adMagnetStatus struct {
	ID         int    `json:"id"`
	Filename   string `json:"filename"`
	Hash       string `json:"hash"`
	Size       int64  `json:"size"`
	Status     string `json:"status"`
	StatusCode int    `json:"statusCode"`
	Downloaded int64  `json:"downloaded"`
}

type adUploadMagnet struct {
	ID    int         `json:"id"`
	Hash  string      `json:"hash"`
	Name  string      `json:"name"`
	Size  int64       `json:"size"`
	Ready bool        `json:"ready"`
	Error *adAPIError `json:"error"`
}

type adFileNode struct {
	Name    string       `json:"n"`
	Size    int64        `json:"s"`
	Link    string       `json:"l"`
	Entries []adFileNode `json:"e"`
}

type adMagnetFiles struct {
	ID    int          `json:"id"`
	Files []adFileNode `json:"files"`
}

type adUnlockData struct {
	Link    string `json:"link"`
	Delayed int    `json:"delayed"`
}

// CheckCached returns an empty map because AllDebrid uses on-demand probe-on-play.
func (c *AllDebridClient) CheckCached(_ context.Context, _ []string) (map[string]CachedTorrent, error) {
	return map[string]CachedTorrent{}, nil
}

// ListUserTorrents returns magnets currently in the user's AllDebrid account.
func (c *AllDebridClient) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	if !c.Enabled() {
		return nil, errors.New("alldebrid api key not configured")
	}
	magnets, err := c.fetchMagnetStatuses(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserTorrent, 0, len(magnets))
	for _, m := range magnets {
		out = append(out, UserTorrent{
			ID:       strconv.Itoa(m.ID),
			Hash:     strings.ToLower(strings.TrimSpace(m.Hash)),
			Name:     m.Filename,
			Size:     m.Size,
			Progress: adProgress(m),
			State:    strings.TrimSpace(m.Status),
			Ready:    m.StatusCode == 4,
		})
	}
	return out, nil
}

// ResolveOrQueueFile probes or resolves a magnet on AllDebrid and unlocks the target file link.
func (c *AllDebridClient) ResolveOrQueueFile(
	ctx context.Context,
	magnet, infoHash, filePath string,
	allowUncached bool,
) (ResolveResult, error) {
	if !c.Enabled() {
		return ResolveResult{}, errors.New("alldebrid api key not configured")
	}
	targetHash := strings.ToLower(strings.TrimSpace(infoHash))

	c.queueMu.Lock()
	magnets, err := c.fetchMagnetStatuses(ctx)
	if err != nil {
		c.queueMu.Unlock()
		return ResolveResult{}, err
	}

	var magnetID int
	var state string
	existing, found := findAllDebridMagnet(magnets, targetHash)
	if found {
		if existing.StatusCode > 4 {
			c.queueMu.Unlock()
			return ResolveResult{}, fmt.Errorf("alldebrid magnet failed (%s)", existing.Status)
		}
		if existing.StatusCode != 4 {
			c.queueMu.Unlock()
			return ResolveResult{
				Ready:    false,
				Progress: adProgress(existing),
				State:    strings.TrimSpace(existing.Status),
			}, nil
		}
		magnetID = existing.ID
		state = strings.TrimSpace(existing.Status)
	} else {
		uploaded, upErr := c.uploadMagnet(ctx, magnet)
		if upErr != nil {
			c.queueMu.Unlock()
			return ResolveResult{}, upErr
		}
		if !uploaded.Ready {
			if !allowUncached {
				delCtx, cancel := cleanupContext(ctx)
				_ = c.deleteMagnet(delCtx, uploaded.ID)
				cancel()
				c.queueMu.Unlock()
				return ResolveResult{}, ErrNotCached
			}
			c.queueMu.Unlock()
			return ResolveResult{
				Ready:    false,
				Progress: 0,
				State:    "downloading",
			}, nil
		}
		magnetID = uploaded.ID
		state = "Ready"
	}
	c.queueMu.Unlock()

	files, err := c.fetchMagnetFiles(ctx, magnetID)
	if err != nil {
		return ResolveResult{}, err
	}
	if len(files) == 0 {
		return ResolveResult{}, errors.New("alldebrid magnet contains no downloadable files")
	}

	chosen, err := selectArchiveFile(files, filePath)
	if err != nil {
		return ResolveResult{}, err
	}

	unlocked, err := c.unlockLink(ctx, chosen.ID)
	if err != nil {
		return ResolveResult{}, err
	}
	if unlocked.Delayed > 0 {
		return ResolveResult{}, fmt.Errorf("alldebrid link unlock delayed (%d)", unlocked.Delayed)
	}
	if strings.TrimSpace(unlocked.Link) == "" {
		return ResolveResult{}, errors.New("alldebrid link unlock returned empty link")
	}

	return ResolveResult{
		Ready:    true,
		URL:      unlocked.Link,
		Progress: 1,
		State:    state,
	}, nil
}

func (c *AllDebridClient) fetchMagnetStatuses(ctx context.Context) ([]adMagnetStatus, error) {
	var env adEnvelope
	if err := c.doJSON(ctx, http.MethodGet, "/v4.1/magnet/status?agent=komabox", nil, "", &env); err != nil {
		return nil, err
	}
	var wrapper struct {
		Magnets json.RawMessage `json:"magnets"`
	}
	if err := json.Unmarshal(env.Data, &wrapper); err != nil {
		return nil, fmt.Errorf("decode alldebrid status wrapper: %w", err)
	}
	return decodeADMagnetsField(wrapper.Magnets)
}

func decodeADMagnetsField(raw json.RawMessage) ([]adMagnetStatus, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	switch trimmed[0] {
	case '[':
		var list []adMagnetStatus
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("decode alldebrid magnets array: %w", err)
		}
		return list, nil
	case '{':
		var single adMagnetStatus
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, fmt.Errorf("decode alldebrid magnet object: %w", err)
		}
		if single.ID == 0 && single.Hash == "" && single.Filename == "" {
			return nil, nil
		}
		return []adMagnetStatus{single}, nil
	default:
		return nil, nil
	}
}

func (c *AllDebridClient) uploadMagnet(ctx context.Context, magnet string) (adUploadMagnet, error) {
	form := url.Values{}
	form.Add("magnets[]", magnet)
	var env adEnvelope
	if err := c.doForm(ctx, http.MethodPost, "/v4/magnet/upload?agent=komabox", form, &env); err != nil {
		return adUploadMagnet{}, err
	}
	var data struct {
		Magnets []adUploadMagnet `json:"magnets"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return adUploadMagnet{}, fmt.Errorf("decode alldebrid upload response: %w", err)
	}
	if len(data.Magnets) == 0 {
		return adUploadMagnet{}, errors.New("alldebrid upload returned no magnets")
	}
	m := data.Magnets[0]
	if m.Error != nil {
		return adUploadMagnet{}, fmt.Errorf("alldebrid upload error (%s): %s", m.Error.Code, m.Error.Message)
	}
	if m.ID == 0 {
		return adUploadMagnet{}, errors.New("alldebrid upload returned magnet id 0")
	}
	return m, nil
}

func (c *AllDebridClient) fetchMagnetFiles(ctx context.Context, magnetID int) ([]archiveFileCandidate, error) {
	form := url.Values{}
	form.Add("id[]", strconv.Itoa(magnetID))
	var env adEnvelope
	if err := c.doForm(ctx, http.MethodPost, "/v4/magnet/files?agent=komabox", form, &env); err != nil {
		return nil, err
	}
	var data struct {
		Magnets []adMagnetFiles `json:"magnets"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, fmt.Errorf("decode alldebrid magnet files: %w", err)
	}
	if len(data.Magnets) == 0 {
		return nil, nil
	}
	var out []archiveFileCandidate
	flattenADFileNodes(data.Magnets[0].Files, "", &out)
	return out, nil
}

func flattenADFileNodes(nodes []adFileNode, prefix string, out *[]archiveFileCandidate) {
	for _, node := range nodes {
		relPath := node.Name
		if prefix != "" {
			relPath = path.Join(prefix, node.Name)
		}
		if len(node.Entries) > 0 {
			flattenADFileNodes(node.Entries, relPath, out)
			continue
		}
		if strings.TrimSpace(node.Link) == "" {
			continue
		}
		*out = append(*out, archiveFileCandidate{
			ID:        node.Link,
			Path:      relPath,
			ShortName: node.Name,
			Size:      node.Size,
			Index:     len(*out),
		})
	}
}

func (c *AllDebridClient) deleteMagnet(ctx context.Context, magnetID int) error {
	form := url.Values{}
	form.Set("id", strconv.Itoa(magnetID))
	var env adEnvelope
	return c.doForm(ctx, http.MethodPost, "/v4/magnet/delete?agent=komabox", form, &env)
}

// DeleteTorrent removes a magnet from the user's AllDebrid account.
func (c *AllDebridClient) DeleteTorrent(ctx context.Context, torrentID string) error {
	if !c.Enabled() {
		return errors.New("alldebrid api key not configured")
	}
	id, err := strconv.Atoi(strings.TrimSpace(torrentID))
	if err != nil || id <= 0 {
		return fmt.Errorf("invalid alldebrid magnet id %q", torrentID)
	}
	return c.deleteMagnet(ctx, id)
}

func (c *AllDebridClient) unlockLink(ctx context.Context, link string) (adUnlockData, error) {
	form := url.Values{}
	form.Set("link", link)
	var env adEnvelope
	if err := c.doForm(ctx, http.MethodPost, "/v4/link/unlock?agent=komabox", form, &env); err != nil {
		return adUnlockData{}, err
	}
	var data adUnlockData
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return adUnlockData{}, fmt.Errorf("decode alldebrid unlock response: %w", err)
	}
	return data, nil
}

func (c *AllDebridClient) doForm(ctx context.Context, method, pathAndQuery string, form url.Values, dst *adEnvelope) error {
	return c.doJSON(ctx, method, pathAndQuery, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", dst)
}

func (c *AllDebridClient) doJSON(ctx context.Context, method, pathAndQuery string, body *strings.Reader, contentType string, dst *adEnvelope) error {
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
		logger.WarnContext(ctx, "alldebrid request failed", "provider", "alldebrid", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("alldebrid request failed: %w", err)
	}
	defer resp.Body.Close()

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			logger.WarnContext(ctx, "alldebrid error response", "provider", "alldebrid", "method", method, "path", endpointPath, "status", resp.StatusCode)
			return fmt.Errorf("alldebrid status %d", resp.StatusCode)
		}
		logger.WarnContext(ctx, "alldebrid response decode failed", "provider", "alldebrid", "method", method, "path", endpointPath, "err", err)
		return fmt.Errorf("decode alldebrid response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !strings.EqualFold(dst.Status, "success") {
		var code, msg string
		if dst.Error != nil {
			code = dst.Error.Code
			msg = dst.Error.Message
		}
		logger.WarnContext(ctx, "alldebrid api error", "provider", "alldebrid", "method", method, "path", endpointPath, "status", resp.StatusCode, "code", code, "message", msg)
		return fmt.Errorf("alldebrid error (status %d, %s): %s", resp.StatusCode, code, msg)
	}
	return nil
}

func findAllDebridMagnet(magnets []adMagnetStatus, targetHash string) (adMagnetStatus, bool) {
	var fallback adMagnetStatus
	var hasFallback bool
	for _, m := range magnets {
		if !strings.EqualFold(strings.TrimSpace(m.Hash), targetHash) {
			continue
		}
		if m.StatusCode > 4 {
			continue
		}
		if m.StatusCode == 4 {
			return m, true
		}
		if !hasFallback {
			fallback = m
			hasFallback = true
		}
	}
	return fallback, hasFallback
}

func adProgress(m adMagnetStatus) float64 {
	if m.StatusCode == 4 {
		return 1
	}
	if m.StatusCode > 4 || m.Size <= 0 {
		return 0
	}
	return normalizeProgress(float64(m.Downloaded) / float64(m.Size))
}

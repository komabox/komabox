// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/version"
)

const (
	latestReleaseURL      = "https://api.github.com/repos/komabox/komabox/releases/latest"
	updateCheckTimeout    = 5 * time.Second
	updateCheckSuccessTTL = 6 * time.Hour
	updateCheckFailureTTL = 5 * time.Minute
)

type updateCheckResult struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl,omitempty"`
}

type updateCacheEntry struct {
	result    updateCheckResult
	expiresAt time.Time
}

func (s *Server) handleAdminUpdateCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.checkForUpdate(r.Context()))
}

func (s *Server) checkForUpdate(ctx context.Context) updateCheckResult {
	current := strings.TrimSpace(version.Version)
	if _, _, ok := parseSemver(current); !ok {
		return updateCheckResult{CurrentVersion: current}
	}

	s.updateMu.Lock()
	defer s.updateMu.Unlock()

	now := time.Now()
	if s.updateCache != nil && now.Before(s.updateCache.expiresAt) {
		return s.updateCache.result
	}

	result, ok := s.fetchLatestRelease(ctx, current)
	ttl := updateCheckSuccessTTL
	if !ok {
		ttl = updateCheckFailureTTL
	}
	s.updateCache = &updateCacheEntry{result: result, expiresAt: now.Add(ttl)}
	return result
}

func (s *Server) fetchLatestRelease(ctx context.Context, current string) (updateCheckResult, bool) {
	client := s.http
	if client == nil {
		client = http.DefaultClient
	}

	reqCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return updateCheckResult{CurrentVersion: current}, false
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "komabox/"+current)

	resp, err := client.Do(req)
	if err != nil {
		return updateCheckResult{CurrentVersion: current}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return updateCheckResult{CurrentVersion: current}, false
	}

	var payload struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return updateCheckResult{CurrentVersion: current}, false
	}
	tag := strings.TrimSpace(payload.TagName)
	latest := normalizeVersion(tag)
	if latest == "" {
		return updateCheckResult{CurrentVersion: current}, false
	}
	releaseURL := strings.TrimSpace(payload.HTMLURL)
	if releaseURL == "" {
		releaseURL = "https://github.com/komabox/komabox/releases/tag/" + url.PathEscape(tag)
	}

	return updateCheckResult{
		CurrentVersion:  current,
		LatestVersion:   latest,
		UpdateAvailable: compareSemver(latest, current) > 0,
		ReleaseURL:      releaseURL,
	}, true
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') {
		v = v[1:]
	}
	return v
}

func compareSemver(a, b string) int {
	aCore, aPre, aOK := parseSemver(a)
	bCore, bPre, bOK := parseSemver(b)
	if !aOK || !bOK {
		return 0
	}
	for i := 0; i < 3; i++ {
		if aCore[i] != bCore[i] {
			if aCore[i] > bCore[i] {
				return 1
			}
			return -1
		}
	}
	if len(aPre) == 0 && len(bPre) == 0 {
		return 0
	}
	if len(aPre) == 0 {
		return 1
	}
	if len(bPre) == 0 {
		return -1
	}
	for i := 0; i < len(aPre) && i < len(bPre); i++ {
		if aPre[i] == bPre[i] {
			continue
		}
		aNum, aIsNum := parseSemverNumber(aPre[i])
		bNum, bIsNum := parseSemverNumber(bPre[i])
		switch {
		case aIsNum && bIsNum:
			if aNum > bNum {
				return 1
			}
			return -1
		case aIsNum:
			return -1
		case bIsNum:
			return 1
		case aPre[i] > bPre[i]:
			return 1
		default:
			return -1
		}
	}
	if len(aPre) > len(bPre) {
		return 1
	}
	if len(aPre) < len(bPre) {
		return -1
	}
	return 0
}

func parseSemver(v string) ([3]int, []string, bool) {
	var core [3]int
	v = normalizeVersion(v)
	if v == "" {
		return core, nil, false
	}
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	var pre string
	if i := strings.IndexByte(v, '-'); i >= 0 {
		pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return core, nil, false
	}
	for i, part := range parts {
		n, ok := parseSemverNumber(part)
		if !ok {
			return core, nil, false
		}
		core[i] = n
	}
	var identifiers []string
	if pre != "" {
		identifiers = strings.Split(pre, ".")
		for _, id := range identifiers {
			if id == "" {
				return core, nil, false
			}
		}
	}
	return core, identifiers, true
}

func parseSemverNumber(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

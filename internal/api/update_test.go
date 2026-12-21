// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/version"
)

func withTestVersion(t *testing.T, v string) {
	t.Helper()
	prev := version.Version
	version.Version = v
	t.Cleanup(func() { version.Version = prev })
}

func newUpdateTestRouter(t *testing.T, client *http.Client) http.Handler {
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	return withTestAdmin(NewRouterWithDeps(Dependencies{Runtime: testRuntime(t, cfg), HTTPClient: client}))
}

func githubReleaseResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestAdminUpdateCheckReportsNewerRelease(t *testing.T) {
	withTestVersion(t, "1.2.3")

	var gotReq *http.Request
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotReq = r
		return githubReleaseResponse(http.StatusOK, `{"tag_name":"v1.3.0","html_url":"https://github.com/komabox/komabox/releases/tag/v1.3.0"}`), nil
	})}
	router := newUpdateTestRouter(t, client)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/update", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		CurrentVersion  string `json:"currentVersion"`
		LatestVersion   string `json:"latestVersion"`
		UpdateAvailable bool   `json:"updateAvailable"`
		ReleaseURL      string `json:"releaseUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.CurrentVersion != "1.2.3" || resp.LatestVersion != "1.3.0" || !resp.UpdateAvailable {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.ReleaseURL != "https://github.com/komabox/komabox/releases/tag/v1.3.0" {
		t.Fatalf("unexpected releaseUrl: %q", resp.ReleaseURL)
	}
	if gotReq == nil {
		t.Fatal("expected upstream request")
	}
	if gotReq.URL.Host != "api.github.com" || gotReq.URL.Path != "/repos/komabox/komabox/releases/latest" {
		t.Fatalf("unexpected upstream URL: %s", gotReq.URL.String())
	}
	if gotReq.Header.Get("User-Agent") == "" {
		t.Fatal("expected non-empty User-Agent header")
	}
}

func TestAdminUpdateCheckCachesUpstreamResponse(t *testing.T) {
	withTestVersion(t, "1.2.3")

	var calls atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return githubReleaseResponse(http.StatusOK, `{"tag_name":"v1.3.0","html_url":"https://github.com/komabox/komabox/releases/tag/v1.3.0"}`), nil
	})}
	router := newUpdateTestRouter(t, client)

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/update", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d body=%s", i, rec.Code, rec.Body.String())
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 upstream request, got %d", got)
	}
}

func TestAdminUpdateCheckVersionComparison(t *testing.T) {
	cases := []struct {
		name    string
		current string
		latest  string
		want    bool
	}{
		{name: "patch newer", current: "1.2.3", latest: "v1.2.4", want: true},
		{name: "minor newer numerically", current: "1.2.9", latest: "v1.10.0", want: true},
		{name: "major newer", current: "1.9.9", latest: "v2.0.0", want: true},
		{name: "same version", current: "1.2.3", latest: "v1.2.3", want: false},
		{name: "older release", current: "1.2.3", latest: "v1.2.2", want: false},
		{name: "current prerelease older than release", current: "1.2.3-rc.1", latest: "v1.2.3", want: true},
		{name: "latest prerelease older than release", current: "1.2.3", latest: "v1.2.3-rc.1", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestVersion(t, tc.current)
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return githubReleaseResponse(http.StatusOK, `{"tag_name":"`+tc.latest+`","html_url":"https://github.com/komabox/komabox/releases/tag/`+tc.latest+`"}`), nil
			})}
			router := newUpdateTestRouter(t, client)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/update", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			var resp struct {
				UpdateAvailable bool `json:"updateAvailable"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if resp.UpdateAvailable != tc.want {
				t.Fatalf("updateAvailable=%v, want %v", resp.UpdateAvailable, tc.want)
			}
		})
	}
}

func TestAdminUpdateCheckSkipsNonSemverBuilds(t *testing.T) {
	for _, v := range []string{"", "dev", "main"} {
		t.Run("version_"+v, func(t *testing.T) {
			withTestVersion(t, v)

			var calls atomic.Int32
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				return githubReleaseResponse(http.StatusOK, `{"tag_name":"v99.0.0","html_url":"https://github.com/komabox/komabox/releases/tag/v99.0.0"}`), nil
			})}
			router := newUpdateTestRouter(t, client)

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/update", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			if calls.Load() != 0 {
				t.Fatalf("expected no upstream request for version %q, got %d", v, calls.Load())
			}
			if strings.Contains(rec.Body.String(), `"updateAvailable":true`) {
				t.Fatalf("expected updateAvailable=false, got %s", rec.Body.String())
			}
		})
	}
}

func TestAdminUpdateCheckFailsSoftOnUpstreamErrors(t *testing.T) {
	cases := []struct {
		name   string
		client *http.Client
	}{
		{
			name: "non-200 status",
			client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return githubReleaseResponse(http.StatusInternalServerError, `{"message":"boom"}`), nil
			})},
		},
		{
			name: "transport error",
			client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return nil, io.ErrUnexpectedEOF
			})},
		},
		{
			name: "invalid json",
			client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return githubReleaseResponse(http.StatusOK, `not json`), nil
			})},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestVersion(t, "1.2.3")
			router := newUpdateTestRouter(t, tc.client)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/update", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), `"updateAvailable":true`) {
				t.Fatalf("expected updateAvailable=false, got %s", rec.Body.String())
			}
		})
	}
}

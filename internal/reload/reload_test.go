// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package reload

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSubscribeReloadsLogsNyaaAndDebrid(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "")
	t.Setenv("KOMABOX_PREMIUMIZE_API_KEY", "")
	t.Setenv("KOMABOX_ALLDEBRID_API_KEY", "")
	t.Setenv("KOMABOX_DEBRIDLINK_API_KEY", "")

	st, err := store.Open(filepath.Join(t.TempDir(), "reload.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rt, err := config.NewRuntime(context.Background(), config.Load(), st)
	if err != nil {
		t.Fatal(err)
	}

	logs, err := logging.NewManager(logging.Options{
		Writer:           io.Discard,
		LogsDir:          t.TempDir(),
		ViewerMaxMB:      0,
		BufferMaxEntries: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()

	var requestedURL string
	nyaaClient := nyaa.NewClient("", "test-agent", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requestedURL = r.URL.String()
			return nil, fmt.Errorf("stop request")
		}),
	})
	debMgr := debrid.NewManager(nil, st)

	Subscribe(rt, Targets{Logs: logs, Nyaa: nyaaClient, Debrid: debMgr})

	var patch map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{
		"logLevel": "debug",
		"logFormat": "json",
		"nyaaUrl": "https://mirror.example.test"
	}`), &patch); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Update(context.Background(), patch); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if logs.Level() != "debug" || logs.Format() != "json" {
		t.Fatalf("expected logs target reloaded, got level=%q format=%q", logs.Level(), logs.Format())
	}
	if _, _, err := nyaaClient.FetchMetainfo(context.Background(), "/download/1.torrent"); err == nil {
		t.Fatal("expected transport error")
	}
	if !strings.HasPrefix(requestedURL, "https://mirror.example.test/") {
		t.Fatalf("expected Nyaa base URL reloaded, requested %q", requestedURL)
	}

	if _, err := rt.UpdateDebridServices(context.Background(), []config.DebridServiceConfig{{
		ID:          "torbox",
		Enabled:     true,
		Credentials: map[string]string{"apiKey": "sample-key"},
	}}); err != nil {
		t.Fatalf("UpdateDebridServices: %v", err)
	}
	if got := debMgr.ProviderName(); got != "torbox" {
		t.Fatalf("expected debrid target reloaded with torbox, got %q", got)
	}
}

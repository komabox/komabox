// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

type gatedResolveClient struct {
	name               string
	supportsCacheCheck bool
	cached             map[string]CachedTorrent
	resolveFn          func(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (ResolveResult, error)
	checkCalls         atomic.Int32
	resolveCalls       atomic.Int32
}

func (c *gatedResolveClient) Name() string             { return c.name }
func (c *gatedResolveClient) Enabled() bool            { return true }
func (c *gatedResolveClient) SupportsCacheCheck() bool { return c.supportsCacheCheck }
func (c *gatedResolveClient) CheckCached(_ context.Context, hashes []string) (map[string]CachedTorrent, error) {
	c.checkCalls.Add(1)
	out := make(map[string]CachedTorrent)
	for _, h := range hashes {
		if item, ok := c.cached[h]; ok {
			out[h] = item
		}
	}
	return out, nil
}
func (c *gatedResolveClient) ListUserTorrents(_ context.Context) ([]UserTorrent, error) {
	return nil, nil
}
func (c *gatedResolveClient) ResolveOrQueueFile(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (ResolveResult, error) {
	c.resolveCalls.Add(1)
	return c.resolveFn(ctx, magnet, infoHash, filePath, allowUncached)
}

func TestManagerResolveCoalescesAndSurvivesLeaderCancel(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	hash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	client := &gatedResolveClient{
		name:               "stub",
		supportsCacheCheck: true,
		cached:             map[string]CachedTorrent{hash: {Hash: hash, Name: "Sample Series"}},
		resolveFn: func(ctx context.Context, _, _, _ string, _ bool) (ResolveResult, error) {
			close(started)
			select {
			case <-ctx.Done():
				return ResolveResult{}, ctx.Err()
			case <-release:
				return ResolveResult{
					Provider: "stub",
					Ready:    true,
					URL:      "https://cdn.example.test/shared.cbz",
					State:    "cached",
					Progress: 1,
				}, nil
			}
		},
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "debrid-resolve.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mgr := NewManager(client, st)
	req := ResolveRequest{
		InfoHash:    hash,
		FilePath:    "v01.cbz",
		Policy:      config.UncachedPolicyDebrid,
		CoalesceTTL: 5 * time.Second,
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()

	leaderCh := make(chan ResolveOutcome, 1)
	go func() {
		leaderCh <- mgr.Resolve(leaderCtx, req)
	}()
	<-started

	waiterCh := make(chan ResolveOutcome, 1)
	go func() {
		waiterCh <- mgr.Resolve(context.Background(), req)
	}()

	// Cancel the leader before releasing: leader must return context.Canceled immediately
	// without pinning the HTTP goroutine, while the waiter still receives the shared outcome.
	time.Sleep(15 * time.Millisecond)
	cancelLeader()
	select {
	case out := <-leaderCh:
		if !errors.Is(out.Err, context.Canceled) {
			t.Fatalf("expected canceled leader to return context.Canceled, got %+v", out)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for canceled leader to return")
	}

	close(release)
	select {
	case out := <-waiterCh:
		if out.Err != nil || !out.Attempted || !out.Result.Ready || out.Result.URL != "https://cdn.example.test/shared.cbz" {
			t.Fatalf("expected waiter to receive shared outcome, got %+v", out)
		}
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for waiter")
	}
	if got := client.resolveCalls.Load(); got != 1 {
		t.Fatalf("expected 1 underlying resolve call, got %d", got)
	}
	hashes, err := st.ListDebridDownloadHashes(context.Background())
	if err != nil {
		t.Fatalf("ListDebridDownloadHashes: %v", err)
	}
	if _, ok := hashes[hash]; !ok {
		t.Fatalf("expected Resolve to record %s in debrid_downloads", hash)
	}
}

func TestManagerResolveTTLCacheAndNegativeSkip(t *testing.T) {
	hash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	var nowMu sync.Mutex
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	var failFirst atomic.Bool
	failFirst.Store(true)

	client := &gatedResolveClient{
		name:               "stub",
		supportsCacheCheck: true,
		cached:             map[string]CachedTorrent{hash: {Hash: hash}},
		resolveFn: func(_ context.Context, _, _, _ string, _ bool) (ResolveResult, error) {
			if failFirst.Swap(false) {
				return ResolveResult{}, errors.New("temporary provider failure")
			}
			return ResolveResult{Provider: "stub", Ready: true, URL: "https://cdn.example.test/ok.cbz"}, nil
		},
	}

	mgr := NewManager(client, nil)
	mgr.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	req := ResolveRequest{
		InfoHash:    hash,
		FilePath:    "v01.cbz",
		Policy:      config.UncachedPolicyP2P,
		CoalesceTTL: 5 * time.Second,
	}

	// Errors are not cached.
	first := mgr.Resolve(context.Background(), req)
	if !first.Attempted || first.Err == nil {
		t.Fatalf("expected first call error, got %+v", first)
	}
	second := mgr.Resolve(context.Background(), req)
	if second.Err != nil || !second.Result.Ready || client.resolveCalls.Load() != 2 {
		t.Fatalf("expected immediate retry after error, got %+v calls=%d", second, client.resolveCalls.Load())
	}

	// Within TTL, cached outcome is reused.
	third := mgr.Resolve(context.Background(), req)
	if third.Err != nil || !third.Result.Ready || client.resolveCalls.Load() != 2 {
		t.Fatalf("expected cached reuse within TTL, got %+v calls=%d", third, client.resolveCalls.Load())
	}

	// Negative CoalesceTTL bypasses completed cache.
	bypass := req
	bypass.CoalesceTTL = -1
	fourth := mgr.Resolve(context.Background(), bypass)
	if fourth.Err != nil || !fourth.Result.Ready || client.resolveCalls.Load() != 3 {
		t.Fatalf("expected negative CoalesceTTL to bypass cache, got %+v calls=%d", fourth, client.resolveCalls.Load())
	}

	// Advancing fake clock past TTL triggers refresh without sleeping.
	nowMu.Lock()
	now = now.Add(6 * time.Second)
	nowMu.Unlock()
	fifth := mgr.Resolve(context.Background(), req)
	if fifth.Err != nil || !fifth.Result.Ready || client.resolveCalls.Load() != 4 {
		t.Fatalf("expected refresh after TTL expiry, got %+v calls=%d", fifth, client.resolveCalls.Load())
	}
}

func TestManagerResolveChecksCacheOncePerProvider(t *testing.T) {
	hash := "dddddddddddddddddddddddddddddddddddddddd"
	client := &gatedResolveClient{
		name:               "stub",
		supportsCacheCheck: true,
		cached:             map[string]CachedTorrent{hash: {Hash: hash, Name: "Sample Series"}},
		resolveFn: func(_ context.Context, _, _, _ string, _ bool) (ResolveResult, error) {
			return ResolveResult{Provider: "stub", Ready: true, URL: "https://cdn.example.test/v01.cbz", State: "cached", Progress: 1}, nil
		},
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "debrid-cache-count.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mgr := NewManager(client, st)
	out := mgr.Resolve(config.WithCacheBypass(context.Background()), ResolveRequest{
		InfoHash:    hash,
		FilePath:    "v01.cbz",
		Policy:      config.UncachedPolicyP2P,
		CoalesceTTL: -1,
	})
	if out.Err != nil || !out.Result.Ready {
		t.Fatalf("expected resolved cached result, got %+v", out)
	}
	if got := client.checkCalls.Load(); got != 1 {
		t.Fatalf("expected one cache check per resolve, got %d", got)
	}
}

func TestManagerResolvePanicRecoveryAndProbeRetention(t *testing.T) {
	hash := "cccccccccccccccccccccccccccccccccccccccc"
	var shouldPanic atomic.Bool
	shouldPanic.Store(true)
	var lastAllow atomic.Bool

	client := &gatedResolveClient{
		name:               "probe-provider",
		supportsCacheCheck: false,
		resolveFn: func(_ context.Context, _, _, _ string, allowUncached bool) (ResolveResult, error) {
			lastAllow.Store(allowUncached)
			if shouldPanic.Swap(false) {
				panic("boom")
			}
			if !allowUncached {
				return ResolveResult{}, ErrNotCached
			}
			return ResolveResult{Provider: "probe-provider", Ready: false, State: "downloading", Progress: 0.25}, nil
		},
	}

	mgr := NewManager(client, nil)
	req := ResolveRequest{
		InfoHash:            hash,
		FilePath:            "v01.cbz",
		Policy:              config.UncachedPolicyP2P,
		DeleteUncachedProbe: false, // keep probe queued on provider
	}

	first := mgr.Resolve(context.Background(), req)
	if first.Err == nil || !first.Attempted {
		t.Fatalf("expected error outcome on first panicked Resolve, got %+v", first)
	}

	// Entry must recover cleanly after panic and pass allowUncached=true (keepProbe) to probe provider.
	out := mgr.Resolve(context.Background(), req)
	if out.Err != nil || !out.Attempted || out.Result.Ready || out.Result.State != "downloading" {
		t.Fatalf("expected queued probe outcome after panic recovery, got %+v", out)
	}
	if !lastAllow.Load() {
		t.Fatalf("expected keepProbe to pass allowUncached=true to probe provider")
	}
}

func TestManagerCanServeLocal(t *testing.T) {
	hashCached := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	hashProbeReady := "ffffffffffffffffffffffffffffffffffffffff"
	hashUncached := "1234567890123456789012345678901234567890"

	cacheClient := &gatedResolveClient{
		name:               "cache-prov",
		supportsCacheCheck: true,
		cached:             map[string]CachedTorrent{hashCached: {Hash: hashCached}},
	}
	probeClient := &gatedResolveClient{
		name:               "probe-prov",
		supportsCacheCheck: false,
		resolveFn: func(_ context.Context, _, infoHash, _ string, _ bool) (ResolveResult, error) {
			if infoHash == hashProbeReady {
				return ResolveResult{Provider: "probe-prov", Ready: true, URL: "https://cdn.example.test/ready.cbz"}, nil
			}
			return ResolveResult{}, ErrNotCached
		},
	}

	mgr := NewMultiManager([]DebridClient{cacheClient, probeClient}, nil)

	if !mgr.CanServeLocal(context.Background(), ResolveRequest{InfoHash: hashUncached, Policy: config.UncachedPolicyDebrid}) {
		t.Fatalf("debrid-only policy must always report CanServeLocal=true")
	}
	if !mgr.CanServeLocal(context.Background(), ResolveRequest{InfoHash: hashCached, Policy: config.UncachedPolicyP2P}) {
		t.Fatalf("cached hash must report CanServeLocal=true")
	}
	if !mgr.CanServeLocal(context.Background(), ResolveRequest{InfoHash: hashProbeReady, FilePath: "v01.cbz", Policy: config.UncachedPolicyP2P}) {
		t.Fatalf("probe-ready hash must report CanServeLocal=true")
	}
	if mgr.CanServeLocal(context.Background(), ResolveRequest{InfoHash: hashUncached, FilePath: "v01.cbz", Policy: config.UncachedPolicyP2P}) {
		t.Fatalf("uncached hash under p2p policy must report CanServeLocal=false")
	}
}

type stubUserTorrentClient struct {
	name   string
	listFn func(ctx context.Context) ([]UserTorrent, error)
}

func (c *stubUserTorrentClient) Name() string             { return c.name }
func (c *stubUserTorrentClient) Enabled() bool            { return true }
func (c *stubUserTorrentClient) SupportsCacheCheck() bool { return true }
func (c *stubUserTorrentClient) CheckCached(context.Context, []string) (map[string]CachedTorrent, error) {
	return nil, nil
}
func (c *stubUserTorrentClient) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	return c.listFn(ctx)
}
func (c *stubUserTorrentClient) ResolveOrQueueFile(context.Context, string, string, string, bool) (ResolveResult, error) {
	return ResolveResult{}, ErrNotCached
}

func TestManagerListUserTorrentsLeaderCancelAndInvalidation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32

	cl := &stubUserTorrentClient{
		name: "stub",
		listFn: func(ctx context.Context) ([]UserTorrent, error) {
			n := calls.Add(1)
			if n == 1 {
				close(started)
				<-release
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return []UserTorrent{{ID: "1", Hash: "aaaa", Name: "Stale"}}, nil
			}
			return []UserTorrent{{ID: "2", Hash: "bbbb", Name: "Fresh"}}, nil
		},
	}

	mgr := NewManager(cl, nil)

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErrCh := make(chan error, 1)
	go func() {
		_, err := mgr.ListUserTorrents(leaderCtx)
		leaderErrCh <- err
	}()
	<-started

	waiterResCh := make(chan []UserTorrent, 1)
	waiterErrCh := make(chan error, 1)
	go func() {
		items, err := mgr.ListUserTorrents(context.Background())
		waiterResCh <- items
		waiterErrCh <- err
	}()
	time.Sleep(20 * time.Millisecond)

	// Cancel leader; leader must return immediately while waiter still gets flight result.
	cancelLeader()
	if err := <-leaderErrCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected leader context.Canceled, got %v", err)
	}
	// Invalidate cache while flight 1 is still in progress; flight 1 must not repopulate cache.
	mgr.invalidateUserTorrentsCache()
	close(release)

	if err := <-waiterErrCh; err != nil {
		t.Fatalf("expected waiter to succeed despite leader cancel, got %v", err)
	}
	if items := <-waiterResCh; len(items) != 1 || items[0].Name != "Stale" {
		t.Fatalf("unexpected waiter items: %+v", items)
	}

	// Next call must fetch fresh items rather than returning stale flight-1 cache.
	fresh, err := mgr.ListUserTorrents(context.Background())
	if err != nil || len(fresh) != 1 || fresh[0].Name != "Fresh" {
		t.Fatalf("expected invalidated cache to fetch Fresh, got %+v err=%v", fresh, err)
	}
}

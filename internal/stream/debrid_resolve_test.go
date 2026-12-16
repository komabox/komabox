// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"context"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/debrid"
)

func TestDebridResolveCacheLeaderCancellationDoesNotAbortWaiter(t *testing.T) {
	cache := &debridResolveCache{}
	key := debridResolveKey{infoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", allowUncached: true}
	started := make(chan struct{})
	release := make(chan struct{})
	fn := func(ctx context.Context) debridResolveOutcome {
		close(started)
		select {
		case <-ctx.Done():
			return debridResolveOutcome{attempted: true, err: ctx.Err()}
		case <-release:
			return debridResolveOutcome{
				attempted: true,
				res:       debrid.ResolveResult{Ready: true, URL: "https://cdn.example.test/shared.cbz"},
			}
		}
	}

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	defer cancelLeader()
	leaderResult := make(chan debridResolveOutcome, 1)
	go func() {
		leaderResult <- cache.resolve(leaderCtx, key, time.Second, fn)
	}()
	<-started

	waiterResult := make(chan debridResolveOutcome, 1)
	go func() {
		waiterResult <- cache.resolve(context.Background(), key, time.Second, func(context.Context) debridResolveOutcome {
			return debridResolveOutcome{attempted: true, err: context.Canceled}
		})
	}()
	time.Sleep(20 * time.Millisecond)
	cancelLeader()
	time.Sleep(20 * time.Millisecond)
	close(release)

	for name, ch := range map[string]chan debridResolveOutcome{"leader": leaderResult, "waiter": waiterResult} {
		select {
		case out := <-ch:
			if out.err != nil || !out.res.Ready || out.res.URL != "https://cdn.example.test/shared.cbz" {
				t.Fatalf("expected %s to receive shared result despite leader cancellation, got %+v", name, out)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %s result", name)
		}
	}
}

func TestDebridResolveCacheDoesNotCacheErrors(t *testing.T) {
	cache := &debridResolveCache{}
	key := debridResolveKey{infoHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	calls := 0
	first := cache.resolve(context.Background(), key, time.Second, func(context.Context) debridResolveOutcome {
		calls++
		return debridResolveOutcome{attempted: true, err: context.DeadlineExceeded}
	})
	if first.err == nil || calls != 1 {
		t.Fatalf("expected first call to fail, got %+v calls=%d", first, calls)
	}

	second := cache.resolve(context.Background(), key, time.Second, func(context.Context) debridResolveOutcome {
		calls++
		return debridResolveOutcome{
			attempted: true,
			res:       debrid.ResolveResult{Ready: true, URL: "https://cdn.example.test/retry.cbz"},
		}
	})
	if second.err != nil || !second.res.Ready || calls != 2 {
		t.Fatalf("expected immediate retry to bypass cached error, got %+v calls=%d", second, calls)
	}
}

func TestDebridResolveCachePanicDoesNotPoisonEntry(t *testing.T) {
	cache := &debridResolveCache{}
	key := debridResolveKey{infoHash: "cccccccccccccccccccccccccccccccccccccccc"}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic from first resolve")
			}
		}()
		cache.resolve(context.Background(), key, time.Second, func(context.Context) debridResolveOutcome {
			panic("boom")
		})
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	calls := 0
	out := cache.resolve(ctx, key, time.Second, func(context.Context) debridResolveOutcome {
		calls++
		return debridResolveOutcome{
			attempted: true,
			res:       debrid.ResolveResult{Ready: true, URL: "https://cdn.example.test/after-panic.cbz"},
		}
	})
	if out.err != nil || !out.res.Ready || calls != 1 {
		t.Fatalf("expected entry to recover after panic, got %+v calls=%d", out, calls)
	}
}

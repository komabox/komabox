import test from "node:test";
import assert from "node:assert/strict";
import {
  apiJSON,
  invalidateApiCache,
  peekCachedJSON,
} from "../src/lib/api.ts";
import {
  resetSessionForTests,
  setStoredAccessToken,
  setStoredToken,
} from "../src/lib/session.ts";

function withFetch(handler: typeof fetch, fn: () => Promise<void>): Promise<void> {
  const original = globalThis.fetch;
  globalThis.fetch = handler;
  return fn().finally(() => {
    globalThis.fetch = original;
  });
}

test("apiJSON caches GET responses and dedupes concurrent requests", async () => {
  invalidateApiCache();
  let calls = 0;
  await withFetch(
    async () => {
      calls++;
      await new Promise((resolve) => setTimeout(resolve, 5));
      return new Response(JSON.stringify({ items: [calls] }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    },
    async () => {
      const [a, b] = await Promise.all([
        apiJSON<{ items: number[] }>("/api/v1/browse?page=1", {
          cacheTtlMs: 60_000,
          skipAuthPrompt: true,
        }),
        apiJSON<{ items: number[] }>("/api/v1/browse?page=1", {
          cacheTtlMs: 60_000,
          skipAuthPrompt: true,
        }),
      ]);
      assert.equal(calls, 1);
      assert.deepEqual(a, b);
      const cached = await apiJSON<{ items: number[] }>("/api/v1/browse?page=1", {
        cacheTtlMs: 60_000,
        skipAuthPrompt: true,
      });
      assert.deepEqual(cached, { items: [1] });
      assert.equal(calls, 1);
      assert.deepEqual(
        peekCachedJSON<{ items: number[] }>("/api/v1/browse?page=1", 60_000),
        { items: [1] },
      );
      invalidateApiCache("/api/v1/browse");
      assert.equal(peekCachedJSON("/api/v1/browse?page=1", 60_000), undefined);
    },
  );
});

test("apiJSON bypasses cache and invalidates on non-GET", async () => {
  invalidateApiCache();
  let gets = 0;
  await withFetch(
    async (_input, init) => {
      const method = (init?.method || "GET").toUpperCase();
      if (method === "GET") {
        gets++;
        return new Response(JSON.stringify({ n: gets }), { status: 200 });
      }
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    },
    async () => {
      assert.deepEqual(
        await apiJSON("/api/v1/manga/al:1", { cacheTtlMs: 60_000, skipAuthPrompt: true }),
        { n: 1 },
      );
      assert.deepEqual(
        await apiJSON("/api/v1/manga/al:1", {
          cacheTtlMs: 60_000,
          bypassCache: true,
          skipAuthPrompt: true,
        }),
        { n: 2 },
      );
      await apiJSON("/admin/api/other", { method: "PUT", body: "{}", skipAuthPrompt: true });
      // Mutations invalidate only their scoped prefixes by default.
      assert.deepEqual(peekCachedJSON("/api/v1/manga/al:1", 60_000), { n: 2 });
      await apiJSON("/api/v1/manga/al:1", {
        method: "PUT",
        body: "{}",
        skipAuthPrompt: true,
        invalidateCache: ["/api/v1/manga"],
      });
      assert.equal(peekCachedJSON("/api/v1/manga/al:1", 60_000), undefined);
    },
  );
});

test("peekCachedJSON scopes keys by accessTokenOnly and raw authToken", async () => {
  resetSessionForTests();
  invalidateApiCache();
  try {
    setStoredToken("admin-secret");
    await withFetch(
      async (_input, init) => {
        const auth = new Headers(init?.headers).get("Authorization");
        return new Response(JSON.stringify({ auth }), { status: 200 });
      },
      async () => {
        await apiJSON("/api/v1/browse?page=1", {
          cacheTtlMs: 60_000,
          accessTokenOnly: true,
          skipAuthPrompt: true,
        });
        await apiJSON("/api/v1/browse?page=1", {
          cacheTtlMs: 60_000,
          accessTokenOnly: false,
          skipAuthPrompt: true,
        });

        assert.deepEqual(
          peekCachedJSON("/api/v1/browse?page=1", { maxAgeMs: 60_000, accessTokenOnly: true }),
          { auth: null },
        );
        assert.deepEqual(
          peekCachedJSON("/api/v1/browse?page=1", { maxAgeMs: 60_000, accessTokenOnly: false }),
          { auth: "Bearer admin-secret" },
        );
        assert.deepEqual(
          peekCachedJSON("/api/v1/browse?page=1", { maxAgeMs: 60_000, authToken: "admin-secret" }),
          { auth: "Bearer admin-secret" },
        );
        assert.deepEqual(
          peekCachedJSON("/api/v1/browse?page=1", { maxAgeMs: 60_000, authToken: "" }),
          { auth: null },
        );

        setStoredAccessToken("client-secret");
        assert.equal(
          peekCachedJSON("/api/v1/browse?page=1", { maxAgeMs: 60_000, accessTokenOnly: true }),
          undefined,
        );
      },
    );
  } finally {
    resetSessionForTests();
    invalidateApiCache();
  }
});

test("apiJSON isolates AbortSignal callers from shared in-flight GETs", async () => {
  invalidateApiCache();
  let calls = 0;
  await withFetch(
    async (_input, init) => {
      calls++;
      return new Promise<Response>((resolve, reject) => {
        const signal = init?.signal;
        if (signal?.aborted) {
          reject(new DOMException("Aborted", "AbortError"));
          return;
        }
        const timer = setTimeout(() => {
          resolve(new Response(JSON.stringify({ ok: true, calls }), { status: 200 }));
        }, 20);
        signal?.addEventListener(
          "abort",
          () => {
            clearTimeout(timer);
            reject(new DOMException("Aborted", "AbortError"));
          },
          { once: true },
        );
      });
    },
    async () => {
      const controller = new AbortController();
      const callerA = apiJSON<{ ok: boolean }>("/api/v1/browse?page=2", {
        cacheTtlMs: 60_000,
        signal: controller.signal,
        skipAuthPrompt: true,
      });
      const callerB = apiJSON<{ ok: boolean }>("/api/v1/browse?page=2", {
        cacheTtlMs: 60_000,
        skipAuthPrompt: true,
      });

      controller.abort();
      await assert.rejects(() => callerA, { name: "AbortError" });
      const resultB = await callerB;
      assert.equal(resultB.ok, true);
      assert.equal(calls, 2);
    },
  );
});

test("in-flight GET started before a mutation does not repopulate cache after invalidation", async () => {
  invalidateApiCache();
  let releaseGet: (() => void) | null = null;
  await withFetch(
    async (_input, init) => {
      const method = (init?.method || "GET").toUpperCase();
      if (method === "GET") {
        await new Promise<void>((resolve) => {
          releaseGet = resolve;
        });
        return new Response(JSON.stringify({ stale: true }), { status: 200 });
      }
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    },
    async () => {
      const inflightGet = apiJSON<{ stale: boolean }>("/api/v1/browse?page=3", {
        cacheTtlMs: 60_000,
        skipAuthPrompt: true,
      });
      // Mutation completes and invalidates while GET is still in-flight.
      await apiJSON("/admin/api/downloads", {
        method: "POST",
        body: "{}",
        invalidateCache: ["/api/v1/"],
        skipAuthPrompt: true,
      });
      releaseGet!();
      const data = await inflightGet;
      assert.deepEqual(data, { stale: true });
      assert.equal(peekCachedJSON("/api/v1/browse?page=3", 60_000), undefined);
    },
  );
});

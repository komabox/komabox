import test from "node:test";
import assert from "node:assert/strict";
import {
  apiJSON,
  invalidateApiCache,
  peekCachedJSON,
} from "../src/lib/api.ts";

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

import test from "node:test";
import assert from "node:assert/strict";
import {
  adminApi,
  clientApi,
  buildCatalogEndpoint,
  buildSeriesDetailEndpoint,
  buildSeriesReleasesEndpoint,
} from "../src/lib/transport.ts";
import { invalidateApiCache, peekCachedJSON } from "../src/lib/api.ts";

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function withFetch(handler: typeof fetch, fn: () => Promise<void>): Promise<void> {
  const original = globalThis.fetch;
  globalThis.fetch = handler;
  return fn().finally(() => {
    globalThis.fetch = original;
  });
}

test("transport path builders encode params consistently", () => {
  assert.equal(
    buildCatalogEndpoint({ q: "Sample", category: "3_1", page: 2 }),
    "/api/v1/search?page=2&category=3_1&q=Sample",
  );
  assert.equal(buildSeriesDetailEndpoint("al:777"), "/api/v1/manga/al%3A777");
  assert.equal(
    buildSeriesReleasesEndpoint("al:777", { view: "all", uncached: "p2p" }),
    "/api/v1/manga/al%3A777/releases?view=all&uncached=p2p",
  );
  assert.equal(
    buildSeriesReleasesEndpoint("al:777", { checkShowAll: true }),
    "/api/v1/manga/al%3A777/releases?checkShowAll=1",
  );
});

test("typed transport mutations use scoped cache invalidation", async () => {
  invalidateApiCache();
  const calls: Array<{ method: string; url: string; body: string | null }> = [];
  const browsePath = "/api/v1/browse?page=1";
  const indexerPath = "/admin/api/indexer/search?page=1&sort=seeders";
  await withFetch(
    async (input, init) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      calls.push({ method, url, body: typeof init?.body === "string" ? init.body : null });
      if (url === browsePath) {
        return jsonResponse({ items: [], page: 1, hasNextPage: false, source: "html" });
      }
      if (url === indexerPath) {
        return jsonResponse({ items: [], page: 1, hasNextPage: false, source: "html" });
      }
      if (url === "/admin/api/settings" && method === "PUT") {
        return jsonResponse({ nyaaUrl: "" });
      }
      if (url === "/admin/api/services/sample" && method === "PUT") {
        return jsonResponse({ services: [] });
      }
      if (url === "/admin/api/downloads" && method === "POST") {
        return jsonResponse({ status: "ok", source: "p2p" });
      }
      if (url === "/admin/api/services/sample/test") {
        return jsonResponse({ ok: true, provider: "sample" });
      }
      throw new Error(`unexpected fetch ${method} ${url}`);
    },
    async () => {
      await clientApi.browse({ page: 1 }, { cacheTtlMs: 60_000, skipAuthPrompt: true });
      await adminApi.listIndexer({ page: 1, sort: "seeders" }, { cacheTtlMs: 60_000, skipAuthPrompt: true });
      assert.ok(peekCachedJSON(browsePath, 60_000));
      assert.ok(peekCachedJSON(indexerPath, 60_000));

      // Verification endpoints leave cached views intact.
      await adminApi.testService("sample", { apiKey: "key" }, { skipAuthPrompt: true });
      assert.ok(peekCachedJSON(browsePath, 60_000));
      assert.ok(peekCachedJSON(indexerPath, 60_000));

      // Settings mutations invalidate both catalog and indexer caches.
      await adminApi.updateSettings({ cacheBypass: true }, { skipAuthPrompt: true });
      assert.equal(peekCachedJSON(browsePath, 60_000), undefined);
      assert.equal(peekCachedJSON(indexerPath, 60_000), undefined);

      // Re-populate caches, then verify service mutations invalidate both.
      await clientApi.browse({ page: 1 }, { cacheTtlMs: 60_000, skipAuthPrompt: true });
      await adminApi.listIndexer({ page: 1, sort: "seeders" }, { cacheTtlMs: 60_000, skipAuthPrompt: true });
      assert.ok(peekCachedJSON(browsePath, 60_000));
      assert.ok(peekCachedJSON(indexerPath, 60_000));

      await adminApi.updateService("sample", { enabled: true }, { skipAuthPrompt: true });
      assert.equal(peekCachedJSON(browsePath, 60_000), undefined);
      assert.equal(peekCachedJSON(indexerPath, 60_000), undefined);

      // Download mutations invalidate catalog/release caches.
      await clientApi.browse({ page: 1 }, { cacheTtlMs: 60_000, skipAuthPrompt: true });
      assert.ok(peekCachedJSON(browsePath, 60_000));
      await adminApi.startDownload(
        { infoHash: "abc", pinned: true },
        { skipAuthPrompt: true },
      );
      assert.equal(peekCachedJSON(browsePath, 60_000), undefined);
    },
  );

  assert.deepEqual(
    calls.map((c) => `${c.method} ${c.url}`),
    [
      `GET ${browsePath}`,
      `GET ${indexerPath}`,
      "POST /admin/api/services/sample/test",
      "PUT /admin/api/settings",
      `GET ${browsePath}`,
      `GET ${indexerPath}`,
      "PUT /admin/api/services/sample",
      `GET ${browsePath}`,
      "POST /admin/api/downloads",
    ],
  );
  assert.equal(calls[2].body, JSON.stringify({ credentials: { apiKey: "key" } }));
  assert.equal(calls[3].body, JSON.stringify({ cacheBypass: true }));
});

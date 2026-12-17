import test from "node:test";
import assert from "node:assert/strict";
import {
  ACCESS_TOKEN_REQUIRED_MESSAGE,
  ADMIN_KEY_VERIFY_ERROR_MESSAGE,
  ApiError,
  INVALID_ACCESS_TOKEN_MESSAGE,
  INVALID_ADMIN_KEY_MESSAGE,
  bootstrapReaderSession,
  clearReaderAccessToken,
  ensureCapabilities,
  getSessionState,
  invalidateCapabilities,
  reportUnauthorized,
  resetSessionForTests,
  saveReaderAccessToken,
  setStoredAccessToken,
  setStoredToken,
  subscribeSession,
  subscribeUnauthorized,
  tokenErrorMessage,
  type UnauthorizedEvent,
} from "../src/lib/session.ts";
import { apiJSON } from "../src/lib/api.ts";
import { adminApi } from "../src/lib/transport.ts";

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

function healthzBody(overrides: Record<string, unknown> = {}) {
  return {
    service: "komabox",
    status: "ok",
    uptimeSec: 10,
    storageLimitBytes: 0,
    adminEnabled: true,
    accessTokenRequired: true,
    indexerConfigured: true,
    seriesAdminMode: "show",
    defaultSort: "seeders",
    defaultCategory: "3_1",
    ...overrides,
  };
}

test("tokenErrorMessage centralizes admin and access validation copy", () => {
  assert.equal(tokenErrorMessage("admin", "invalid"), INVALID_ADMIN_KEY_MESSAGE);
  assert.equal(tokenErrorMessage("admin", "error"), ADMIN_KEY_VERIFY_ERROR_MESSAGE);
  assert.equal(tokenErrorMessage("access", "invalid"), INVALID_ACCESS_TOKEN_MESSAGE);
  assert.equal(
    tokenErrorMessage("access", "error"),
    "Could not verify the access token. Check your connection and try again.",
  );
});

test("structured unauthorized events classify backend codes and fan out to all listeners", async () => {
  resetSessionForTests();
  const receivedA: UnauthorizedEvent[] = [];
  const receivedB: UnauthorizedEvent[] = [];
  const unsubscribeA = subscribeUnauthorized((event) => receivedA.push(event));
  const unsubscribeB = subscribeUnauthorized((event) => receivedB.push(event));

  reportUnauthorized({ path: "/api/v1/browse", code: "access_token_required" });
  reportUnauthorized({ path: "/api/v1/search?q=x", code: "invalid_access_token" });
  reportUnauthorized({ path: "/admin/api/overview" });

  assert.deepEqual(receivedA, [
    { path: "/api/v1/browse", code: "access_token_required", scope: "access", reason: "required" },
    { path: "/api/v1/search?q=x", code: "invalid_access_token", scope: "access", reason: "invalid" },
    { path: "/admin/api/overview", code: undefined, scope: "admin", reason: "unauthorized" },
  ]);
  assert.deepEqual(receivedB, receivedA);

  unsubscribeA();
  reportUnauthorized({ path: "/admin/api/settings" });
  assert.equal(receivedA.length, 3);
  assert.equal(receivedB.length, 4);
  unsubscribeB();
});

test("apiJSON preserves backend error code on ApiError", async () => {
  await withFetch(
    async () => jsonResponse({ error: "access token required", code: "access_token_required" }, 401),
    async () => {
      await assert.rejects(
        () => apiJSON("/api/v1/browse", { skipAuthPrompt: true }),
        (err: unknown) =>
          err instanceof ApiError &&
          err.status === 401 &&
          err.code === "access_token_required" &&
          err.message === "access token required",
      );
    },
  );
});

test("capabilities snapshot is cached and in-flight deduped", async () => {
  resetSessionForTests();
  let healthzCalls = 0;
  const authHeaders: Array<string | null> = [];
  await withFetch(
    async (input, init) => {
      assert.equal(String(input), "/healthz");
      healthzCalls++;
      authHeaders.push(new Headers(init?.headers).get("Authorization"));
      return jsonResponse(healthzBody({ defaultSort: "id" }));
    },
    async () => {
      setStoredAccessToken("access-one");
      const [a, b] = await Promise.all([
        ensureCapabilities({ accessTokenOnly: true }),
        ensureCapabilities({ accessTokenOnly: true }),
      ]);
      assert.equal(healthzCalls, 1);
      assert.deepEqual(a, b);
      assert.equal(a?.defaultSort, "id");
      assert.deepEqual(authHeaders, ["Bearer access-one"]);

      const again = await ensureCapabilities({ accessTokenOnly: true });
      assert.equal(again?.defaultSort, "id");
      assert.equal(healthzCalls, 1);
      assert.equal(getSessionState().capabilities?.defaultSort, "id");
    },
  );
});

test("capabilities cache respects token scope and invalidates on token changes", async () => {
  resetSessionForTests();
  const authHeaders: Array<string | null> = [];
  await withFetch(
    async (_input, init) => {
      authHeaders.push(new Headers(init?.headers).get("Authorization"));
      return jsonResponse(healthzBody());
    },
    async () => {
      setStoredToken("admin-one");
      await ensureCapabilities({ accessTokenOnly: true });
      assert.equal(authHeaders[0], null);

      resetSessionForTests();
      authHeaders.length = 0;
      setStoredToken("admin-one");
      await ensureCapabilities();
      assert.equal(authHeaders[0], "Bearer admin-one");

      setStoredToken("admin-two");
      await ensureCapabilities();
      assert.equal(authHeaders[1], "Bearer admin-two");
      assert.equal(getSessionState().adminToken, "admin-two");
      assert.equal(getSessionState().authRevision, 2);
    },
  );
});

test("invalidateCapabilities refetches without flashing null and clears when refetch is false", async () => {
  resetSessionForTests();
  let healthzCalls = 0;
  await withFetch(
    async () => {
      healthzCalls++;
      return jsonResponse(healthzBody({ defaultCategory: healthzCalls === 1 ? "3_1" : "3_3" }));
    },
    async () => {
      await ensureCapabilities();
      assert.equal(healthzCalls, 1);
      invalidateCapabilities();
      // Keep the prior snapshot visible while the background refetch is in-flight.
      assert.equal(getSessionState().capabilities?.defaultCategory, "3_1");
      const next = await ensureCapabilities();
      assert.equal(next?.defaultCategory, "3_3");
      assert.equal(healthzCalls, 2);

      invalidateCapabilities({ refetch: false });
      assert.equal(getSessionState().capabilities, null);
      assert.equal(healthzCalls, 2);
    },
  );
});

test("capabilities invalidation is explicit at the typed transport seam", async () => {
  resetSessionForTests();
  let healthzCalls = 0;
  await withFetch(
    async (input, init) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url === "/healthz") {
        healthzCalls++;
        return jsonResponse(healthzBody());
      }
      if (url === "/admin/api/settings" && method === "PUT") {
        return jsonResponse({ ok: true });
      }
      throw new Error(`unexpected fetch ${method} ${url}`);
    },
    async () => {
      await ensureCapabilities();
      assert.equal(healthzCalls, 1);

      // A generic apiJSON mutation must not know admin route semantics.
      await apiJSON("/admin/api/settings", { method: "PUT", body: "{}", skipAuthPrompt: true });
      await ensureCapabilities();
      assert.equal(healthzCalls, 1);

      await adminApi.updateSettings({ cacheBypass: true }, { skipAuthPrompt: true });
      await ensureCapabilities();
      assert.equal(healthzCalls, 2);
    },
  );
});

test("successful settings and services mutations invalidate capabilities", async () => {
  resetSessionForTests();
  let healthzCalls = 0;
  await withFetch(
    async (input, init) => {
      const url = String(input);
      const method = (init?.method || "GET").toUpperCase();
      if (url === "/healthz") {
        healthzCalls++;
        return jsonResponse(healthzBody());
      }
      if (url === "/admin/api/settings" && method === "PUT") {
        return jsonResponse({ ok: true });
      }
      if (url === "/admin/api/services/torbox" && method === "PUT") {
        return jsonResponse({ ok: true });
      }
      throw new Error(`unexpected fetch ${method} ${url}`);
    },
    async () => {
      await ensureCapabilities();
      assert.equal(healthzCalls, 1);
      await adminApi.updateSettings({ cacheBypass: true }, { skipAuthPrompt: true });
      await ensureCapabilities();
      assert.equal(healthzCalls, 2);
      await adminApi.updateService("torbox", { enabled: true }, { skipAuthPrompt: true });
      await ensureCapabilities();
      assert.equal(healthzCalls, 3);
    },
  );
});

test("reader bootstrap loads capabilities and drives the access-token gate", async () => {
  resetSessionForTests();
  let healthzCalls = 0;
  const authChecks: Array<string | null> = [];
  const body = healthzBody({
    accessTokenRequired: true,
    adminEnabled: true,
    indexerConfigured: false,
    seriesAdminMode: "admin",
  });
  await withFetch(
    async (input, init) => {
      const url = String(input);
      const auth = new Headers(init?.headers).get("Authorization");
      if (url === "/healthz") {
        healthzCalls++;
        return jsonResponse(body);
      }
      if (url === "/api/v1/auth-check") {
        authChecks.push(auth);
        if (auth === "Bearer good-token") return jsonResponse({ ok: true });
        return jsonResponse({ error: "invalid access token", code: "invalid_access_token" }, 401);
      }
      throw new Error(`unexpected fetch ${url}`);
    },
    async () => {
      await bootstrapReaderSession("");
      let state = getSessionState();
      assert.equal(state.reader.authReady, true);
      assert.equal(state.reader.browserReaderDisabled, false);
      assert.equal(state.reader.tokenRequired, true);
      assert.equal(state.reader.indexerConfigured, false);
      assert.equal(state.reader.adminEnabled, true);
      assert.equal(state.reader.gateOpen, true);
      assert.equal(state.reader.gateMessage, ACCESS_TOKEN_REQUIRED_MESSAGE);
      assert.equal(state.capabilities?.seriesAdminMode, "admin");
      assert.equal(authChecks.length, 0);

      const invalid = await saveReaderAccessToken("bad-token");
      assert.equal(invalid, "invalid");
      state = getSessionState();
      assert.equal(state.accessToken, "");
      assert.equal(state.reader.gateOpen, true);

      const valid = await saveReaderAccessToken("good-token");
      assert.equal(valid, "valid");
      state = getSessionState();
      assert.equal(state.accessToken, "good-token");
      assert.equal(state.reader.gateOpen, false);
      assert.equal(state.reader.gateMessage, "");
      assert.equal(authChecks.at(-1), "Bearer good-token");
      await ensureCapabilities({ accessTokenOnly: true });
      assert.ok(healthzCalls >= 2);

      reportUnauthorized({ path: "/api/v1/browse", code: "invalid_access_token" });
      state = getSessionState();
      assert.equal(state.reader.gateOpen, true);
      assert.equal(state.reader.gateMessage, INVALID_ACCESS_TOKEN_MESSAGE);

      reportUnauthorized({ path: "/api/v1/browse", code: "access_token_required" });
      state = getSessionState();
      assert.equal(state.reader.gateOpen, true);
      assert.equal(state.reader.gateMessage, ACCESS_TOKEN_REQUIRED_MESSAGE);

      clearReaderAccessToken();
      state = getSessionState();
      assert.equal(state.accessToken, "");
      assert.equal(state.reader.gateOpen, true);
      assert.equal(state.reader.gateMessage, ACCESS_TOKEN_REQUIRED_MESSAGE);
    },
  );
});

test("reader bootstrap skips token gate and marks reader disabled when disabled", async () => {
  resetSessionForTests();
  let authChecks = 0;
  await withFetch(
    async (input) => {
      const url = String(input);
      if (url === "/healthz") {
        return jsonResponse(healthzBody({ browserReaderEnabled: false }));
      }
      if (url === "/api/v1/auth-check") {
        authChecks++;
        return jsonResponse({ ok: true });
      }
      throw new Error(`unexpected fetch ${url}`);
    },
    async () => {
      await bootstrapReaderSession("");
      const state = getSessionState();
      assert.equal(state.capabilities?.browserReaderEnabled, false);
      assert.equal(state.reader.browserReaderDisabled, true);
      assert.equal(state.reader.gateOpen, false);
      assert.equal(state.reader.authReady, true);
      assert.equal(authChecks, 0);
    },
  );
});

test("reader bootstrap treats missing browserReaderEnabled as enabled", async () => {
  resetSessionForTests();
  await withFetch(
    async () => jsonResponse(healthzBody({ accessTokenRequired: false })),
    async () => {
      await bootstrapReaderSession("");
      assert.equal(getSessionState().reader.browserReaderDisabled, false);
    },
  );
});

test("reader remount refreshes access-scoped capabilities", async () => {
  resetSessionForTests();
  const authHeaders: Array<string | null> = [];
  await withFetch(
    async (input, init) => {
      assert.equal(String(input), "/healthz");
      authHeaders.push(new Headers(init?.headers).get("Authorization"));
      return jsonResponse(healthzBody({ accessTokenRequired: false }));
    },
    async () => {
      await bootstrapReaderSession("");
      assert.equal(authHeaders.length, 1);
      assert.equal(authHeaders[0], null);

      setStoredToken("admin-token");
      await ensureCapabilities();
      assert.equal(authHeaders.at(-1), "Bearer admin-token");

      await bootstrapReaderSession("");
      assert.equal(authHeaders.at(-1), null);
      assert.equal(getSessionState().capabilities?.accessTokenRequired, false);
    },
  );
});

test("reader bootstrap adopts a URL token when valid", async () => {
  resetSessionForTests();
  const authChecks: Array<string | null> = [];
  const healthzHeaders: Array<string | null> = [];
  await withFetch(
    async (input, init) => {
      const url = String(input);
      const auth = new Headers(init?.headers).get("Authorization");
      if (url === "/healthz") {
        healthzHeaders.push(auth);
        return jsonResponse(healthzBody({ accessTokenRequired: true }));
      }
      if (url === "/api/v1/auth-check") {
        authChecks.push(auth);
        return auth === "Bearer url-token"
          ? jsonResponse({ ok: true })
          : jsonResponse({ error: "invalid access token", code: "invalid_access_token" }, 401);
      }
      throw new Error(`unexpected fetch ${url}`);
    },
    async () => {
      await bootstrapReaderSession("url-token");
      const state = getSessionState();
      assert.equal(state.accessToken, "url-token");
      assert.equal(state.reader.gateOpen, false);
      assert.equal(authChecks[0], "Bearer url-token");
      await ensureCapabilities({ accessTokenOnly: true });
      assert.ok(healthzHeaders.includes("Bearer url-token"));
    },
  );
});

test("transient /healthz failure followed by access 401 still opens the reader token gate", async () => {
  resetSessionForTests();
  await withFetch(
    async () => new Response("server error", { status: 503 }),
    async () => {
      await bootstrapReaderSession("");
      let state = getSessionState();
      assert.equal(state.reader.authReady, true);
      assert.equal(state.reader.tokenRequired, false);
      assert.equal(state.reader.gateOpen, false);

      reportUnauthorized({ path: "/api/v1/browse", code: "access_token_required" });
      state = getSessionState();
      assert.equal(state.reader.tokenRequired, true);
      assert.equal(state.reader.gateOpen, true);
      assert.equal(state.reader.gateMessage, ACCESS_TOKEN_REQUIRED_MESSAGE);
    },
  );
});

test("reader remount refreshes capabilities without flapping authReady to false", async () => {
  resetSessionForTests();
  await withFetch(
    async () => jsonResponse(healthzBody({ accessTokenRequired: false })),
    async () => {
      await bootstrapReaderSession("");
      assert.equal(getSessionState().reader.authReady, true);

      const observedAuthReady: boolean[] = [];
      const unsubscribe = subscribeSession(() => {
        observedAuthReady.push(getSessionState().reader.authReady);
      });
      try {
        setStoredToken("admin-token");
        await ensureCapabilities();
        await bootstrapReaderSession("");
      } finally {
        unsubscribe();
      }
      assert.equal(getSessionState().reader.authReady, true);
      assert.equal(observedAuthReady.includes(false), false);
    },
  );
});

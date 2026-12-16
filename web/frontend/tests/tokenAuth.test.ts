import test from "node:test";
import assert from "node:assert/strict";
import { verifyAccessToken, verifyAdminToken } from "../src/lib/session.ts";

function withFetch(handler: typeof fetch, fn: () => Promise<void>): Promise<void> {
  const original = globalThis.fetch;
  globalThis.fetch = handler;
  return fn().finally(() => {
    globalThis.fetch = original;
  });
}

test("verifyAdminToken checks the admin endpoint with the candidate header", async () => {
  const calls: Array<{ url: string; auth: string | null }> = [];
  await withFetch(
    async (input, init) => {
      const headers = new Headers(init?.headers);
      calls.push({ url: String(input), auth: headers.get("Authorization") });
      return new Response('{"ok":true}', { status: 200 });
    },
    async () => {
      assert.equal(await verifyAdminToken("candidate-key"), "valid");
    },
  );
  assert.deepEqual(calls, [
    { url: "/admin/api/auth-check", auth: "Bearer candidate-key" },
  ]);
});

test("verifyAccessToken checks the client endpoint and classifies failures", async () => {
  const paths: string[] = [];
  const responses: Array<() => Response> = [
    () => new Response('{"ok":true}', { status: 200 }),
    () => new Response('{"error":"unauthorized"}', { status: 401 }),
    () => new Response('{"error":"boom"}', { status: 500 }),
  ];
  await withFetch(
    async (input) => {
      paths.push(String(input));
      return responses.shift()!();
    },
    async () => {
      assert.equal(await verifyAccessToken("good"), "valid");
      assert.equal(await verifyAccessToken("bad"), "invalid");
      assert.equal(await verifyAccessToken("server-error"), "error");
    },
  );
  assert.deepEqual(paths, [
    "/api/v1/auth-check",
    "/api/v1/auth-check",
    "/api/v1/auth-check",
  ]);

  await withFetch(
    async () => {
      throw new Error("network down");
    },
    async () => {
      assert.equal(await verifyAccessToken("good"), "error");
    },
  );
});

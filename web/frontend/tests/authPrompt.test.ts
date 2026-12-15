import test from "node:test";
import assert from "node:assert/strict";
import { isPublicAdminPath, shouldPromptClientAccessToken } from "../src/lib/authPrompt.ts";

test("isPublicAdminPath matches series and reader admin views only", () => {
  assert.equal(isPublicAdminPath("/admin/series/al:1"), true);
  assert.equal(isPublicAdminPath("/admin/reader/al:1"), true);
  assert.equal(isPublicAdminPath("/admin"), false);
  assert.equal(isPublicAdminPath("/admin/settings"), false);
  assert.equal(isPublicAdminPath("/admin/series"), false);
});

test("shouldPromptClientAccessToken defers admin routes until admin key is stored", () => {
  assert.equal(shouldPromptClientAccessToken("/admin/settings", false), false);
  assert.equal(shouldPromptClientAccessToken("/admin/settings", true), true);
  assert.equal(shouldPromptClientAccessToken("/admin/series/al:1", false), true);
  assert.equal(shouldPromptClientAccessToken("/admin/reader/al:1", false), true);
  assert.equal(shouldPromptClientAccessToken("/admin/settings", true), true);
});

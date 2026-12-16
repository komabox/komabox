import test from "node:test";
import assert from "node:assert/strict";
import {
  buildCredentialPayload,
  clearedCredentialPayload,
  hasCredentialDraft,
  moveServiceInOrder,
} from "../src/lib/debridEditor.ts";
import type { DebridServiceView } from "../src/types/api.ts";

const service = {
  id: "sample",
  name: "Sample Provider",
  description: "",
  supportsCacheCheck: true,
  fields: [
    { key: "apiKey", label: "API Key", placeholder: "", secret: true, required: true },
    { key: "account", label: "Account", placeholder: "", secret: false, required: false },
  ],
  enabled: false,
  configured: false,
  active: false,
  maskedCredentials: {},
} satisfies DebridServiceView;

test("buildCredentialPayload trims non-empty fields and ignores unknown keys", () => {
  assert.deepEqual(
    buildCredentialPayload(service, {
      apiKey: "  secret-key  ",
      account: "   ",
      unknown: "ignored",
    }),
    { apiKey: "secret-key" },
  );
  assert.deepEqual(buildCredentialPayload(service, {}), {});
});

test("hasCredentialDraft detects any non-blank field draft", () => {
  assert.equal(hasCredentialDraft(service, {}), false);
  assert.equal(hasCredentialDraft(service, { apiKey: "   ", account: "" }), false);
  assert.equal(hasCredentialDraft(service, { account: " sample " }), true);
});

test("clearedCredentialPayload blanks every configured field key", () => {
  assert.deepEqual(clearedCredentialPayload(service), { apiKey: "", account: "" });
});

test("moveServiceInOrder moves within a filtered group without disturbing unrelated order", () => {
  assert.deepEqual(
    moveServiceInOrder(["torbox", "realdebrid", "premiumize"], "torbox", "premiumize", 1),
    ["realdebrid", "premiumize", "torbox"],
  );
  assert.deepEqual(
    moveServiceInOrder(["realdebrid", "premiumize", "torbox"], "torbox", "premiumize", -1),
    ["realdebrid", "torbox", "premiumize"],
  );
  assert.equal(moveServiceInOrder(["torbox"], "missing", "torbox", 1), null);
  assert.equal(moveServiceInOrder(["torbox", "realdebrid"], "torbox", "torbox", 1), null);
  assert.equal(moveServiceInOrder(["torbox", "realdebrid"], "torbox", "torbox", -1), null);
});

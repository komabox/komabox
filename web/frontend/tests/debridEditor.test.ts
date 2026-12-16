import test from "node:test";
import assert from "node:assert/strict";
import {
  buildCredentialPayload,
  clearedCredentialPayload,
  hasCredentialDraft,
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

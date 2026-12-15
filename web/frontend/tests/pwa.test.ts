import test from "node:test";
import assert from "node:assert/strict";
import {
  hasStoredPwaInstalled,
  isIosDevice,
  isStandaloneMode,
  markPwaInstalled,
} from "../src/lib/pwa.ts";

test("isStandaloneMode detects standalone display mode", () => {
  assert.equal(
    isStandaloneMode((q) => q === "(display-mode: standalone)"),
    true,
  );
  assert.equal(
    isStandaloneMode((q) => q === "(display-mode: browser)"),
    false,
  );
});

test("isStandaloneMode detects iOS navigator.standalone", () => {
  assert.equal(
    isStandaloneMode(() => false, true),
    true,
  );
  assert.equal(
    isStandaloneMode(() => false, false),
    false,
  );
});

test("isIosDevice identifies iPhone/iPad including iPad desktop UA", () => {
  assert.equal(
    isIosDevice("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X)", 5),
    true,
  );
  assert.equal(
    isIosDevice("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", 5),
    true,
  );
  assert.equal(
    isIosDevice("Mozilla/5.0 (Linux; Android 14) Mobile", 5),
    false,
  );
  assert.equal(
    isIosDevice("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)", 0),
    false,
  );
});

test("installed flag persists in storage", () => {
  const store = new Map<string, string>();
  const storage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => {
      store.set(key, value);
    },
  };
  assert.equal(hasStoredPwaInstalled(storage), false);
  markPwaInstalled(storage);
  assert.equal(hasStoredPwaInstalled(storage), true);
});

import test from "node:test";
import assert from "node:assert/strict";
import { isIosDevice, isStandaloneMode } from "../src/lib/usePwaInstall.ts";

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



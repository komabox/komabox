import test from "node:test";
import assert from "node:assert/strict";
import { backFallbackFromState, canGoBackInApp } from "../src/lib/useBackNavigation.ts";

test("canGoBackInApp detects prior in-app history entries", () => {
  assert.equal(canGoBackInApp({ idx: 0 }), false);
  assert.equal(canGoBackInApp({ idx: 1 }), true);
  assert.equal(canGoBackInApp(null), false);
  assert.equal(canGoBackInApp(undefined), false);
  assert.equal(canGoBackInApp({}), false);
  assert.equal(canGoBackInApp({ idx: "1" }), false);
});

test("backFallbackFromState reads explicit origin routes", () => {
  assert.equal(backFallbackFromState({ from: "/admin/indexer?q=sample" }), "/admin/indexer?q=sample");
  assert.equal(backFallbackFromState({ from: "" }), undefined);
  assert.equal(backFallbackFromState({ backTo: "/admin/series/x" }), undefined);
  assert.equal(backFallbackFromState(null), undefined);
});

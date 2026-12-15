import test from "node:test";
import assert from "node:assert/strict";
import {
  indexerConfiguredFromHealthz,
  isReaderCatalogRoute,
  readerIndexerGateMode,
  shouldShowIndexerSetupGate,
} from "../src/lib/readerIndexerGate.ts";

test("isReaderCatalogRoute matches home and browse only", () => {
  assert.equal(isReaderCatalogRoute("/"), true);
  assert.equal(isReaderCatalogRoute("/browse"), true);
  assert.equal(isReaderCatalogRoute("/browse/"), true);
  assert.equal(isReaderCatalogRoute("/BROWSE"), true);
  assert.equal(isReaderCatalogRoute("/manga/al:1"), false);
  assert.equal(isReaderCatalogRoute("/read/token"), false);
  assert.equal(isReaderCatalogRoute("/browse/extra"), false);
});

test("indexerConfiguredFromHealthz treats missing or failed healthz as configured", () => {
  assert.equal(indexerConfiguredFromHealthz({ indexerConfigured: false }), false);
  assert.equal(indexerConfiguredFromHealthz({ indexerConfigured: true }), true);
  assert.equal(indexerConfiguredFromHealthz({}), true);
  assert.equal(indexerConfiguredFromHealthz(null), true);
  assert.equal(indexerConfiguredFromHealthz(undefined), true);
});

test("shouldShowIndexerSetupGate only gates unconfigured catalog routes", () => {
  assert.equal(shouldShowIndexerSetupGate("/", false), true);
  assert.equal(shouldShowIndexerSetupGate("/browse", false), true);
  assert.equal(shouldShowIndexerSetupGate("/browse/", false), true);
  assert.equal(shouldShowIndexerSetupGate("/", true), false);
  assert.equal(shouldShowIndexerSetupGate("/browse", true), false);
  assert.equal(shouldShowIndexerSetupGate("/manga/al:1", false), false);
  assert.equal(shouldShowIndexerSetupGate("/read/token", false), false);
});

test("readerIndexerGateMode prefers admin setup only when admin is enabled", () => {
  assert.equal(readerIndexerGateMode(true), "admin");
  assert.equal(readerIndexerGateMode(false), "headless");
  assert.equal(readerIndexerGateMode(undefined), "headless");
});

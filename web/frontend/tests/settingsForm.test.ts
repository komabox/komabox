import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_SETTINGS_FORM,
  hideUncachedControlState,
  settingsFormFromAdmin,
  settingsFormPatch,
  uncachedPolicyOptions,
} from "../src/lib/settingsForm.ts";
import type { AdminSettings } from "../src/types/api.ts";

function adminSettings(overrides: Partial<AdminSettings> = {}): AdminSettings {
  return {
    nyaaUrl: "https://mirror.example.test",
    defaultUncachedPolicy: "p2p",
    defaultSort: "seeders",
    defaultCategory: "3_1",
    storageLimitBytes: Math.round(1.5 * 1024 ** 3),
    debridCacheLimitBytes: 0,
    p2pDisabled: false,
    p2pSeedRatio: 0.5,
    p2pSeedMaxDurationSec: 7200,
    p2pMaxUploadBps: 128 * 1024,
    p2pMaxDownloadBps: 0,
    cacheBypass: false,
    hideUncachedTorrents: true,
    dedupReleases: true,
    hideChapters: true,
    seriesAdminMode: "show",
    setupCompleted: true,
    deleteUncachedProbe: false,
    hasAdminKey: true,
    hasApiToken: false,
    logLevel: "info",
    logFormat: "text",
    logSensitiveInfo: false,
    logViewerMaxMb: 20,
    ...overrides,
  };
}

test("settingsFormFromAdmin decodes byte/time units and clamps P2P-disabled policy", () => {
  const form = settingsFormFromAdmin(
    adminSettings({ p2pDisabled: true, defaultUncachedPolicy: "p2p", debridCacheLimitBytes: 2 * 1024 ** 3 }),
  );
  assert.equal(form.nyaaUrl, "https://mirror.example.test");
  assert.equal(form.defaultUncachedPolicy, "debrid");
  assert.equal(form.storageLimitGiB, "1.5");
  assert.equal(form.debridCacheLimitGiB, "2.0");
  assert.equal(form.p2pSeedRatio, "0.5");
  assert.equal(form.p2pSeedMaxHours, "2");
  assert.equal(form.p2pMaxUploadKiB, "128");
  assert.equal(form.p2pMaxDownloadKiB, "0");
  assert.equal(form.deleteUncachedProbe, false);
  assert.equal(form.hideUncachedTorrents, true);

  const fallback = settingsFormFromAdmin(
    adminSettings({ deleteUncachedProbe: undefined, dedupReleases: undefined as unknown as boolean }),
  );
  assert.equal(fallback.deleteUncachedProbe, true);
  assert.equal(fallback.dedupReleases, true);
});

test("settingsFormPatch encodes exact bytes/rates and supports setup field subsets", () => {
  const full = settingsFormPatch({
    ...DEFAULT_SETTINGS_FORM,
    nyaaUrl: "  https://mirror.example.test/  ",
    defaultUncachedPolicy: "debrid",
    defaultSort: "id",
    defaultCategory: "3_3",
    storageLimitGiB: "1.5",
    debridCacheLimitGiB: "0.1",
    p2pSeedRatio: "0.5",
    p2pSeedMaxHours: "2",
    p2pMaxUploadKiB: "128",
    p2pMaxDownloadKiB: "64",
    cacheBypass: true,
    hideUncachedTorrents: false,
    dedupReleases: false,
    hideChapters: false,
    deleteUncachedProbe: false,
    seriesAdminMode: "admin",
  });
  assert.deepEqual(full, {
    nyaaUrl: "https://mirror.example.test/",
    defaultUncachedPolicy: "debrid",
    defaultSort: "id",
    defaultCategory: "3_3",
    storageLimitBytes: Math.round(1.5 * 1024 ** 3),
    debridCacheLimitBytes: Math.round(0.1 * 1024 ** 3),
    p2pSeedRatio: 0.5,
    p2pSeedMaxDurationSec: 7200,
    p2pMaxUploadBps: 128 * 1024,
    p2pMaxDownloadBps: 64 * 1024,
    cacheBypass: true,
    hideUncachedTorrents: false,
    dedupReleases: false,
    hideChapters: false,
    deleteUncachedProbe: false,
    seriesAdminMode: "admin",
  });

  const setup = settingsFormPatch(
    {
      ...DEFAULT_SETTINGS_FORM,
      nyaaUrl: " https://mirror.example.test ",
      defaultCategory: "3_2",
      storageLimitGiB: "2",
      defaultUncachedPolicy: "hide",
      deleteUncachedProbe: false,
    },
    {
      fields: [
        "nyaaUrl",
        "defaultCategory",
        "storageLimitBytes",
        "defaultUncachedPolicy",
        "deleteUncachedProbe",
      ],
      setupCompleted: true,
    },
  );
  assert.deepEqual(setup, {
    nyaaUrl: "https://mirror.example.test",
    defaultCategory: "3_2",
    storageLimitBytes: 2 * 1024 ** 3,
    defaultUncachedPolicy: "hide",
    deleteUncachedProbe: false,
    setupCompleted: true,
  });
});

test("uncachedPolicyOptions hides p2p when P2P is disabled", () => {
  assert.deepEqual(
    uncachedPolicyOptions(true).map((o) => o.value),
    ["debrid", "hide"],
  );
  assert.deepEqual(
    uncachedPolicyOptions(false).map((o) => o.value),
    ["p2p", "debrid", "hide"],
  );
});

test("hideUncachedControlState enforces the toggle only under the hide policy", () => {
  assert.deepEqual(hideUncachedControlState("p2p", false), {
    checked: false,
    disabled: false,
  });
  assert.deepEqual(hideUncachedControlState("debrid", true), {
    checked: true,
    disabled: false,
  });
  assert.deepEqual(hideUncachedControlState("hide", false), {
    checked: true,
    disabled: true,
  });
});

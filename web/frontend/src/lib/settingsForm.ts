// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { AdminSettings, AdminSettingsPatch } from "../types/api";
import { UNCACHED_POLICY_OPTIONS } from "./settingsCopy.ts";

const BYTES_PER_GIB = 1024 * 1024 * 1024;
const BYTES_PER_KIB = 1024;

export interface SettingsFormState {
  nyaaUrl: string;
  defaultUncachedPolicy: string;
  defaultSort: string;
  defaultCategory: string;
  storageLimitGiB: string;
  debridCacheLimitGiB: string;
  p2pSeedRatio: string;
  p2pSeedMaxHours: string;
  p2pMaxUploadKiB: string;
  p2pMaxDownloadKiB: string;
  cacheBypass: boolean;
  hideUncachedTorrents: boolean;
  dedupReleases: boolean;
  hideChapters: boolean;
  deleteUncachedProbe: boolean;
  seriesAdminMode: string;
}

export type SettingsPatchField = Exclude<
  keyof AdminSettingsPatch,
  "setupCompleted" | "logLevel" | "logFormat"
>;

export const DEFAULT_SETTINGS_FORM: SettingsFormState = {
  nyaaUrl: "",
  defaultUncachedPolicy: "p2p",
  defaultSort: "seeders",
  defaultCategory: "3_1",
  storageLimitGiB: "0.0",
  debridCacheLimitGiB: "5.0",
  p2pSeedRatio: "1",
  p2pSeedMaxHours: "0",
  p2pMaxUploadKiB: "0",
  p2pMaxDownloadKiB: "0",
  cacheBypass: false,
  hideUncachedTorrents: true,
  dedupReleases: true,
  hideChapters: true,
  deleteUncachedProbe: true,
  seriesAdminMode: "show",
};

function uncachedPolicyValue(
  p2pDisabled: boolean | undefined,
  current: string | undefined,
): string {
  if (p2pDisabled && (!current || current === "p2p")) return "debrid";
  return current || "p2p";
}

export function uncachedPolicyOptions(p2pDisabled: boolean) {
  return p2pDisabled
    ? UNCACHED_POLICY_OPTIONS.filter((opt) => opt.value !== "p2p")
    : UNCACHED_POLICY_OPTIONS;
}

// Hide Uncached already hides all uncached releases; show the toggle as enforced
// without overwriting the stored preference.
export function hideUncachedControlState(
  defaultUncachedPolicy: string,
  hideUncachedTorrents: boolean,
): { checked: boolean; disabled: boolean } {
  const enforced = defaultUncachedPolicy === "hide";
  return { checked: enforced || hideUncachedTorrents, disabled: enforced };
}

function formatGiB(bytes: number | undefined): string {
  return ((bytes || 0) / BYTES_PER_GIB).toFixed(1);
}

export function settingsFormFromAdmin(s: AdminSettings): SettingsFormState {
  return {
    nyaaUrl: s.nyaaUrl || "",
    defaultUncachedPolicy: uncachedPolicyValue(s.p2pDisabled, s.defaultUncachedPolicy),
    defaultSort: s.defaultSort || "seeders",
    defaultCategory: s.defaultCategory || "3_1",
    storageLimitGiB: formatGiB(s.storageLimitBytes),
    debridCacheLimitGiB: formatGiB(s.debridCacheLimitBytes),
    p2pSeedRatio: String(s.p2pSeedRatio ?? 1),
    p2pSeedMaxHours: String(Math.round((s.p2pSeedMaxDurationSec || 0) / 3600)),
    p2pMaxUploadKiB: String(Math.round((s.p2pMaxUploadBps || 0) / BYTES_PER_KIB)),
    p2pMaxDownloadKiB: String(Math.round((s.p2pMaxDownloadBps || 0) / BYTES_PER_KIB)),
    cacheBypass: Boolean(s.cacheBypass),
    hideUncachedTorrents: s.hideUncachedTorrents ?? true,
    dedupReleases: s.dedupReleases ?? true,
    hideChapters: s.hideChapters ?? true,
    deleteUncachedProbe: s.deleteUncachedProbe ?? true,
    seriesAdminMode: s.seriesAdminMode || "show",
  };
}

function nonNegativeNumber(raw: string): number {
  const n = Number(raw || 0);
  return Number.isFinite(n) && n > 0 ? n : 0;
}

export function settingsFormPatch(
  form: SettingsFormState,
  options: { fields?: readonly SettingsPatchField[]; setupCompleted?: boolean } = {},
): AdminSettingsPatch {
  const full: Record<SettingsPatchField, string | number | boolean> = {
    nyaaUrl: form.nyaaUrl.trim(),
    defaultUncachedPolicy: form.defaultUncachedPolicy,
    defaultSort: form.defaultSort,
    defaultCategory: form.defaultCategory,
    storageLimitBytes: Math.round(nonNegativeNumber(form.storageLimitGiB) * BYTES_PER_GIB),
    debridCacheLimitBytes: Math.round(nonNegativeNumber(form.debridCacheLimitGiB) * BYTES_PER_GIB),
    p2pSeedRatio: nonNegativeNumber(form.p2pSeedRatio),
    p2pSeedMaxDurationSec: Math.round(nonNegativeNumber(form.p2pSeedMaxHours) * 3600),
    p2pMaxUploadBps: Math.round(nonNegativeNumber(form.p2pMaxUploadKiB) * BYTES_PER_KIB),
    p2pMaxDownloadBps: Math.round(nonNegativeNumber(form.p2pMaxDownloadKiB) * BYTES_PER_KIB),
    cacheBypass: form.cacheBypass,
    hideUncachedTorrents: form.hideUncachedTorrents,
    dedupReleases: form.dedupReleases,
    hideChapters: form.hideChapters,
    deleteUncachedProbe: form.deleteUncachedProbe,
    seriesAdminMode: form.seriesAdminMode,
  };
  const fields = options.fields ?? (Object.keys(full) as SettingsPatchField[]);
  const patch: AdminSettingsPatch = {};
  for (const field of fields) {
    (patch as Record<string, unknown>)[field] = full[field];
  }
  if (options.setupCompleted !== undefined) {
    patch.setupCompleted = options.setupCompleted;
  }
  return patch;
}

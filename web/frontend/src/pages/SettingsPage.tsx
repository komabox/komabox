// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { Copy, ExternalLink, Save, Sparkles } from "lucide-react";
import { IndexerUrlField } from "../components/IndexerUrlField";
import { ServerUrlRow } from "../components/ServerUrlRow";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { copyToClipboard } from "../lib/clipboard";
import { formatRepoLabel, getRepoDirectAdd } from "../lib/repos";
import {
  CATEGORY_OPTIONS,
  SETTINGS_COPY,
  UNCACHED_POLICY_DESCRIPTIONS,
  UNCACHED_POLICY_OPTIONS,
} from "../lib/settingsCopy";
import type { AdminSettings } from "../types/api";

interface FormState {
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
  seriesAdminMode: string;
}

function buildFormState(s: AdminSettings): FormState {
  const defaultPolicy =
    s.p2pDisabled && (!s.defaultUncachedPolicy || s.defaultUncachedPolicy === "p2p")
      ? "debrid"
      : s.defaultUncachedPolicy || "p2p";
  return {
    nyaaUrl: s.nyaaUrl || "",
    defaultUncachedPolicy: defaultPolicy,
    defaultSort: s.defaultSort || "seeders",
    defaultCategory: s.defaultCategory || "3_1",
    storageLimitGiB: ((s.storageLimitBytes || 0) / (1024 * 1024 * 1024)).toFixed(1),
    debridCacheLimitGiB: ((s.debridCacheLimitBytes || 0) / (1024 * 1024 * 1024)).toFixed(1),
    p2pSeedRatio: String(s.p2pSeedRatio ?? 1),
    p2pSeedMaxHours: String(Math.round((s.p2pSeedMaxDurationSec || 0) / 3600)),
    p2pMaxUploadKiB: String(Math.round((s.p2pMaxUploadBps || 0) / 1024)),
    p2pMaxDownloadKiB: String(Math.round((s.p2pMaxDownloadBps || 0) / 1024)),
    cacheBypass: Boolean(s.cacheBypass),
    hideUncachedTorrents: s.hideUncachedTorrents ?? true,
    dedupReleases: s.dedupReleases ?? true,
    hideChapters: s.hideChapters ?? true,
    seriesAdminMode: s.seriesAdminMode || "show",
  };
}

export function SettingsPage() {
  const { overview, refreshOverview, notify } = useApp();
  useDocumentTitle("Settings & Extensions", "Komabox Admin");
  const [meta, setMeta] = useState<AdminSettings | null>(null);
  const [initialForm, setInitialForm] = useState<FormState | null>(null);
  const [form, setForm] = useState<FormState>({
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
    seriesAdminMode: "show",
  });
  const [saving, setSaving] = useState(false);

  const p2pDisabled = Boolean(meta?.p2pDisabled);
  const policyOptions = useMemo(
    () =>
      p2pDisabled
        ? UNCACHED_POLICY_OPTIONS.filter((opt) => opt.value !== "p2p")
        : UNCACHED_POLICY_OPTIONS,
    [p2pDisabled],
  );

  const hasUnsavedChanges = useMemo(() => {
    if (!initialForm) return false;
    return (Object.keys(initialForm) as Array<keyof FormState>).some(
      (key) => form[key] !== initialForm[key],
    );
  }, [form, initialForm]);

  const loadSettings = useCallback(async () => {
    try {
      const s = await apiJSON<AdminSettings>("/admin/api/settings");
      const nextForm = buildFormState(s);
      setMeta(s);
      setForm(nextForm);
      setInitialForm(nextForm);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to load settings", "error");
    }
  }, [notify]);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    try {
      const payload: Record<string, unknown> = {
        nyaaUrl: form.nyaaUrl.trim(),
        defaultUncachedPolicy: form.defaultUncachedPolicy,
        defaultSort: form.defaultSort,
        defaultCategory: form.defaultCategory,
        storageLimitBytes: Math.round(Number(form.storageLimitGiB || 0) * 1024 * 1024 * 1024),
        debridCacheLimitBytes: Math.round(
          Number(form.debridCacheLimitGiB || 0) * 1024 * 1024 * 1024,
        ),
        p2pSeedRatio: Number(form.p2pSeedRatio || 0),
        p2pSeedMaxDurationSec: Math.round(Number(form.p2pSeedMaxHours || 0) * 3600),
        p2pMaxUploadBps: Math.round(Number(form.p2pMaxUploadKiB || 0) * 1024),
        p2pMaxDownloadBps: Math.round(Number(form.p2pMaxDownloadKiB || 0) * 1024),
        cacheBypass: form.cacheBypass,
        hideUncachedTorrents: form.hideUncachedTorrents,
        dedupReleases: form.dedupReleases,
        hideChapters: form.hideChapters,
        seriesAdminMode: form.seriesAdminMode,
      };

      await apiJSON("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify(payload),
      });
      notify("Settings saved & hot-reloaded", "success");
      await Promise.all([loadSettings(), refreshOverview()]);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save settings", "error");
    } finally {
      setSaving(false);
    }
  };

  const repos = overview?.repos || {};

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Settings &amp; Extensions</h2>
          <p className="text-xs text-neutral-400">
            Client repository URLs and hot-reloaded SQLite runtime configuration
          </p>
        </div>
        <Link
          to="/admin/setup"
          className="ml-auto inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500"
        >
          <Sparkles className="h-3.5 w-3.5 text-brand-400" />
          Setup Wizard
        </Link>
      </div>

      {/* Extension Repositories */}
      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-3">
        <h3 className="text-sm font-semibold text-neutral-100">Extension Repositories</h3>
        {overview?.serverUrl && (
          <ServerUrlRow url={overview.serverUrl} notify={notify} />
        )}
        <div className="space-y-2">
          {Object.entries(repos).map(([name, url]) => {
            const label = formatRepoLabel(name);
            const directAdd = getRepoDirectAdd(name, url);
            return (
              <div
                key={name}
                className="flex flex-col gap-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3 sm:flex-row sm:items-center sm:justify-between"
              >
                <div className="min-w-0 flex-1">
                  <div className="text-xs font-bold text-neutral-100">{label}</div>
                  <div className="break-all text-xs text-neutral-400">{url}</div>
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                  {directAdd && (
                    <a
                      href={directAdd.href}
                      className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs font-medium ${directAdd.className}`}
                    >
                      <ExternalLink className="h-3 w-3" /> {directAdd.label}
                    </a>
                  )}
                  <button
                    type="button"
                    onClick={async () => {
                      const ok = await copyToClipboard(url);
                      notify(
                        ok ? `Copied ${label} repo URL` : "Failed to copy to clipboard",
                        ok ? "success" : "error",
                      );
                    }}
                    className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
                  >
                    <Copy className="h-3 w-3" /> Copy
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Runtime Configuration */}
      <form
        onSubmit={handleSave}
        className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-5"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-neutral-100">Runtime Configuration</h3>
          <div className="flex items-center gap-2.5">
            {hasUnsavedChanges && (
              <span
                role="status"
                className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/30 bg-amber-500/15 px-2.5 py-0.5 text-xs font-medium text-amber-300"
              >
                <span className="h-1.5 w-1.5 rounded-full bg-amber-400" />
                Unsaved
              </span>
            )}
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
            >
              <Save className="h-3.5 w-3.5" />
              {saving ? "Saving..." : "Save Settings"}
            </button>
          </div>
        </div>

        {/* Indexer & Browse */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              Indexer &amp; Browse
            </h4>
            <p className="text-[11px] text-neutral-500">
              Upstream mirror and default catalog ordering
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <IndexerUrlField
              value={form.nyaaUrl}
              onChange={(nyaaUrl) => setForm({ ...form, nyaaUrl })}
              compact
            />

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Default Sort
              <select
                value={form.defaultSort}
                onChange={(e) => setForm({ ...form, defaultSort: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="seeders">Popular (Seeders)</option>
                <option value="id">Latest</option>
                <option value="leechers">Active (Leechers)</option>
                <option value="downloads">Most Completed</option>
              </select>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              {SETTINGS_COPY.defaultCategory.label}
              <select
                value={form.defaultCategory}
                onChange={(e) => setForm({ ...form, defaultCategory: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                {CATEGORY_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
              <span className="text-[11px] text-neutral-500">
                {SETTINGS_COPY.defaultCategory.description}
              </span>
            </label>
          </div>
        </section>

        {/* Streaming & Client Filtering */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              {SETTINGS_COPY.streamingSection.title}
            </h4>
            <p className="text-[11px] text-neutral-500">
              {SETTINGS_COPY.streamingSection.description}
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              {SETTINGS_COPY.defaultUncachedPolicy.label}
              <select
                value={form.defaultUncachedPolicy}
                onChange={(e) => setForm({ ...form, defaultUncachedPolicy: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                {policyOptions.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
              <span className="text-[11px] text-neutral-500">
                {UNCACHED_POLICY_DESCRIPTIONS[form.defaultUncachedPolicy] ??
                  UNCACHED_POLICY_DESCRIPTIONS[p2pDisabled ? "debrid" : "p2p"]}
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              {SETTINGS_COPY.hideUncachedTorrents.label}
              <span className="flex items-center justify-between rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100">
                <span>
                  {form.hideUncachedTorrents
                    ? "Hidden from client apps"
                    : "Shown in client apps"}
                </span>
                <input
                  type="checkbox"
                  checked={form.hideUncachedTorrents}
                  onChange={(e) => setForm({ ...form, hideUncachedTorrents: e.target.checked })}
                  className="h-4 w-4 rounded border-neutral-600 bg-neutral-900 text-brand-500"
                />
              </span>
              <span className="text-[11px] text-neutral-500">
                {SETTINGS_COPY.hideUncachedTorrents.description}
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              {SETTINGS_COPY.dedupReleases.label}
              <span className="flex items-center justify-between rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100">
                <span>
                  {form.dedupReleases
                    ? "Best release only"
                    : "Show all duplicate releases"}
                </span>
                <input
                  type="checkbox"
                  checked={form.dedupReleases}
                  onChange={(e) => setForm({ ...form, dedupReleases: e.target.checked })}
                  className="h-4 w-4 rounded border-neutral-600 bg-neutral-900 text-brand-500"
                />
              </span>
              <span className="text-[11px] text-neutral-500">
                {SETTINGS_COPY.dedupReleases.description}
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              {SETTINGS_COPY.hideChapters.label}
              <span className="flex items-center justify-between rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100">
                <span>
                  {form.hideChapters
                    ? "Hidden from client apps"
                    : "Shown in client apps"}
                </span>
                <input
                  type="checkbox"
                  checked={form.hideChapters}
                  onChange={(e) => setForm({ ...form, hideChapters: e.target.checked })}
                  className="h-4 w-4 rounded border-neutral-600 bg-neutral-900 text-brand-500"
                />
              </span>
              <span className="text-[11px] text-neutral-500">
                {SETTINGS_COPY.hideChapters.description}
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Series Page Admin Link
              <select
                value={form.seriesAdminMode}
                onChange={(e) => setForm({ ...form, seriesAdminMode: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="show">Show button (default)</option>
                <option value="admin">Always open in admin view</option>
                <option value="hide">Hide button</option>
              </select>
              <span className="text-[11px] text-neutral-500">
                Controls whether opening a series from a reader app redirects directly to the Admin UI, shows an &ldquo;Admin View&rdquo; button, or hides it.
              </span>
            </label>
          </div>
        </section>

        {/* Storage & Cache */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              Storage &amp; Cache
            </h4>
            <p className="text-[11px] text-neutral-500">
              Disk eviction budgets and query cache controls
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              {SETTINGS_COPY.storageLimit.label}
              <input
                type="number"
                step="0.5"
                min="0"
                value={form.storageLimitGiB}
                onChange={(e) => setForm({ ...form, storageLimitGiB: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
              <span className="text-[11px] text-neutral-500">
                {SETTINGS_COPY.storageLimit.description}
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Debrid Cache Limit (GiB, 0 = unlimited)
              <input
                type="number"
                step="0.5"
                min="0"
                value={form.debridCacheLimitGiB}
                onChange={(e) => setForm({ ...form, debridCacheLimitGiB: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
              <span className="text-[11px] text-neutral-500">
                For .cbr and .rar downloads under data/debrid (.cbz/.zip stream in memory); re-downloadable.
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Cache Bypass Mode (Testing)
              <span className="flex items-center justify-between rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100">
                <span>{form.cacheBypass ? "Bypassing query/metadata caches" : "Caches enabled"}</span>
                <input
                  type="checkbox"
                  checked={form.cacheBypass}
                  onChange={(e) => setForm({ ...form, cacheBypass: e.target.checked })}
                  className="h-4 w-4 rounded border-neutral-600 bg-neutral-900 text-brand-500"
                />
              </span>
            </label>
          </div>
        </section>

        {/* P2P & Seeding */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              P2P &amp; Seeding
            </h4>
            <p className="text-[11px] text-neutral-500">
              Global BitTorrent seeding limits and bandwidth caps
            </p>
          </div>
          {p2pDisabled ? (
            <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 px-3.5 py-2.5 text-xs text-neutral-400">
              P2P BitTorrent networking is disabled via{" "}
              <code className="text-neutral-200">KOMABOX_P2P_DISABLED=true</code>. Local library
              files and Debrid streaming remain active.
            </div>
          ) : (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Seed Ratio (0 = unlimited)
                <input
                  type="number"
                  step="0.1"
                  min="0"
                  value={form.p2pSeedRatio}
                  onChange={(e) => setForm({ ...form, p2pSeedRatio: e.target.value })}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>

              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Max Seed Hours (0 = unlimited)
                <input
                  type="number"
                  step="1"
                  min="0"
                  value={form.p2pSeedMaxHours}
                  onChange={(e) => setForm({ ...form, p2pSeedMaxHours: e.target.value })}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>

              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Max Upload Rate (KiB/s, 0 = unlimited)
                <input
                  type="number"
                  step="64"
                  min="0"
                  value={form.p2pMaxUploadKiB}
                  onChange={(e) => setForm({ ...form, p2pMaxUploadKiB: e.target.value })}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>

              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Max Download Rate (KiB/s, 0 = unlimited)
                <input
                  type="number"
                  step="64"
                  min="0"
                  value={form.p2pMaxDownloadKiB}
                  onChange={(e) => setForm({ ...form, p2pMaxDownloadKiB: e.target.value })}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>
            </div>
          )}
        </section>

        {/* Authentication */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              Authentication
            </h4>
            <p className="text-[11px] text-neutral-500">
              Read-only status configured via environment variables
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="flex flex-col gap-1 text-xs text-neutral-400">
              Admin Key (KOMABOX_ADMIN_KEY)
              <div className="flex items-center justify-between rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-sm">
                <span className={meta?.hasAdminKey ? "text-emerald-300" : "text-neutral-400"}>
                  {meta?.hasAdminKey ? "Enabled via environment" : "Not set (admin API disabled)"}
                </span>
                <span className="text-[11px] text-neutral-500">Set in .env</span>
              </div>
            </div>

            <div className="flex flex-col gap-1 text-xs text-neutral-400">
              Client Access Token (KOMABOX_ACCESS_TOKEN)
              <div className="flex items-center justify-between rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-sm">
                <span className={meta?.hasApiToken ? "text-emerald-300" : "text-neutral-400"}>
                  {meta?.hasApiToken ? "Enabled via environment" : "Not set (open access)"}
                </span>
                <span className="text-[11px] text-neutral-500">Set in .env</span>
              </div>
            </div>
          </div>
        </section>
      </form>
    </div>
  );
}

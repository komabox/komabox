// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Copy, ExternalLink, Save } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { copyToClipboard } from "../lib/clipboard";
import { formatRepoLabel, getRepoDirectAdd } from "../lib/repos";
import type { AdminSettings } from "../types/api";

interface FormState {
  nyaaUrl: string;
  defaultUncachedPolicy: string;
  defaultBrowseOrder: string;
  defaultCategory: string;
  storageLimitGiB: string;
  debridCacheLimitGiB: string;
  p2pSeedRatio: string;
  p2pSeedMaxHours: string;
  p2pMaxUploadKiB: string;
  p2pMaxDownloadKiB: string;
  cacheBypass: boolean;
  hideUncachedTorrents: boolean;
  dedupVolumes: boolean;
  hideChapters: boolean;
  logLevel: string;
  logFormat: string;
}

function buildFormState(s: AdminSettings): FormState {
  return {
    nyaaUrl: s.nyaaUrl || "",
    defaultUncachedPolicy: s.defaultUncachedPolicy || "p2p",
    defaultBrowseOrder: s.defaultBrowseOrder || "seeders",
    defaultCategory: s.defaultCategory || "3_1",
    storageLimitGiB: ((s.storageLimitBytes || 0) / (1024 * 1024 * 1024)).toFixed(1),
    debridCacheLimitGiB: ((s.debridCacheLimitBytes || 0) / (1024 * 1024 * 1024)).toFixed(1),
    p2pSeedRatio: String(s.p2pSeedRatio ?? 1),
    p2pSeedMaxHours: String(Math.round((s.p2pSeedMaxDurationSec || 0) / 3600)),
    p2pMaxUploadKiB: String(Math.round((s.p2pMaxUploadBps || 0) / 1024)),
    p2pMaxDownloadKiB: String(Math.round((s.p2pMaxDownloadBps || 0) / 1024)),
    cacheBypass: Boolean(s.cacheBypass),
    hideUncachedTorrents: s.hideUncachedTorrents ?? true,
    dedupVolumes: s.dedupVolumes ?? true,
    hideChapters: s.hideChapters ?? true,
    logLevel: s.logLevel || "info",
    logFormat: s.logFormat || "text",
  };
}

const UNCACHED_POLICY_DESCRIPTIONS: Record<string, string> = {
  p2p: "Streams from local storage or Debrid when cached; otherwise falls back to the embedded P2P BitTorrent engine.",
  debrid: "Queues uncached releases on the configured Debrid provider and never falls back to P2P.",
  hide: "Only shows releases already available locally or cached on Debrid, and blocks streaming uncached releases.",
};

export function SettingsPage() {
  const { overview, refreshOverview, notify } = useApp();
  const [meta, setMeta] = useState<AdminSettings | null>(null);
  const [initialForm, setInitialForm] = useState<FormState | null>(null);
  const [form, setForm] = useState<FormState>({
    nyaaUrl: "",
    defaultUncachedPolicy: "p2p",
    defaultBrowseOrder: "seeders",
    defaultCategory: "3_1",
    storageLimitGiB: "0.0",
    debridCacheLimitGiB: "5.0",
    p2pSeedRatio: "1",
    p2pSeedMaxHours: "0",
    p2pMaxUploadKiB: "0",
    p2pMaxDownloadKiB: "0",
    cacheBypass: false,
    hideUncachedTorrents: true,
    dedupVolumes: true,
    hideChapters: true,
    logLevel: "info",
    logFormat: "text",
  });
  const [saving, setSaving] = useState(false);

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
        defaultBrowseOrder: form.defaultBrowseOrder,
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
        dedupVolumes: form.dedupVolumes,
        hideChapters: form.hideChapters,
        logLevel: form.logLevel,
        logFormat: form.logFormat,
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
      <div>
        <h2 className="text-xl font-bold text-neutral-100">Settings &amp; Extensions</h2>
        <p className="text-xs text-neutral-400">
          Client repository URLs and hot-reloaded SQLite runtime configuration
        </p>
      </div>

      {/* Extension Repositories */}
      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-3">
        <h3 className="text-sm font-semibold text-neutral-100">Extension Repositories</h3>
        <div className="space-y-2">
          {Object.entries(repos).map(([name, url]) => {
            const label = formatRepoLabel(name);
            const directAdd = getRepoDirectAdd(name, url);
            return (
              <div
                key={name}
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3"
              >
                <div className="min-w-0">
                  <div className="text-xs font-bold text-neutral-100">{label}</div>
                  <div className="break-all text-xs text-neutral-400">{url}</div>
                </div>
                <div className="flex flex-wrap items-center gap-1.5">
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
                    <Copy className="h-3 w-3" /> Copy URL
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
            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Indexer Mirror URL
              <input
                type="text"
                value={form.nyaaUrl}
                onChange={(e) => setForm({ ...form, nyaaUrl: e.target.value })}
                placeholder="https://your-indexer.example"
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Home
              <select
                value={form.defaultBrowseOrder}
                onChange={(e) => setForm({ ...form, defaultBrowseOrder: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="seeders">Popular First (Seeders)</option>
                <option value="latest">Latest First</option>
              </select>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Default Category
              <select
                value={form.defaultCategory}
                onChange={(e) => setForm({ ...form, defaultCategory: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="3_1">English</option>
                <option value="3_0">All Literature</option>
                <option value="3_2">Non-English</option>
                <option value="3_3">Raw</option>
              </select>
            </label>
          </div>
        </section>

        {/* Streaming & Client Filtering */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              Streaming &amp; Client Filtering
            </h4>
            <p className="text-[11px] text-neutral-500">
              Uncached fallback behavior and release visibility for client extensions
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Default Uncached Policy
              <select
                value={form.defaultUncachedPolicy}
                onChange={(e) => setForm({ ...form, defaultUncachedPolicy: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="p2p">P2P Fallback</option>
                <option value="debrid">Debrid-Only</option>
                <option value="hide">Hide Uncached</option>
              </select>
              <span className="text-[11px] text-neutral-500">
                {UNCACHED_POLICY_DESCRIPTIONS[form.defaultUncachedPolicy] ??
                  UNCACHED_POLICY_DESCRIPTIONS.p2p}
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Hide Uncached Torrents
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
                Only hides uncached torrents with 0 seeds in client apps; still shown in Admin/Web UI.
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Deduplicate Volumes
              <span className="flex items-center justify-between rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100">
                <span>
                  {form.dedupVolumes
                    ? "Highest-seeded volume only"
                    : "Show all duplicate volumes"}
                </span>
                <input
                  type="checkbox"
                  checked={form.dedupVolumes}
                  onChange={(e) => setForm({ ...form, dedupVolumes: e.target.checked })}
                  className="h-4 w-4 rounded border-neutral-600 bg-neutral-900 text-brand-500"
                />
              </span>
              <span className="text-[11px] text-neutral-500">
                When multiple torrents contain the same volume, only show the one with the highest seeds. Ignored for Indexer Fallback entries.
              </span>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Hide Chapters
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
                Only hides individual chapter releases in client apps; still shown in Admin/Web UI and Indexer Fallback entries.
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
              Storage Limit (GiB, 0 = unlimited)
              <input
                type="number"
                step="0.5"
                min="0"
                value={form.storageLimitGiB}
                onChange={(e) => setForm({ ...form, storageLimitGiB: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
              <span className="text-[11px] text-neutral-500">
                Counts unpinned torrent files only; pinned torrents are never auto-deleted.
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
        </section>

        {/* Logging */}
        <section className="space-y-3 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              Logging
            </h4>
            <p className="text-[11px] text-neutral-500">
              Runtime log verbosity, console output format, and dashboard log viewer policy
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Log Level
              <select
                value={form.logLevel}
                onChange={(e) => setForm({ ...form, logLevel: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="trace">Trace (most verbose)</option>
                <option value="debug">Debug</option>
                <option value="info">Info (default)</option>
                <option value="warn">Warn</option>
                <option value="error">Error</option>
                <option value="fatal">Fatal</option>
                <option value="silent">Silent</option>
              </select>
            </label>

            <label className="flex flex-col gap-1 text-xs text-neutral-400">
              Console Format
              <select
                value={form.logFormat}
                onChange={(e) => setForm({ ...form, logFormat: e.target.value })}
                className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
              >
                <option value="text">Text (human-readable)</option>
                <option value="json">JSON (structured)</option>
              </select>
            </label>

            <div className="flex flex-col gap-1 text-xs text-neutral-400">
              Secret Redaction (KOMABOX_LOG_SENSITIVE_INFO)
              <div className="flex items-center justify-between rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-sm">
                <span className={meta?.logSensitiveInfo ? "text-amber-300" : "text-emerald-300"}>
                  {meta?.logSensitiveInfo ? "Disabled (unredacted)" : "Active (redacted)"}
                </span>
                <span className="text-[11px] text-neutral-500">Set in .env</span>
              </div>
            </div>

            <div className="flex flex-col gap-1 text-xs text-neutral-400">
              Log Viewer Retention (KOMABOX_LOG_VIEWER_MAX_MB)
              <div className="flex items-center justify-between rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-sm">
                <span className={(meta?.logViewerMaxMb ?? 20) > 0 ? "text-neutral-200" : "text-neutral-400"}>
                  {(meta?.logViewerMaxMb ?? 20) > 0 ? `${meta?.logViewerMaxMb ?? 20} MiB rolling` : "Disabled"}
                </span>
                <span className="text-[11px] text-neutral-500">Set in .env</span>
              </div>
            </div>
          </div>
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
                  {meta?.hasAdminKey ? "Enabled via environment" : "Not set (falls back to access token)"}
                </span>
                <span className="text-[11px] text-neutral-500">Set in .env</span>
              </div>
            </div>

            <div className="flex flex-col gap-1 text-xs text-neutral-400">
              Client Access Token (KOMABOX_ACCESS_TOKEN)
              <div className="flex items-center justify-between rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-sm">
                <span className={meta?.hasApiToken ? "text-emerald-300" : "text-neutral-400"}>
                  {meta?.hasApiToken ? "Enabled via environment" : "Disabled (open access)"}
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

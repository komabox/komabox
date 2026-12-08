// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { RefreshCw, Trash2 } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { fmtBytes } from "../lib/format";

export function StoragePage() {
  const { overview, refreshOverview, notify, confirm } = useApp();
  const [scanning, setScanning] = useState(false);
  const [purgingScope, setPurgingScope] = useState<string | null>(null);

  const st = overview?.stats;
  const storage = overview?.storage;
  const limit = overview?.storageLimitBytes || 0;
  const used = storage?.unpinnedBytes || 0;
  const unlimited = limit <= 0;
  const pct = unlimited ? 0 : Math.min(100, Math.round((used / limit) * 100));

  const rescanStorage = async () => {
    setScanning(true);
    try {
      const res = await apiJSON<{
        scannedTorrents: number;
        adoptedEntries: number;
        prunedEntries: number;
      }>("/admin/api/storage/scan", { method: "POST" });
      notify(
        `Scanned ${res.scannedTorrents} .torrent files, adopted ${res.adoptedEntries}, pruned ${res.prunedEntries}`,
        "success",
      );
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Scan failed", "error");
    } finally {
      setScanning(false);
    }
  };

  const purgeScope = async (scope: string, label: string, danger: boolean) => {
    const ok = await confirm({
      title: "Confirm Cache Purge",
      message: danger
        ? `Are you sure you want to run "${label}"? Unpinned torrents or cached entries will be evicted (pinned torrents are never touched).`
        : `Are you sure you want to run "${label}"? Cached entries will be cleared and rebuilt on demand.`,
      confirmLabel: "Purge",
      danger,
    });
    if (!ok) return;

    setPurgingScope(scope);
    try {
      await apiJSON("/admin/api/cache/purge", {
        method: "POST",
        body: JSON.stringify({ scope }),
      });
      notify(`Purged ${label}`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Purge failed", "error");
    } finally {
      setPurgingScope(null);
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-xl font-bold text-slate-100">Storage &amp; Cache</h2>
        <p className="text-xs text-slate-400">
          Managed torrent library, storage limit, and SQLite metadata cache statistics
        </p>
      </div>

      {/* Storage */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 space-y-3">
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-semibold text-slate-100">Torrent Library</h3>
          <button
            type="button"
            disabled={scanning}
            onClick={() => void rescanStorage()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-500 disabled:opacity-60"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
            Rescan &amp; Adopt
          </button>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Directory</div>
            <div className="mt-1 truncate text-sm font-semibold text-slate-100">
              {overview?.cacheDir || "Not configured"}
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Total Managed</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {fmtBytes(storage?.totalBytes || 0)}
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Untracked / Other</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {fmtBytes(storage?.untrackedBytes || 0)}
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Counted (Unpinned)</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {fmtBytes(used)} · {st?.p2pUnpinnedCount || 0} torrents
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Pinned (Never Evicted)</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {fmtBytes(storage?.pinnedBytes || 0)} · {st?.p2pPinnedCount || 0} torrents
            </div>
          </div>
          <div className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
            <div className="text-[11px] text-slate-400">Debrid Cache (For .cbr &amp; .rar)</div>
            <div className="mt-1 text-sm font-semibold text-slate-100">
              {fmtBytes(storage?.debridBytes || 0)} /{" "}
              {(overview?.debridCacheLimitBytes || 0) > 0
                ? fmtBytes(overview?.debridCacheLimitBytes)
                : "Unlimited"}
            </div>
          </div>
        </div>
      </div>

      {/* Storage Limit & Stats */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 space-y-4">
        <h3 className="text-sm font-semibold text-slate-100">Storage Limit &amp; Statistics</h3>

        <div>
          <div className="mb-1.5 flex items-center justify-between text-xs text-slate-300">
            <span>Counted Disk Usage (Unpinned)</span>
            <span>
              {fmtBytes(used)} / {unlimited ? "Unlimited" : fmtBytes(limit)}
              {unlimited ? "" : ` (${pct}%)`}
            </span>
          </div>
          {unlimited ? (
            <div className="rounded-lg border border-slate-800 bg-slate-950/70 px-3 py-2 text-xs text-slate-400">
              Automatic eviction is disabled. Torrents are only deleted by an explicit remove.
            </div>
          ) : (
            <div className="h-2 w-full overflow-hidden rounded-full bg-slate-950">
              <div className="h-full bg-indigo-500 transition-all" style={{ width: `${pct}%` }} />
            </div>
          )}
        </div>

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
          {[
            ["Known Indexer Torrents", st?.torrentsCount || 0],
            ["Cached .torrent Blobs", st?.metainfoCount || 0],
            ["Parsed File Entries", st?.torrentFilesCount || 0],
            ["Indexer Query Cache", st?.nyaaQueryCacheCount || 0],
            ["AniList Metadata Cache", st?.metadataCacheCount || 0],
            ["Debrid Metadata Cache", st?.debridCacheCount || 0],
          ].map(([label, value]) => (
            <div key={String(label)} className="rounded-lg border border-slate-800 bg-slate-950/70 p-3">
              <div className="text-[11px] text-slate-400">{label}</div>
              <div className="mt-1 text-base font-semibold text-slate-100">{value}</div>
            </div>
          ))}
        </div>

        <div className="flex flex-wrap gap-2 pt-1">
          {[
            { scope: "nyaa", label: "Purge Indexer Query Cache", danger: false },
            { scope: "metadata", label: "Purge AniList Cache", danger: false },
            { scope: "debrid", label: "Purge Debrid Cache", danger: false },
            { scope: "p2p_cache", label: "Evict Unpinned Torrents", danger: true },
            { scope: "all", label: "Purge All Caches", danger: true },
          ].map((btn) => (
            <button
              key={btn.scope}
              type="button"
              disabled={purgingScope !== null}
              onClick={() => void purgeScope(btn.scope, btn.label, btn.danger)}
              className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium disabled:opacity-50 ${
                btn.danger
                  ? "border-red-500/40 bg-red-500/15 text-red-300 hover:bg-red-500/25"
                  : "border-slate-700 bg-slate-800 text-slate-200 hover:border-slate-500"
              }`}
            >
              <Trash2 className="h-3.5 w-3.5" />
              {btn.label}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}

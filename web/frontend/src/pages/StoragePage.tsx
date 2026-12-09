// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Link } from "react-router-dom";
import { RefreshCw, Settings, Trash2 } from "lucide-react";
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

  const debridLimit = overview?.debridCacheLimitBytes || 0;
  const debridUsed = storage?.debridBytes || 0;
  const debridUnlimited = debridLimit <= 0;
  const debridPct = debridUnlimited
    ? 0
    : Math.min(100, Math.round((debridUsed / debridLimit) * 100));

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

  const purgeScope = async (
    scope: string,
    label: string,
    message: string,
    danger: boolean,
  ) => {
    const ok = await confirm({
      title: `Confirm ${label}`,
      message,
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
      notify(`Completed: ${label}`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Purge failed", "error");
    } finally {
      setPurgingScope(null);
    }
  };

  const pruneUnusedTorrents = async () => {
    const ok = await confirm({
      title: "Confirm Prune Unused Torrents",
      message:
        "Delete indexed torrents, cached .torrent blobs, and parsed file entries not referenced by active P2P or Debrid downloads? All downloads and title mappings are preserved.",
      confirmLabel: "Prune",
      danger: false,
    });
    if (!ok) return;

    setPurgingScope("unused_torrents");
    try {
      const res = await apiJSON<{ purged: string; pruned: number }>("/admin/api/cache/purge", {
        method: "POST",
        body: JSON.stringify({ scope: "unused_torrents" }),
      });
      const count = res.pruned || 0;
      notify(
        count === 0
          ? "No unused catalog torrents to prune"
          : `Pruned ${count} unused ${count === 1 ? "torrent" : "torrents"}`,
        "success",
      );
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Prune failed", "error");
    } finally {
      setPurgingScope(null);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Storage &amp; Cache</h2>
          <p className="text-xs text-neutral-400">
            Managed torrent library, Debrid archive cache, and SQLite catalog statistics
          </p>
        </div>
        <Link
          to="/admin/settings"
          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500"
        >
          <Settings className="h-3.5 w-3.5" />
          Configure Limits
        </Link>
      </div>

      {/* Torrent Library */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-neutral-100">Torrent Library</h3>
            <p className="text-[11px] text-neutral-400">
              Managed P2P downloads and adopted torrents; pinned entries are never auto-evicted
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={scanning}
              onClick={() => void rescanStorage()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
              Rescan &amp; Adopt
            </button>
            <button
              type="button"
              disabled={purgingScope !== null}
              onClick={() =>
                void purgeScope(
                  "p2p_cache",
                  "Evict Unpinned Torrents",
                  "Delete all unpinned torrents from the managed torrent directory? Pinned torrents are never touched.",
                  true,
                )
              }
              className="inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-500/15 px-3 py-1.5 text-xs font-medium text-red-300 hover:bg-red-500/25 disabled:opacity-50"
            >
              <Trash2 className="h-3.5 w-3.5" />
              Evict Unpinned
            </button>
          </div>
        </div>

        {/* Unpinned Storage Limit Bar */}
        <div>
          <div className="mb-1.5 flex items-center justify-between text-xs text-neutral-300">
            <span>Counted Disk Usage (Unpinned)</span>
            <span>
              {fmtBytes(used)} / {unlimited ? "Unlimited" : fmtBytes(limit)}
              {unlimited ? "" : ` (${pct}%)`}
            </span>
          </div>
          {unlimited ? (
            <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-xs text-neutral-400">
              Automatic eviction is disabled. Torrents are only deleted by an explicit remove or evict.
            </div>
          ) : (
            <div className="h-2 w-full overflow-hidden rounded-full bg-neutral-950">
              <div className="h-full bg-brand-500 transition-all" style={{ width: `${pct}%` }} />
            </div>
          )}
        </div>

        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
            <div className="text-[11px] text-neutral-400">Total Managed</div>
            <div className="mt-1 text-sm font-semibold text-neutral-100">
              {fmtBytes(storage?.totalBytes || 0)}
            </div>
          </div>
          <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
            <div className="text-[11px] text-neutral-400">Counted (Unpinned)</div>
            <div className="mt-1 text-sm font-semibold text-neutral-100">
              {fmtBytes(used)} · {st?.p2pUnpinnedCount || 0} torrents
            </div>
          </div>
          <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
            <div className="text-[11px] text-neutral-400">Pinned (Never Evicted)</div>
            <div className="mt-1 text-sm font-semibold text-neutral-100">
              {fmtBytes(storage?.pinnedBytes || 0)} · {st?.p2pPinnedCount || 0} torrents
            </div>
          </div>
          <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
            <div className="text-[11px] text-neutral-400">Untracked / Other</div>
            <div className="mt-1 text-sm font-semibold text-neutral-100">
              {fmtBytes(storage?.untrackedBytes || 0)}
            </div>
          </div>
        </div>
      </section>

      {/* Debrid Cache */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-neutral-100">Debrid Cache (.cbr / .rar)</h3>
            <p className="text-[11px] text-neutral-400">
              Local archive cache under data/debrid (.cbz/.zip stream in memory) and availability cache
            </p>
          </div>
          <button
            type="button"
            disabled={purgingScope !== null}
            onClick={() =>
              void purgeScope(
                "debrid",
                "Purge Debrid Cache",
                "Clear cached .cbr/.rar files in data/debrid and SQLite Debrid availability entries? Files will be re-downloaded on demand.",
                false,
              )
            }
            className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            <Trash2 className="h-3.5 w-3.5" />
            Purge Debrid Cache
          </button>
        </div>

        <div>
          <div className="mb-1.5 flex items-center justify-between text-xs text-neutral-300">
            <span>Disk Usage</span>
            <span>
              {fmtBytes(debridUsed)} / {debridUnlimited ? "Unlimited" : fmtBytes(debridLimit)}
              {debridUnlimited ? "" : ` (${debridPct}%)`}
            </span>
          </div>
          {debridUnlimited ? (
            <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2 text-xs text-neutral-400">
              Automatic Debrid cache eviction is disabled.
            </div>
          ) : (
            <div className="h-2 w-full overflow-hidden rounded-full bg-neutral-950">
              <div
                className="h-full bg-brand-500 transition-all"
                style={{ width: `${debridPct}%` }}
              />
            </div>
          )}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
            <div className="text-[11px] text-neutral-400">Cached Archives</div>
            <div className="mt-1 text-sm font-semibold text-neutral-100">
              {fmtBytes(debridUsed)}
            </div>
          </div>
          <div className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
            <div className="text-[11px] text-neutral-400">Availability Cache Entries</div>
            <div className="mt-1 text-sm font-semibold text-neutral-100">
              {st?.debridCacheCount || 0}
            </div>
          </div>
        </div>
      </section>

      {/* SQLite Caches & Catalog Index */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-5">
        <div>
          <h3 className="text-sm font-semibold text-neutral-100">
            SQLite Caches &amp; Catalog Index
          </h3>
          <p className="text-[11px] text-neutral-400">
            Ephemeral query/metadata caches and persistent torrent catalog index
          </p>
        </div>

        {/* Ephemeral Caches */}
        <div className="space-y-2.5 border-t border-neutral-800/80 pt-4">
          <div>
            <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
              Ephemeral Caches
            </h4>
            <p className="text-[11px] text-neutral-500">
              Cleared on purge and rebuilt automatically on demand
            </p>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="flex items-center justify-between gap-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
              <div>
                <div className="text-[11px] text-neutral-400">Indexer Query Cache</div>
                <div className="mt-1 text-base font-semibold text-neutral-100">
                  {st?.nyaaQueryCacheCount || 0}
                </div>
              </div>
              <button
                type="button"
                disabled={purgingScope !== null}
                onClick={() =>
                  void purgeScope(
                    "nyaa",
                    "Purge Indexer Query Cache",
                    "Clear cached indexer search/browse queries and series discovery entries?",
                    false,
                  )
                }
                className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
              >
                <Trash2 className="h-3 w-3" />
                Purge
              </button>
            </div>

            <div className="flex items-center justify-between gap-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
              <div>
                <div className="text-[11px] text-neutral-400">AniList Metadata Cache</div>
                <div className="mt-1 text-base font-semibold text-neutral-100">
                  {st?.metadataCacheCount || 0}
                </div>
              </div>
              <button
                type="button"
                disabled={purgingScope !== null}
                onClick={() =>
                  void purgeScope(
                    "metadata",
                    "Purge AniList Cache",
                    "Clear cached AniList metadata and unmatched auto-mappings? Manual title mappings are preserved.",
                    false,
                  )
                }
                className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
              >
                <Trash2 className="h-3 w-3" />
                Purge
              </button>
            </div>
          </div>
        </div>

        {/* Persistent Catalog Index */}
        <div className="space-y-2.5 border-t border-neutral-800/80 pt-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h4 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
                Persistent Catalog Index
              </h4>
              <p className="text-[11px] text-neutral-500">
                Stored torrent metadata and mappings (not cleared by cache purge)
              </p>
            </div>
            <button
              type="button"
              disabled={purgingScope !== null}
              onClick={() => void pruneUnusedTorrents()}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
            >
              <Trash2 className="h-3 w-3" />
              Prune Unused Torrents
            </button>
          </div>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            {[
              ["Known Indexer Torrents", st?.torrentsCount || 0],
              ["Cached .torrent Blobs", st?.metainfoCount || 0],
              ["Parsed File Entries", st?.torrentFilesCount || 0],
              ["Title Mappings", st?.titleMappingsCount || 0],
            ].map(([label, value]) => (
              <div
                key={String(label)}
                className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3"
              >
                <div className="text-[11px] text-neutral-400">{label}</div>
                <div className="mt-1 text-base font-semibold text-neutral-100">{value}</div>
              </div>
            ))}
          </div>
        </div>
      </section>
    </div>
  );
}

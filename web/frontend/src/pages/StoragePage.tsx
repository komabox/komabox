// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Link } from "react-router-dom";
import { RefreshCw, Search, Settings, Trash2 } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtBytes } from "../lib/format";
import type { StorageAnalysis, StorageCleanupResult, StorageIssue, StorageIssueKind } from "../types/api";

const issueKindLabel: Record<StorageIssueKind, string> = {
  incomplete: "Incomplete",
  unreadable: "Unreadable",
  missing: "Missing",
  size_mismatch: "Size mismatch",
};

const issueKindClass: Record<StorageIssueKind, string> = {
  incomplete: "border-amber-500/40 bg-amber-500/10 text-amber-300",
  unreadable: "border-red-500/40 bg-red-500/10 text-red-300",
  missing: "border-orange-500/40 bg-orange-500/10 text-orange-300",
  size_mismatch: "border-yellow-500/40 bg-yellow-500/10 text-yellow-300",
};

export function StoragePage() {
  const { overview, refreshOverview, notify, confirm } = useApp();
  useDocumentTitle("Storage & Cache", "Komabox Admin");
  const [scanning, setScanning] = useState(false);
  const [purgingScope, setPurgingScope] = useState<string | null>(null);
  const [analyzing, setAnalyzing] = useState(false);
  const [analysis, setAnalysis] = useState<StorageAnalysis | null>(null);
  const [cleaningIssues, setCleaningIssues] = useState(false);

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

  const analyzeStorage = async () => {
    setAnalyzing(true);
    try {
      const res = await apiJSON<StorageAnalysis>("/admin/api/storage/analyze", { method: "POST" });
      setAnalysis(res);
      notify(
        res.issues.length === 0
          ? "No storage issues found"
          : `Found ${res.issues.length} storage ${res.issues.length === 1 ? "issue" : "issues"}`,
        res.issues.length === 0 ? "success" : "info",
      );
    } catch (err) {
      notify(err instanceof Error ? err.message : "Analysis failed", "error");
    } finally {
      setAnalyzing(false);
    }
  };

  const cleanupStorage = async (
    body: { infoHash?: string; fileIndex?: number; kinds?: string[]; includeProtected: boolean },
    title: string,
    message: string,
  ) => {
    const ok = await confirm({
      title,
      message,
      confirmLabel: "Remove",
      danger: true,
    });
    if (!ok) return;

    setCleaningIssues(true);
    try {
      const res = await apiJSON<StorageCleanupResult>("/admin/api/storage/cleanup", {
        method: "POST",
        body: JSON.stringify(body),
      });
      const parts: string[] = [];
      if (res.removedFiles > 0) {
        parts.push(
          `Removed ${res.removedFiles} ${res.removedFiles === 1 ? "file" : "files"} (${fmtBytes(res.removedBytes)})`,
        );
      } else if (res.cleanedIssues > 0) {
        parts.push(`Updated ${res.cleanedIssues} affected ${res.cleanedIssues === 1 ? "entry" : "entries"}`);
      }
      if (res.skippedProtected > 0) {
        parts.push(`skipped ${res.skippedProtected} protected`);
      }
      notify(parts.length > 0 ? parts.join(" · ") : "Nothing to remove", "success");
      const next = await apiJSON<StorageAnalysis>("/admin/api/storage/analyze", { method: "POST" });
      setAnalysis(next);
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Cleanup failed", "error");
    } finally {
      setCleaningIssues(false);
    }
  };

  const removeAllIssues = () => {
    if (!analysis || analysis.issues.length === 0) return;
    const kinds = Array.from(new Set(analysis.issues.map((issue) => issue.kind)));
    const protectedCount = analysis.issues.filter((issue) => issue.pinned || issue.external).length;
    const protectedNote =
      protectedCount > 0
        ? ` This includes ${protectedCount} pinned/adopted ${protectedCount === 1 ? "issue" : "issues"} and cannot be recovered automatically.`
        : "";
    void cleanupStorage(
      { kinds, includeProtected: true },
      "Remove All Files with Issues",
      `Remove all ${analysis.issues.length} ${analysis.issues.length === 1 ? "file" : "files"} with issues? Affected files are permanently deleted from disk.${protectedNote}`,
    );
  };

  const removeIssue = (issue: StorageIssue) => {
    const protectedNote =
      issue.pinned || issue.external
        ? " This entry is pinned/adopted and deleting it cannot be recovered automatically."
        : "";
    void cleanupStorage(
      { infoHash: issue.infoHash, fileIndex: issue.fileIndex, includeProtected: true },
      `Remove ${issueKindLabel[issue.kind]} File`,
      `Remove "${issue.path}"? Affected files are permanently deleted from disk.${protectedNote}`,
    );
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

      {/* Storage Analysis */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 className="text-sm font-semibold text-neutral-100">
              Storage Analysis
            </h3>
            <p className="text-[11px] text-neutral-400">
              Scan managed storage for incomplete P2P files, unreadable archives, missing selections, and size mismatches
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              disabled={analyzing}
              onClick={() => void analyzeStorage()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
            >
              <Search className={`h-3.5 w-3.5 ${analyzing ? "animate-pulse" : ""}`} />
              {analyzing ? "Analyzing..." : "Analyze Storage"}
            </button>
            {analysis && analysis.issues.length > 0 && (
              <button
                type="button"
                disabled={cleaningIssues}
                onClick={() => removeAllIssues()}
                className="inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-500/15 px-3 py-1.5 text-xs font-medium text-red-300 hover:bg-red-500/25 disabled:opacity-50"
              >
                <Trash2 className="h-3.5 w-3.5" />
                Remove All
              </button>
            )}
          </div>
        </div>

        {analysis && (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="text-[11px] text-neutral-400">
                Scanned {analysis.scannedTorrents} torrents · {analysis.scannedFiles} files on disk
              </div>
              <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                {analysis.reclaimableBytes > 0 && (
                  <span className="rounded-full border border-neutral-700 bg-neutral-900 px-2 py-0.5 text-neutral-300">
                    Reclaimable {fmtBytes(analysis.reclaimableBytes)}
                  </span>
                )}
                {analysis.incompleteCount > 0 && (
                  <span className="rounded-full border border-amber-500/40 bg-amber-500/10 px-2 py-0.5 text-amber-300">
                    Incomplete {analysis.incompleteCount}
                  </span>
                )}
                {analysis.unreadableCount > 0 && (
                  <span className="rounded-full border border-red-500/40 bg-red-500/10 px-2 py-0.5 text-red-300">
                    Unreadable {analysis.unreadableCount}
                  </span>
                )}
                {analysis.missingCount > 0 && (
                  <span className="rounded-full border border-orange-500/40 bg-orange-500/10 px-2 py-0.5 text-orange-300">
                    Missing {analysis.missingCount}
                  </span>
                )}
                {analysis.sizeMismatchCount > 0 && (
                  <span className="rounded-full border border-yellow-500/40 bg-yellow-500/10 px-2 py-0.5 text-yellow-300">
                    Size mismatch {analysis.sizeMismatchCount}
                  </span>
                )}
              </div>
            </div>

            {analysis.issues.length === 0 ? (
              <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-300">
                No incomplete or unreadable files found in managed storage.
              </div>
            ) : (
              <div className="max-h-96 divide-y divide-neutral-800/70 overflow-y-auto rounded-lg border border-neutral-800 bg-neutral-950/50">
                {analysis.issues.map((issue) => {
                  const completed = issue.completedBytes || 0;
                  const pct =
                    issue.kind === "incomplete" && completed > 0 && completed < issue.sizeBytes
                      ? Math.min(99, Math.round((completed / issue.sizeBytes) * 100))
                      : null;
                  return (
                    <div
                      key={`${issue.infoHash}:${issue.fileIndex}:${issue.kind}`}
                      className="flex flex-wrap items-start justify-between gap-2 px-3 py-2"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span
                            className={`rounded-full border px-1.5 py-0.5 text-[10px] font-medium ${issueKindClass[issue.kind]}`}
                          >
                            {issueKindLabel[issue.kind]}
                          </span>
                          <span className="truncate text-xs font-medium text-neutral-100" title={issue.path}>
                            {issue.path}
                          </span>
                          {issue.pinned && (
                            <span className="rounded-full border border-neutral-700 bg-neutral-900 px-1.5 py-0.5 text-[10px] text-neutral-300">
                              Pinned
                            </span>
                          )}
                          {issue.external && (
                            <span className="rounded-full border border-neutral-700 bg-neutral-900 px-1.5 py-0.5 text-[10px] text-neutral-300">
                              Adopted
                            </span>
                          )}
                        </div>
                        <div className="mt-1 text-[11px] text-neutral-400">
                          {issue.title} · {fmtBytes(issue.sizeBytes)}
                          {pct !== null ? ` · ${pct}% downloaded` : ""}
                        </div>
                        {issue.detail && (
                          <div className="mt-1 text-[11px] text-neutral-500">{issue.detail}</div>
                        )}
                      </div>
                      <button
                        type="button"
                        disabled={cleaningIssues}
                        onClick={() => removeIssue(issue)}
                        className="inline-flex shrink-0 items-center gap-1 rounded-md border border-red-500/40 bg-red-500/10 px-2 py-1 text-[11px] font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                      >
                        <Trash2 className="h-3 w-3" />
                        Remove
                      </button>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}
      </section>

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

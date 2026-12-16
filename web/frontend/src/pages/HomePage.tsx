// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import {
  ArrowRight,
  Cloud,
  Compass,
  Copy,
  Download,
  ExternalLink,
  HardDrive,
  Link2,
  RefreshCw,
  Search,
  Settings,
} from "lucide-react";
import { CarouselScrollButtons } from "../components/CarouselScrollButtons";
import { ServerUrlRow } from "../components/ServerUrlRow";
import { useApp } from "../context/AppContext";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, peekCachedJSON } from "../lib/api";
import { copyToClipboard } from "../lib/clipboard";
import { useDocumentTitle } from "../lib/documentTitle";
import { useScrollRow } from "../lib/useScrollRow";
import {
  fmtBytes,
  fmtDate,
  fmtProviderName,
  fmtRate,
  fmtTorrentTransferState,
  fmtTransferState,
  isQueueTransfer,
} from "../lib/format";
import { formatRepoLabel, getRepoDirectAdd } from "../lib/repos";
import type { BrowseResult, DownloadsResponse, P2PDownload, SeriesSummary } from "../types/api";

function effectiveProgress(t: P2PDownload): number {
  const isSelective =
    (t.selectedTotalBytes || 0) > 0 &&
    (t.totalBytes || 0) > 0 &&
    (t.selectedTotalBytes || 0) < (t.totalBytes || 0);
  return isSelective ? (t.selectedProgress ?? 0) : (t.progress || 0);
}

export function HomePage() {
  const { overview, refreshOverview, notify } = useApp();
  const navigate = useNavigate();
  useDocumentTitle("Home", "Komabox Admin");

  const [query, setQuery] = useState("");
  const [downloads, setDownloads] = useState<DownloadsResponse>({ p2p: [], debrid: [] });
  const [loadingDownloads, setLoadingDownloads] = useState(true);
  const [recentSeries, setRecentSeries] = useState<SeriesSummary[]>([]);
  const [loadingRecent, setLoadingRecent] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [scanning, setScanning] = useState(false);
  const {
    rowRef: recentRowRef,
    canScrollLeft: canScrollRecentLeft,
    canScrollRight: canScrollRecentRight,
    scrollByItems: scrollRecent,
  } = useScrollRow(recentSeries.length);

  const fetchDownloads = useCallback(async (silent: boolean) => {
    if (!silent) setRefreshing(true);
    try {
      const res = await apiJSON<DownloadsResponse>("/admin/api/downloads");
      setDownloads({
        p2p: res.p2p || [],
        debrid: res.debrid || [],
        debridError: res.debridError,
      });
    } catch {
      // Errors are surfaced via AppContext / overview state; avoid noisy toasts on home load.
    } finally {
      setLoadingDownloads(false);
      setRefreshing(false);
    }
  }, []);

  const fetchRecent = useCallback(async () => {
    const endpoint = "/api/v1/browse?sort=recent&page=1";
    const cached = peekCachedJSON<BrowseResult>(endpoint);
    if (cached) {
      setRecentSeries(cached.items || []);
      setLoadingRecent(false);
    }
    try {
      const res = await apiJSON<BrowseResult>(endpoint, { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS });
      setRecentSeries(res.items || []);
    } catch {
      // Avoid noisy toasts on home load.
    } finally {
      setLoadingRecent(false);
    }
  }, []);

  useEffect(() => {
    void fetchDownloads(false);
    void fetchRecent();
  }, [fetchDownloads, fetchRecent]);

  const p2pList = downloads.p2p || [];
  const debridList = downloads.debrid || [];

  const activeP2P = useMemo(
    () =>
      p2pList.filter(
        (t) =>
          t.state === "downloading" ||
          (t.state !== "paused" &&
            (effectiveProgress(t) < 1 || t.downloadRateBps > 0 || t.uploadRateBps > 0)),
      ),
    [p2pList],
  );

  const activeDebrid = useMemo(
    () => debridList.filter((d) => !d.ready && d.progress < 1),
    [debridList],
  );

  const hasActiveTransfer = activeP2P.length > 0 || activeDebrid.length > 0;

  useEffect(() => {
    const intervalMs = hasActiveTransfer ? 3000 : 15000;
    const id = window.setInterval(() => {
      void fetchDownloads(true);
    }, intervalMs);
    return () => window.clearInterval(id);
  }, [hasActiveTransfer, fetchDownloads]);

  const totalDownBps = useMemo(
    () => p2pList.reduce((acc, t) => acc + (t.downloadRateBps || 0), 0),
    [p2pList],
  );
  const totalUpBps = useMemo(
    () => p2pList.reduce((acc, t) => acc + (t.uploadRateBps || 0), 0),
    [p2pList],
  );

  const recentTransfers = useMemo(() => {
    const queueP2P = p2pList.filter((t) => isQueueTransfer(t.state, t.bytesDone, t.totalBytes));
    const sorted = [...queueP2P].sort((a, b) => {
      const aActive = a.state === "downloading" || a.downloadRateBps > 0 ? 1 : 0;
      const bActive = b.state === "downloading" || b.downloadRateBps > 0 ? 1 : 0;
      if (aActive !== bActive) return bActive - aActive;
      return (b.lastAccessedAt || 0) - (a.lastAccessedAt || 0);
    });
    return sorted.slice(0, 5);
  }, [p2pList]);

  const st = overview?.stats;
  const storage = overview?.storage;
  const limit = overview?.storageLimitBytes || 0;
  const unpinnedBytes = storage?.unpinnedBytes || 0;
  const storageUnlimited = limit <= 0;
  const storagePct = storageUnlimited ? 0 : Math.min(100, Math.round((unpinnedBytes / limit) * 100));

  const debridLimit = overview?.debridCacheLimitBytes || 0;
  const debridBytes = storage?.debridBytes || 0;
  const debridUnlimited = debridLimit <= 0;
  const debridPct = debridUnlimited
    ? 0
    : Math.min(100, Math.round((debridBytes / debridLimit) * 100));

  const activeProviders =
    overview?.debridProviders && overview.debridProviders.length > 0
      ? overview.debridProviders.map((p) => fmtProviderName(p))
      : overview?.debridProvider
        ? [fmtProviderName(overview.debridProvider)]
        : [];

  const totalP2PCount = (st?.p2pPinnedCount || 0) + (st?.p2pUnpinnedCount || 0);

  const repoEntries = useMemo(() => {
    const repos = overview?.repos || {};
    return Object.entries(repos).sort(([a], [b]) => a.localeCompare(b));
  }, [overview?.repos]);

  const handleSearch = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = query.trim();
    if (!trimmed) {
      navigate("/admin/browse");
      return;
    }
    navigate(`/admin/browse?q=${encodeURIComponent(trimmed)}`);
  };

  const handleRefreshAll = async () => {
    await Promise.all([refreshOverview(), fetchDownloads(false), fetchRecent()]);
  };

  const handleRescan = async () => {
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
      await Promise.all([refreshOverview(), fetchDownloads(true)]);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Scan failed", "error");
    } finally {
      setScanning(false);
    }
  };

  const copyText = async (value: string, label: string) => {
    const ok = await copyToClipboard(value);
    notify(ok ? `Copied ${label} repo URL` : "Failed to copy to clipboard", ok ? "success" : "error");
  };

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Welcome to Komabox!</h2>
        </div>
        <button
          type="button"
          disabled={refreshing}
          onClick={() => void handleRefreshAll()}
          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-60"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
          Refresh
        </button>
      </div>

      {/* Quick Search */}
      <form
        onSubmit={handleSearch}
        className="flex flex-wrap items-center gap-2 rounded-xl border border-neutral-800 bg-neutral-900/80 p-3"
      >
        <div className="relative min-w-[200px] flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-neutral-500" />
          <input
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Search manga catalog..."
            className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pr-3 pl-9 text-sm text-neutral-100 placeholder:text-neutral-500 focus:border-brand-500 focus:outline-none"
          />
        </div>
        <button
          type="submit"
          className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-4 py-2 text-xs font-medium text-white hover:bg-brand-500"
        >
          <Compass className="h-3.5 w-3.5" />
          Search Catalog
        </button>
        <Link
          to={query.trim() ? `/admin/indexer?q=${encodeURIComponent(query.trim())}` : "/admin/indexer"}
          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-2 text-xs font-medium text-neutral-200 hover:border-neutral-500"
        >
          <Search className="h-3.5 w-3.5" />
          Indexer
        </Link>
      </form>

      {/* Summary Metric Cards */}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Link
          to="/admin/storage"
          className="group rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 transition-colors hover:border-neutral-700"
        >
          <div className="flex items-center justify-between text-xs text-neutral-400">
            <span>Torrent Library</span>
            <HardDrive className="h-4 w-4 text-sky-400" />
          </div>
          <div className="mt-2 text-2xl font-bold text-neutral-100">
            {fmtBytes(storage?.totalBytes)}
          </div>
          <div className="mt-1 flex items-center justify-between text-[11px] text-neutral-400">
            <span>
              {totalP2PCount} {totalP2PCount === 1 ? "torrent" : "torrents"}
              {st?.p2pPinnedCount ? ` (${st.p2pPinnedCount} pinned)` : ""}
            </span>
            <ArrowRight className="h-3 w-3 opacity-0 transition-opacity group-hover:opacity-100" />
          </div>
        </Link>

        <Link
          to="/admin/library"
          className="group rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 transition-colors hover:border-neutral-700"
        >
          <div className="flex items-center justify-between text-xs text-neutral-400">
            <span>Library</span>
            <Link2 className="h-4 w-4 text-emerald-400" />
          </div>
          <div className="mt-2 text-2xl font-bold text-neutral-100">
            {st ? st.titleMappingsCount.toLocaleString() : "-"}
          </div>
          <div className="mt-1 flex items-center justify-between text-[11px] text-neutral-400">
            <span>{st ? `${st.torrentsCount.toLocaleString()} indexed torrents` : "Loading..."}</span>
            <ArrowRight className="h-3 w-3 opacity-0 transition-opacity group-hover:opacity-100" />
          </div>
        </Link>

        <Link
          to="/admin/downloads"
          className="group rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 transition-colors hover:border-neutral-700"
        >
          <div className="flex items-center justify-between text-xs text-neutral-400">
            <span>Active Transfers</span>
            <Download className="h-4 w-4 text-brand-400" />
          </div>
          <div className="mt-2 text-2xl font-bold text-neutral-100">
            {activeP2P.length + activeDebrid.length}
          </div>
          <div className="mt-1 flex items-center justify-between text-[11px] text-neutral-400">
            <span>
              ↓ {fmtRate(totalDownBps)} · ↑ {fmtRate(totalUpBps)}
            </span>
            <ArrowRight className="h-3 w-3 opacity-0 transition-opacity group-hover:opacity-100" />
          </div>
        </Link>

        <Link
          to="/admin/services"
          className="group rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 transition-colors hover:border-neutral-700"
        >
          <div className="flex items-center justify-between text-xs text-neutral-400">
            <span>Debrid Services</span>
            <Cloud className="h-4 w-4 text-amber-400" />
          </div>
          <div className="mt-2 truncate text-lg font-bold text-neutral-100">
            {activeProviders.length > 0
              ? activeProviders.join(", ")
              : overview?.p2pDisabled
                ? "Local Only"
                : "P2P Only"}
          </div>
          <div className="mt-1.5 flex items-center justify-between text-[11px] text-neutral-400">
            <span>
              {debridList.length > 0
                ? `${debridList.length} cloud ${debridList.length === 1 ? "torrent" : "torrents"}`
                : `Cache ${fmtBytes(debridBytes)}`}
            </span>
            <ArrowRight className="h-3 w-3 opacity-0 transition-opacity group-hover:opacity-100" />
          </div>
        </Link>
      </div>

      {/* Main Split: Transfers + Storage & Quick Actions */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        {/* Recent / Active Transfers */}
        <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 lg:col-span-2">
          <div className="mb-3 flex items-center justify-between gap-2">
            <div>
              <h3 className="text-sm font-semibold text-neutral-100">Transfers</h3>
              <p className="text-[11px] text-neutral-400">
                {overview?.p2pDisabled
                  ? "Local library and Debrid transfers"
                  : "Active and recently accessed P2P downloads"}
              </p>
            </div>
            <Link
              to="/admin/downloads"
              className="inline-flex items-center gap-1 text-xs font-medium text-brand-400 hover:text-brand-300"
            >
              View all
              <ArrowRight className="h-3.5 w-3.5" />
            </Link>
          </div>

          {loadingDownloads ? (
            <p className="py-6 text-center text-xs text-neutral-500">Loading transfers...</p>
          ) : recentTransfers.length === 0 && activeDebrid.length === 0 ? (
            <div className="rounded-lg border border-dashed border-neutral-800 bg-neutral-950/50 px-4 py-8 text-center">
              <p className="text-sm font-medium text-neutral-300">
                {overview?.p2pDisabled ? "No active transfers" : "No P2P transfers yet"}
              </p>
              <p className="mt-1 text-xs text-neutral-500">
                Browse the catalog to start streaming or rescan your torrent directory to adopt existing files.
              </p>
              <div className="mt-4 flex flex-wrap justify-center gap-2">
                <Link
                  to="/admin/browse"
                  className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
                >
                  <Compass className="h-3.5 w-3.5" />
                  Browse Catalog
                </Link>
                <button
                  type="button"
                  disabled={scanning}
                  onClick={() => void handleRescan()}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-60"
                >
                  <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
                  Rescan &amp; Adopt
                </button>
              </div>
            </div>
          ) : (
            <div className="space-y-2.5">
              {activeDebrid.slice(0, 3).map((d) => {
                const pct = Math.min(100, Math.round((d.progress || 0) * 100));
                return (
                  <div
                    key={`debrid-${d.provider || ""}-${d.hash}`}
                    className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-xs font-medium text-neutral-100">
                        {d.name || d.hash}
                      </span>
                      <span className="shrink-0 rounded border border-amber-500/30 bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium text-amber-300">
                        {fmtProviderName(d.provider) || "Debrid"} · {fmtTransferState(d.state)}
                      </span>
                    </div>
                    <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-neutral-800">
                      <div
                        className="h-full rounded-full bg-amber-500 transition-all"
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                  </div>
                );
              })}

              {recentTransfers.map((t) => {
                const pct = Math.min(100, Math.round(effectiveProgress(t) * 100));
                const isDownloading = t.state === "downloading" || t.downloadRateBps > 0;
                return (
                  <div
                    key={t.infoHash}
                    className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate text-xs font-medium text-neutral-100">
                        {t.name || t.infoHash}
                      </span>
                      <span
                        className={`shrink-0 rounded border px-1.5 py-0.5 text-[10px] font-medium ${
                          isDownloading
                            ? "border-sky-500/30 bg-sky-500/15 text-sky-300"
                            : t.state === "missing"
                              ? "border-red-500/30 bg-red-500/15 text-red-300"
                              : "border-neutral-700 bg-neutral-800 text-neutral-300"
                        }`}
                      >
                        {fmtTorrentTransferState(t.state, t.missing, t.bytesDone, t.totalBytes)}
                      </span>
                    </div>
                    <div className="mt-2 flex items-center gap-3">
                      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-neutral-800">
                        <div
                          className={`h-full rounded-full transition-all ${
                            isDownloading ? "bg-sky-500" : "bg-emerald-500"
                          }`}
                          style={{ width: `${pct}%` }}
                        />
                      </div>
                      <span className="shrink-0 text-[11px] text-neutral-400">
                        {pct}%
                        {t.downloadRateBps > 0 ? ` · ↓ ${fmtRate(t.downloadRateBps)}` : ""}
                        {t.uploadRateBps > 0 ? ` · ↑ ${fmtRate(t.uploadRateBps)}` : ""}
                      </span>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>

        {/* Storage & Quick Actions */}
        <section className="flex flex-col gap-4 rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
          <div className="flex items-center justify-between gap-2">
            <div>
              <h3 className="text-sm font-semibold text-neutral-100">Storage</h3>
              <p className="text-[11px] text-neutral-400">Cache limits and disk usage</p>
            </div>
            <Link
              to="/admin/storage"
              className="inline-flex items-center gap-1 text-xs font-medium text-brand-400 hover:text-brand-300"
            >
              Manage
              <ArrowRight className="h-3.5 w-3.5" />
            </Link>
          </div>

          <div className="space-y-3">
            <div>
              <div className="flex items-center justify-between text-xs">
                <span className="text-neutral-300">Download Cache (Unpinned)</span>
                <span className="text-neutral-400">
                  {fmtBytes(unpinnedBytes)} / {storageUnlimited ? "Unlimited" : fmtBytes(limit)}
                </span>
              </div>
              {!storageUnlimited && (
                <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-neutral-800">
                  <div
                    className={`h-full rounded-full transition-all ${
                      storagePct >= 90 ? "bg-red-500" : "bg-brand-500"
                    }`}
                    style={{ width: `${storagePct}%` }}
                  />
                </div>
              )}
              {(storage?.pinnedBytes || 0) > 0 && (
                <p className="mt-1 text-[11px] text-neutral-500">
                  Pinned: {fmtBytes(storage?.pinnedBytes)} (excluded from eviction)
                </p>
              )}
            </div>

            <div>
              <div className="flex items-center justify-between text-xs">
                <span className="text-neutral-300">Debrid Archive Cache</span>
                <span className="text-neutral-400">
                  {fmtBytes(debridBytes)} / {debridUnlimited ? "Unlimited" : fmtBytes(debridLimit)}
                </span>
              </div>
              {!debridUnlimited && (
                <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-neutral-800">
                  <div
                    className={`h-full rounded-full transition-all ${
                      debridPct >= 90 ? "bg-red-500" : "bg-amber-500"
                    }`}
                    style={{ width: `${debridPct}%` }}
                  />
                </div>
              )}
            </div>
          </div>

          <div className="mt-auto space-y-2 border-t border-neutral-800 pt-3">
            <div className="text-[11px] font-medium text-neutral-400">Quick Actions</div>
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                disabled={scanning}
                onClick={() => void handleRescan()}
                className="inline-flex items-center justify-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-2 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-60"
              >
                <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
                Rescan
              </button>
              <Link
                to="/admin/settings"
                className="inline-flex items-center justify-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-2 text-xs font-medium text-neutral-200 hover:border-neutral-500"
              >
                <Settings className="h-3.5 w-3.5" />
                Settings
              </Link>
            </div>
          </div>
        </section>
      </div>

      {/* Recently Added */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <div className="mb-3 flex items-center justify-between gap-2">
          <div className="min-w-0">
            <h3 className="text-sm font-semibold text-neutral-100">Recently Added</h3>
            <p className="text-[11px] text-neutral-400">
              Latest series added or updated in your catalog
            </p>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <CarouselScrollButtons
              label="Recently Added"
              canScrollLeft={canScrollRecentLeft}
              canScrollRight={canScrollRecentRight}
              onScroll={scrollRecent}
            />
            <Link
              to="/admin/browse?sort=recent"
              className="inline-flex items-center gap-1 text-xs font-medium text-brand-400 hover:text-brand-300"
            >
              View all
              <ArrowRight className="h-3.5 w-3.5" />
            </Link>
          </div>
        </div>

        {loadingRecent ? (
          <div className="flex gap-3 overflow-hidden pb-2">
            {Array.from({ length: 7 }).map((_, i) => (
              <div key={i} className="carousel-card shrink-0">
                <div className="aspect-[2/3] w-full animate-pulse rounded-lg border border-neutral-800 bg-neutral-950/70" />
                <div className="mt-2 h-3 w-4/5 animate-pulse rounded bg-neutral-800" />
              </div>
            ))}
          </div>
        ) : recentSeries.length === 0 ? (
          <div className="rounded-lg border border-dashed border-neutral-800 bg-neutral-950/50 px-4 py-6 text-center text-xs text-neutral-500">
            No recently added series yet. Browse or import from the indexer to populate your catalog.
          </div>
        ) : (
          <div
            ref={recentRowRef}
            className="no-scrollbar flex snap-x snap-mandatory gap-3 overflow-x-auto overscroll-x-contain pb-2"
          >
            {recentSeries.map((item) => (
              <Link
                key={item.id}
                to={`/admin/series/${encodeURIComponent(item.id)}`}
                state={{ from: "/admin" }}
                className="carousel-card group flex shrink-0 snap-start flex-col overflow-hidden rounded-lg border border-neutral-800 bg-neutral-950/70 transition hover:border-brand-500/60"
              >
                <div className="relative aspect-[2/3] w-full overflow-hidden bg-neutral-950">
                  {item.coverUrl ? (
                    <img
                      src={item.coverUrl}
                      alt={item.title}
                      loading="lazy"
                      className="h-full w-full object-cover"
                      onError={(e) => {
                        (e.currentTarget as HTMLImageElement).style.display = "none";
                      }}
                    />
                  ) : (
                    <div className="flex h-full items-center justify-center p-2 text-center text-[11px] text-neutral-500">
                      No Cover
                    </div>
                  )}
                </div>
                <div className="flex flex-1 flex-col justify-between gap-1 p-2">
                  <div className="line-clamp-2 text-xs font-medium leading-snug text-neutral-100">
                    {item.title}
                  </div>
                  <div className="flex items-center justify-between text-[10px] text-neutral-500">
                    <span>
                      {item.releaseCount} {item.releaseCount === 1 ? "rel" : "rels"}
                    </span>
                    {item.latestAt > 0 && <span>{fmtDate(item.latestAt)}</span>}
                  </div>
                </div>
              </Link>
            ))}
          </div>
        )}
      </section>

      {/* Client Extension Repositories */}
      {(repoEntries.length > 0 || overview?.serverUrl) && (
        <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-sm font-semibold text-neutral-100">Client Extensions</h3>
              <p className="text-[11px] text-neutral-400">
                Add these repository URLs in Mihon, Aidoku, or Paperback to connect to Komabox
              </p>
            </div>
            <Link
              to="/admin/settings"
              className="inline-flex items-center gap-1 text-xs font-medium text-brand-400 hover:text-brand-300"
            >
              Settings &amp; Extensions
              <ArrowRight className="h-3.5 w-3.5" />
            </Link>
          </div>
          {overview?.serverUrl && (
            <ServerUrlRow url={overview.serverUrl} notify={notify} className="mb-2.5" />
          )}
          {repoEntries.length > 0 && (
            <div className="grid grid-cols-1 gap-2.5 md:grid-cols-3">
              {repoEntries.map(([client, url]) => {
                const label = formatRepoLabel(client);
                const directAdd = getRepoDirectAdd(client, url);
                return (
                  <div
                    key={client}
                    className="flex items-center justify-between gap-2 rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2"
                  >
                    <div className="min-w-0">
                      <div className="text-xs font-semibold text-neutral-200">{label}</div>
                      <div className="truncate font-mono text-[11px] text-neutral-500">{url}</div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {directAdd && (
                        <a
                          href={directAdd.href}
                          className="inline-flex items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
                          title={directAdd.label}
                          aria-label={directAdd.label}
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                        </a>
                      )}
                      <button
                        type="button"
                        onClick={() => void copyText(url, label)}
                        className="inline-flex items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
                        title={`Copy ${label} repo URL`}
                        aria-label={`Copy ${label} repo URL`}
                      >
                        <Copy className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      )}
    </div>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useSearchParams } from "react-router-dom";
import {
  BookOpen,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Cloud,
  Download,
  ExternalLink,
  FileSearch,
  FolderOpen,
  Link2,
  Loader2,
  RefreshCw,
  Search,
  Square,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { DEFAULT_PAGE_CACHE_TTL_MS, peekCachedJSON } from "../lib/api";
import { CATEGORY_OPTIONS, DEFAULT_OPTION_LABEL, sortLabel } from "../lib/catalogLabels";
import { adminApi, buildIndexerSearchEndpoint } from "../lib/transport";
import { useDocumentTitle } from "../lib/documentTitle";
import { ANILIST_LOGO_URL, fmtBytes, fmtCatalogSource, fmtCategory, fmtDate, fmtReleaseChapterLabel, isSafeHttpUrl } from "../lib/format";
import { buildAdminReadPath, buildReaderNavState, buildSeriesPath } from "../lib/readerHost";
import type {
  IndexerImportResult,
  IndexerSearchResult,
  IndexerTorrentItem,
} from "../types/api";

export function IndexerPage() {
  const { notify, capabilities } = useApp();
  useDocumentTitle("Indexer Search", "Komabox Admin");
  const location = useLocation();
  const [searchParams, setSearchParams] = useSearchParams();
  const currentRoute = `${location.pathname}${location.search}`;

  const q = searchParams.get("q") || "";
  const category = searchParams.get("category") || "";
  const sort = searchParams.get("sort") || "seeders";
  const page = Math.max(1, Number(searchParams.get("page") || "1") || 1);
  const checkDebrid = searchParams.get("checkDebrid") === "1";

  const [queryInput, setQueryInput] = useState(q);
  const [categoryInput, setCategoryInput] = useState(category);
  const [sortInput, setSortInput] = useState(sort);
  const [checkDebridInput, setCheckDebridInput] = useState(checkDebrid);
  const [pageJumpInput, setPageJumpInput] = useState(String(page));
  const [hideDisregarded, setHideDisregarded] = useState(false);
  const [result, setResult] = useState<IndexerSearchResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [importingHash, setImportingHash] = useState<string | null>(null);
  const [downloadingHash, setDownloadingHash] = useState<string | null>(null);
  const [importedByHash, setImportedByHash] = useState<Record<string, IndexerImportResult>>({});
  const [bulkProgress, setBulkProgress] = useState<{
    done: number;
    total: number;
    failed: number;
  } | null>(null);
  const bulkCancelRef = useRef(false);

  useEffect(() => {
    return () => {
      bulkCancelRef.current = true;
    };
  }, []);

  useEffect(() => {
    setQueryInput(q);
  }, [q]);

  useEffect(() => {
    setCategoryInput(category);
  }, [category]);

  useEffect(() => {
    setSortInput(sort);
  }, [sort]);

  useEffect(() => {
    setCheckDebridInput(checkDebrid);
  }, [checkDebrid]);

  useEffect(() => {
    setPageJumpInput(String(page));
  }, [page]);

  const indexerBaseUrl = (capabilities?.nyaaUrl || "").replace(/\/+$/, "");
  const defaultCategoryLabel = capabilities?.defaultCategory
    ? fmtCategory(capabilities.defaultCategory)
    : "";

  const apiEndpoint = useMemo(
    () => buildIndexerSearchEndpoint({ q, category, sort, page, checkDebrid }),
    [q, category, sort, page, checkDebrid],
  );

  const fetchPage = useCallback(async (forceRefresh = false) => {
    bulkCancelRef.current = true;
    setBulkProgress(null);
    const cached = !forceRefresh ? peekCachedJSON<IndexerSearchResult>(apiEndpoint) : undefined;
    if (cached) {
      setResult(cached);
      setLoading(false);
    } else {
      setLoading(true);
    }
    setError(null);
    try {
      const res = await adminApi.listIndexer(
        { q, category, sort, page, checkDebrid },
        {
          cacheTtlMs: forceRefresh ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
          bypassCache: forceRefresh,
        },
      );
      setResult(res);
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to query indexer";
      if (!cached) {
        setError(msg);
        notify(msg, "error");
      }
    } finally {
      setLoading(false);
    }
  }, [apiEndpoint, q, category, sort, page, checkDebrid, notify]);

  useEffect(() => {
    void fetchPage();
  }, [fetchPage]);

  const updateParams = (patch: Record<string, string>, scrollTop = false) => {
    const next = new URLSearchParams(searchParams);
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    setSearchParams(next);
    if (scrollTop) {
      window.scrollTo({ top: 0, behavior: "smooth" });
    }
  };

  const importOne = async (item: IndexerTorrentItem): Promise<IndexerImportResult> => {
    const res = await adminApi.importIndexer({
      torrent: {
        infoHash: item.infoHash,
        nyaaId: item.nyaaId,
        title: item.title,
        category: item.category,
        size: item.size,
        sizeLabel: item.sizeLabel,
        seeders: item.seeders,
        leechers: item.leechers,
        completed: item.completed,
        publishedAt: item.publishedAt,
      },
      inspect: true,
    });
    setImportedByHash((prev) => ({ ...prev, [item.infoHash]: res }));
    setResult((prev) =>
      prev
        ? {
            ...prev,
            items: prev.items.map((row) =>
              row.infoHash === item.infoHash
                ? {
                    ...row,
                    inCatalog: true,
                    inspected: res.fileCount > 0 || row.inspected,
                    seriesId: res.seriesId || row.seriesId,
                    matched: res.matched,
                  }
                : row,
            ),
          }
        : prev,
    );
    return res;
  };

  const handleImport = async (item: IndexerTorrentItem) => {
    setImportingHash(item.infoHash);
    try {
      const res = await importOne(item);
      if (res.large) {
        notify(
          "Large upload saved as metadata only; file inspection and releases were skipped.",
          "info",
        );
      } else {
        notify(
          `Imported torrent (${res.releases.length} release${res.releases.length === 1 ? "" : "s"}, ${res.fileCount} file${res.fileCount === 1 ? "" : "s"})`,
          "success",
        );
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to import torrent", "error");
    } finally {
      setImportingHash(null);
    }
  };

  const handleDownloadTorrent = async (item: IndexerTorrentItem) => {
    setDownloadingHash(item.infoHash);
    try {
      if (!item.inspected) {
        await importOne(item);
      }
      const res = await adminApi.startDownload({
        infoHash: item.infoHash,
        allFiles: true,
        pinned: true,
      });
      const via = res.source === "debrid" ? "Debrid" : "P2P";
      notify(`Queued torrent for local download via ${via} (pinned)`, "success");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to start local download", "error");
    } finally {
      setDownloadingHash(null);
    }
  };

  const visibleItems = useMemo(() => {
    const list = result?.items || [];
    if (!hideDisregarded) return list;
    return list.filter((it) => !it.disregarded);
  }, [result, hideDisregarded]);

  const importableItems = useMemo(
    () => visibleItems.filter((it) => !it.disregarded && !it.inspected && !it.large),
    [visibleItems],
  );

  const handleBulkImport = async () => {
    const targets = importableItems;
    if (targets.length === 0) return;

    bulkCancelRef.current = false;
    let done = 0;
    let failed = 0;
    setBulkProgress({ done: 0, total: targets.length, failed: 0 });

    for (const item of targets) {
      if (bulkCancelRef.current) break;
      setImportingHash(item.infoHash);
      try {
        await importOne(item);
      } catch {
        failed++;
      } finally {
        done++;
        setBulkProgress({ done, total: targets.length, failed });
      }
    }

    setImportingHash(null);
    const stopped = bulkCancelRef.current;
    setBulkProgress(null);

    const succeeded = done - failed;
    if (stopped) {
      notify(
        `Stopped bulk import after ${succeeded}/${targets.length} torrent${succeeded === 1 ? "" : "s"}${failed > 0 ? ` (${failed} failed)` : ""}`,
        "info",
      );
    } else if (failed > 0) {
      notify(
        `Imported ${succeeded}/${targets.length} torrents (${failed} failed)`,
        "info",
      );
    } else {
      notify(
        `Imported & inspected ${succeeded} torrent${succeeded === 1 ? "" : "s"} from page ${result?.page ?? page}`,
        "success",
      );
    }
  };

  const isBulkRunning = bulkProgress !== null;

  const hiddenDisregardedCount = (result?.items?.length || 0) - visibleItems.length;

  const paginationBar = (
    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-neutral-400">
      <div className="flex flex-wrap items-center gap-2">
        <span>
          Indexer Page <strong className="text-neutral-200">{result?.page ?? page}</strong>
          {result ? ` · ${visibleItems.length} shown` : ""}
          {hiddenDisregardedCount > 0 ? ` (${hiddenDisregardedCount} non-manga hidden)` : ""}
          {result?.source ? ` · via ${fmtCatalogSource(result.source)}` : ""}
        </span>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          disabled={page <= 1 || loading}
          onClick={() => updateParams({ page: String(Math.max(1, page - 1)) }, true)}
          className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
        >
          <ChevronLeft className="h-3.5 w-3.5" />
          Prev
        </button>

        <form
          onSubmit={(e) => {
            e.preventDefault();
            const target = Math.max(1, Number(pageJumpInput) || 1);
            updateParams({ page: String(target) }, true);
          }}
          className="inline-flex items-center gap-1"
        >
          <span className="text-[11px] text-neutral-500">Page</span>
          <input
            type="number"
            min={1}
            value={pageJumpInput}
            onChange={(e) => setPageJumpInput(e.target.value)}
            aria-label="Go to indexer page"
            className="w-16 rounded-lg border border-neutral-700 bg-neutral-950 px-2 py-1 text-center text-xs text-neutral-100 outline-none focus:border-brand-500"
          />
          <button
            type="submit"
            disabled={loading}
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
          >
            Go
          </button>
        </form>

        <button
          type="button"
          disabled={!result?.hasNextPage || loading}
          onClick={() => updateParams({ page: String(page + 1) }, true)}
          className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
        >
          Next
          <ChevronRight className="h-3.5 w-3.5" />
        </button>
      </div>
    </div>
  );

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Indexer Search</h2>
          <p className="text-xs text-neutral-400">
            Direct 1:1 indexer pagination, import any torrent from any page into Komabox
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {isBulkRunning ? (
            <>
              <span className="inline-flex items-center gap-1.5 rounded-lg border border-brand-500/40 bg-brand-500/15 px-3 py-1.5 text-xs font-medium text-brand-200">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Importing {bulkProgress.done} / {bulkProgress.total}…
              </span>
              <button
                type="button"
                onClick={() => {
                  bulkCancelRef.current = true;
                }}
                className="inline-flex items-center gap-1.5 rounded-lg border border-rose-500/40 bg-rose-500/15 px-3 py-1.5 text-xs font-medium text-rose-200 hover:bg-rose-500/25"
              >
                <Square className="h-3 w-3 fill-current" />
                Stop
              </button>
            </>
          ) : (
            <button
              type="button"
              onClick={() => void handleBulkImport()}
              disabled={loading || importingHash !== null || importableItems.length === 0}
              title="Sequentially import and inspect all uninspected manga torrents on this page (skips already-inspected and unsupported items)"
              className="inline-flex items-center gap-1.5 rounded-lg border border-brand-500/40 bg-brand-600/20 px-3 py-1.5 text-xs font-medium text-brand-200 hover:bg-brand-600/35 disabled:opacity-40"
            >
              <FileSearch className="h-3.5 w-3.5" />
              Import &amp; Inspect Page ({importableItems.length})
            </button>
          )}

          <button
            type="button"
            onClick={() => void fetchPage(true)}
            disabled={loading || isBulkRunning}
            className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
            Reload Page
          </button>
        </div>
      </div>

      {/* Search & Filter Controls */}
      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            updateParams({
              q: queryInput.trim(),
              category: categoryInput,
              sort: sortInput,
              checkDebrid: checkDebridInput ? "1" : "",
              page: "1",
            });
          }}
          className="flex flex-wrap gap-2"
        >
          <div className="relative min-w-[220px] flex-1">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-neutral-500" />
            <input
              type="text"
              value={queryInput}
              onChange={(e) => setQueryInput(e.target.value)}
              placeholder="Search raw indexer torrents (e.g. series title, batch, group)..."
              className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
            />
          </div>

          <select
            value={categoryInput}
            onChange={(e) => setCategoryInput(e.target.value)}
            aria-label="Category"
            className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
          >
            <option value="">
              {defaultCategoryLabel ? `Default (${defaultCategoryLabel})` : DEFAULT_OPTION_LABEL}
            </option>
            {CATEGORY_OPTIONS.map((opt) => (
              <option key={opt.value} value={opt.value}>
                {opt.label}
              </option>
            ))}
          </select>

          <select
            value={sortInput}
            onChange={(e) => setSortInput(e.target.value)}
            aria-label="Sort order"
            className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
          >
            {(["seeders", "latest", "downloads", "leechers"] as const).map((value) => (
              <option key={value} value={value}>
                Sort: {sortLabel(value)}
              </option>
            ))}
          </select>

          <button
            type="submit"
            className="rounded-lg bg-brand-600 px-4 py-2 text-sm font-medium text-white hover:bg-brand-500"
          >
            Search
          </button>
        </form>

        <div className="mt-3 flex flex-wrap items-center gap-4 border-t border-neutral-800/80 pt-3 text-xs text-neutral-300">
          <label className="inline-flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={checkDebridInput}
              onChange={(e) => setCheckDebridInput(e.target.checked)}
              className="h-3.5 w-3.5 rounded border-neutral-600 bg-neutral-900 text-brand-500"
            />
            <span className="inline-flex items-center gap-1">
              <Cloud className="h-3.5 w-3.5 text-sky-400" />
              Check Debrid cache for this page
            </span>
          </label>

          <label className="inline-flex cursor-pointer items-center gap-2">
            <input
              type="checkbox"
              checked={hideDisregarded}
              onChange={(e) => setHideDisregarded(e.target.checked)}
              className="h-3.5 w-3.5 rounded border-neutral-600 bg-neutral-900 text-brand-500"
            />
            <span>Hide unsupported formats / non-manga</span>
          </label>
        </div>
      </div>

      {/* Top Pagination */}
      {paginationBar}

      {/* Results List */}
      {error && !loading && (
        <div className="rounded-xl border border-rose-500/40 bg-rose-950/30 p-4 text-sm text-rose-200">
          {error}
        </div>
      )}

      {loading ? (
        <div className="flex items-center justify-center gap-2 rounded-xl border border-neutral-800 bg-neutral-900/60 py-14 text-sm text-neutral-400">
          <Loader2 className="h-4 w-4 animate-spin text-brand-400" />
          Fetching indexer page {page}...
        </div>
      ) : visibleItems.length === 0 ? (
        <div className="rounded-xl border border-neutral-800 bg-neutral-900/60 py-14 text-center text-sm text-neutral-400">
          No torrents found on indexer page {page}.
        </div>
      ) : (
        <div className="divide-y divide-neutral-800/80 overflow-hidden rounded-xl border border-neutral-800 bg-neutral-900/80">
          {visibleItems.map((item) => {
            const isBusy = importingHash === item.infoHash;
            const imported = importedByHash[item.infoHash];
            const firstRelease = imported?.releases?.[0];
            const canOpenSeries = Boolean(item.inCatalog && item.seriesId);
            return (
              <div
                key={item.infoHash}
                className={`flex flex-col gap-3 p-3.5 transition-colors hover:bg-neutral-800/40 lg:flex-row lg:items-center lg:justify-between ${
                  item.disregarded ? "opacity-65" : ""
                }`}
              >
                <div className="min-w-0 flex-1 space-y-1.5">
                  <div className="break-words text-sm font-medium text-neutral-100">
                    {item.title}
                    {isSafeHttpUrl(indexerBaseUrl) && item.nyaaId > 0 && (
                      <>
                        {" "}
                        <a
                          href={`${indexerBaseUrl}/view/${item.nyaaId}`}
                          target="_blank"
                          rel="noreferrer"
                          title="Open on indexer"
                          className="ml-0.5 inline-flex align-middle text-neutral-500 hover:text-brand-400"
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                        </a>
                      </>
                    )}
                  </div>

                  {/* Badges & Stats */}
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                    <span className="rounded bg-neutral-800 px-1.5 py-0.5 text-neutral-300">
                      {fmtCategory(item.category)}
                    </span>
                    {item.isBatch && (
                      <span className="rounded bg-brand-500/20 px-1.5 py-0.5 font-medium text-brand-300">
                        Batch
                      </span>
                    )}
                    {item.volume && (
                      <span className="rounded bg-neutral-800 px-1.5 py-0.5 text-neutral-300">
                        Vol. {item.volume}
                      </span>
                    )}
                    {item.chapter && (
                      <span className="rounded bg-neutral-800 px-1.5 py-0.5 text-neutral-300">
                        Ch. {item.chapter}
                      </span>
                    )}
                    {item.format && (
                      <span className="rounded bg-neutral-800 px-1.5 py-0.5 uppercase text-neutral-400">
                        {item.format}
                      </span>
                    )}
                    {item.disregarded && (
                      <span className="rounded bg-amber-500/15 px-1.5 py-0.5 text-amber-300">
                        Unsupported / Non-Manga
                      </span>
                    )}
                    {item.large && (
                      <span className="rounded bg-amber-500/15 px-1.5 py-0.5 text-amber-300">
                        Large Upload · Hidden From Users
                      </span>
                    )}
                    {item.p2pState && (
                      <span className="rounded bg-emerald-500/20 px-1.5 py-0.5 font-medium text-emerald-300">
                        P2P: {item.p2pState}
                      </span>
                    )}
                    {item.debridCached === true && (
                      <span className="rounded bg-sky-500/20 px-1.5 py-0.5 font-medium text-sky-300">
                        Debrid Cached
                      </span>
                    )}
                    {item.debridCached === false && (
                      <span className="rounded bg-neutral-800 px-1.5 py-0.5 text-neutral-500">
                        Not Cached
                      </span>
                    )}
                    {item.inspected ? (
                      <span className="inline-flex items-center gap-1 rounded bg-emerald-500/15 px-1.5 py-0.5 text-emerald-300">
                        <CheckCircle2 className="h-3 w-3" />
                        Inspected
                      </span>
                    ) : item.inCatalog ? (
                      <span className="rounded bg-neutral-800 px-1.5 py-0.5 text-neutral-300">
                        In Catalog
                      </span>
                    ) : null}
                    {item.matched ? (
                      <span className="inline-flex items-center gap-1 rounded border border-[#02A9FF]/30 bg-[#152232] px-1.5 py-0.5 text-sky-300">
                        <img src={ANILIST_LOGO_URL} alt="AniList" className="h-3 w-3" />
                        {item.seriesId.replace(/^al:/, "")}
                      </span>
                    ) : (
                      <span className="rounded bg-neutral-800/80 px-1.5 py-0.5 text-neutral-400">
                        Indexer Fallback
                      </span>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-3 text-xs text-neutral-400">
                    <span>{item.sizeLabel || fmtBytes(item.size)}</span>
                    <span className={item.seeders > 0 ? "text-emerald-400" : "text-neutral-500"}>
                      {item.seeders} seed{item.seeders === 1 ? "" : "s"}
                    </span>
                    <span>{item.leechers} leech</span>
                    <span>{item.completed} done</span>
                    <span>{fmtDate(item.publishedAt)}</span>
                  </div>
                </div>

                {/* Actions */}
                <div className="flex shrink-0 flex-col items-end gap-2">
                  <div className="flex flex-wrap items-center justify-end gap-2">
                    <button
                      type="button"
                      disabled={isBusy || downloadingHash === item.infoHash || isBulkRunning || item.large}
                      onClick={() => void handleDownloadTorrent(item)}
                      title={
                        item.large
                          ? "Large uploads are hidden from user views and cannot be downloaded"
                          : "Import and download entire torrent to local storage (pinned)"
                      }
                      className="inline-flex items-center gap-1.5 rounded-lg border border-emerald-500/40 bg-emerald-600/20 px-2.5 py-1.5 text-xs font-medium text-emerald-200 hover:bg-emerald-600/35 disabled:opacity-50"
                    >
                      {downloadingHash === item.infoHash ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Download className="h-3.5 w-3.5" />
                      )}
                      Download
                    </button>

                    {item.inspected ? (
                      <button
                        type="button"
                        disabled={isBusy || downloadingHash === item.infoHash || isBulkRunning}
                        onClick={() => void handleImport(item)}
                        title="Re-inspect torrent files in place"
                        className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs font-medium text-neutral-300 hover:border-neutral-500 hover:text-neutral-100 disabled:opacity-50"
                      >
                        {isBusy ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <RefreshCw className="h-3.5 w-3.5" />
                        )}
                        Re-inspect
                      </button>
                    ) : (
                      <button
                        type="button"
                        disabled={isBusy || downloadingHash === item.infoHash || isBulkRunning}
                        onClick={() => void handleImport(item)}
                        title="Import and inspect torrent"
                        className="inline-flex items-center gap-1.5 rounded-lg border border-brand-500/40 bg-brand-600/20 px-2.5 py-1.5 text-xs font-medium text-brand-200 hover:bg-brand-600/35 disabled:opacity-50"
                      >
                        {isBusy ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <FileSearch className="h-3.5 w-3.5" />
                        )}
                        Import
                      </button>
                    )}
                  </div>

                  {(firstRelease || canOpenSeries || item.normalizedTitle) && (
                    <div className="flex flex-wrap items-center justify-end gap-2">
                      {firstRelease && (
                        <Link
                          to={buildAdminReadPath(firstRelease.releaseToken, {
                            seriesId: item.seriesId,
                          })}
                          state={buildReaderNavState({
                            backTo: currentRoute,
                            chapterLabel: fmtReleaseChapterLabel(firstRelease),
                          })}
                          className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
                        >
                          <BookOpen className="h-3.5 w-3.5" />
                          Read
                        </Link>
                      )}

                      {canOpenSeries && (
                        <Link
                          to={buildSeriesPath(
                            item.seriesId,
                            item.category ? { category: item.category } : {},
                            "admin",
                          )}
                          state={{ from: currentRoute }}
                          title="Open series page"
                          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                        >
                          <FolderOpen className="h-3.5 w-3.5" />
                          Open Series
                        </Link>
                      )}

                      {item.normalizedTitle && (
                        <Link
                          to={`/admin/library?${new URLSearchParams({
                            norm: item.normalizedTitle,
                          }).toString()}`}
                          title="Map normalized title to an AniList manga"
                          className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2 py-1.5 text-xs text-neutral-300 hover:border-neutral-500"
                        >
                          <Link2 className="h-3.5 w-3.5" />
                          Map
                        </Link>
                      )}
                    </div>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      {/* Bottom Pagination */}
      {!loading && visibleItems.length > 0 && paginationBar}
    </div>
  );
}

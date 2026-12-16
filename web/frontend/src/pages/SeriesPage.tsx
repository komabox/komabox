// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useParams, useSearchParams } from "react-router-dom";
import {
  ArrowLeft,
  BookOpen,
  Check,
  Download,
  Eye,
  FolderTree,
  Link2,
  List,
  Loader2,
  MoreVertical,
  RefreshCw,
  Search,
  Terminal,
} from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import {
  ReleaseFilesList,
  TorrentGroupsList,
  TorrentSortSelect,
} from "../components/TorrentGroupsList";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtCategory, fmtReleaseChapterLabel } from "../lib/format";
import { groupReleasesByTorrent, type TorrentGroup, type TorrentSortBy } from "../lib/releaseGrouping";
import { useSeriesData } from "../lib/seriesData";
import { useBackNavigation } from "../lib/useBackNavigation";
import { useSeriesViewMode } from "../lib/useSeriesViewMode";
import { useWebReaderDownscale } from "../lib/useWebReaderPrefs";
import type { ReleaseItem } from "../types/api";

export function SeriesPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const location = useLocation();
  const { overview, notify, capabilities } = useApp();
  const [downscale, setDownscale] = useWebReaderDownscale();
  const [searchParams, setSearchParams] = useSearchParams();
  const backTo = (location.state as { from?: string } | null)?.from || "/admin/browse";
  const goBack = useBackNavigation("/admin/browse");

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";

  const [actionsOpen, setActionsOpen] = useState(false);
  const actionsRef = useRef<HTMLDivElement | null>(null);
  const [downloadingKeys, setDownloadingKeys] = useState<Record<string, boolean>>({});
  const [sortBy, setSortBy] = useState<TorrentSortBy>("published");
  const { viewMode, setViewMode, showAllFiles, setShowAllFiles } = useSeriesViewMode();

  const {
    detail,
    releases,
    loadingDetail,
    loadingReleases,
    discovering,
    hasDownloading,
    fetchReleases,
  } = useSeriesData({
    seriesId: decodedId,
    view: viewMode === "torrents" ? "web" : showAllFiles ? "all" : "",
    uncached,
    category,
    onDetailError: (message) => notify(message, "error"),
    onReleasesError: (message) => notify(message, "error"),
    onDiscoverComplete: (sort, count) => {
      notify(
        `Indexer search (${sort}) finished — ${count} release${count === 1 ? "" : "s"}`,
        "info",
      );
    },
  });
  useDocumentTitle(detail?.title || "Series", "Komabox Admin");

  useEffect(() => {
    if (!actionsOpen) return;
    const onMouseDown = (e: MouseEvent) => {
      if (actionsRef.current && !actionsRef.current.contains(e.target as Node)) {
        setActionsOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setActionsOpen(false);
    };
    document.addEventListener("mousedown", onMouseDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onMouseDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [actionsOpen]);

  const torrentGroups = useMemo(
    () => groupReleasesByTorrent(releases, { sortBy }),
    [releases, sortBy],
  );

  const nyaaBaseUrl = (capabilities?.nyaaUrl || "").replace(/\/+$/, "");
  const defaultCategory = capabilities?.defaultCategory || "";
  const defaultCategoryLabel = defaultCategory ? fmtCategory(defaultCategory) : "";

  const startLocalDownload = useCallback(
    async (
      busyKey: string,
      payload: { infoHash?: string; releaseToken?: string; allFiles?: boolean },
      label: string,
    ) => {
      setDownloadingKeys((prev) => ({ ...prev, [busyKey]: true }));
      try {
        const res = await apiJSON<{ status: string; source?: string }>("/admin/api/downloads", {
          method: "POST",
          body: JSON.stringify({ ...payload, pinned: true }),
        });
        const via = res.source === "debrid" ? "Debrid" : "P2P";
        notify(`Queued ${label} for local download via ${via} (pinned)`, "success");
        await fetchReleases({ silent: true });
      } catch (err) {
        notify(err instanceof Error ? err.message : `Failed to start download for ${label}`, "error");
      } finally {
        setDownloadingKeys((prev) => {
          const next = { ...prev };
          delete next[busyKey];
          return next;
        });
      }
    },
    [fetchReleases, notify],
  );

  const updateFilter = (key: string, val: string) => {
    const next = new URLSearchParams(searchParams);
    if (val) next.set(key, val);
    else next.delete(key);
    setSearchParams(next, { replace: true });
  };

  const readerQS = useMemo(() => {
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (decodedId) qs.set("series", decodedId);
    if (category) qs.set("category", category);
    // Match the file list the reader was opened from: the Files tab uses the
    // filtered default, while "Show all files" and the torrents view use all.
    if (viewMode === "torrents" || showAllFiles) qs.set("view", "all");
    const s = qs.toString();
    return s ? `?${s}` : "";
  }, [uncached, decodedId, category, viewMode, showAllFiles]);

  const renderTorrentActions = (g: TorrentGroup) => {
    if (!g.infoHash || (g.totalCount > 0 && g.localCount >= g.totalCount)) {
      return null;
    }
    const busyKey = `torrent:${g.infoHash}`;
    const isBusy = Boolean(downloadingKeys[busyKey]);
    return (
      <button
        type="button"
        disabled={isBusy}
        onClick={() =>
          void startLocalDownload(
            busyKey,
            { infoHash: g.infoHash, allFiles: true },
            "entire torrent",
          )
        }
        title="Download entire torrent to local storage (pinned)"
        className="inline-flex items-center gap-1 rounded-lg border border-emerald-500/40 bg-emerald-600/20 px-2.5 py-1.5 text-xs font-medium text-emerald-200 hover:bg-emerald-600/35 disabled:opacity-50"
      >
        {isBusy ? (
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
        ) : (
          <Download className="h-3.5 w-3.5" />
        )}
        Download All
      </button>
    );
  };

  const renderFileActions = (r: ReleaseItem) => {
    const busyKey = `file:${r.releaseToken}`;
    const isBusy = Boolean(downloadingKeys[busyKey]);
    const isDownloading = r.availability === "downloading";
    return (
      <>
        {r.availability !== "local" && (
          <button
            type="button"
            disabled={isBusy || isDownloading}
            onClick={() =>
              void startLocalDownload(
                busyKey,
                { releaseToken: r.releaseToken },
                r.title || "file",
              )
            }
            title="Download this file to local storage (pinned)"
            className="inline-flex items-center gap-1 rounded-lg border border-emerald-500/40 bg-emerald-600/20 px-2.5 py-1.5 text-xs font-medium text-emerald-200 hover:bg-emerald-600/35 disabled:opacity-50"
          >
            {isBusy || isDownloading ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Download className="h-3.5 w-3.5" />
            )}
            {isDownloading ? "Downloading" : "Download"}
          </button>
        )}
        <Link
          to={`/admin/reader/${encodeURIComponent(r.releaseToken)}${readerQS}`}
          state={{
            backTo: `${location.pathname}${location.search}`,
            browseFrom: backTo,
            chapterLabel: fmtReleaseChapterLabel(r),
            seriesTitle: detail?.title,
          }}
          className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
        >
          <BookOpen className="h-3.5 w-3.5" />
          Read
        </Link>
        {overview && (
          <Link
            to={`/admin/explorer?${new URLSearchParams({
              endpoint: "pages",
              releaseToken: r.releaseToken,
              uncached,
            }).toString()}`}
            title="Pages JSON"
            aria-label="Pages JSON"
            className="inline-flex items-center rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <Terminal className="h-3.5 w-3.5" />
          </Link>
        )}
      </>
    );
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          onClick={goBack}
          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          Back
        </button>

        {overview && (
          <div className="relative" ref={actionsRef}>
            <button
              type="button"
              onClick={() => setActionsOpen((open) => !open)}
              aria-label="Series actions"
              aria-expanded={actionsOpen}
              title="Series actions"
              className="inline-flex h-8 w-8 items-center justify-center rounded-lg border border-neutral-700 bg-neutral-800 p-0 text-neutral-200 hover:border-neutral-500"
            >
              <MoreVertical className="h-3.5 w-3.5" />
            </button>
            {actionsOpen && (
              <div className="absolute right-0 z-40 mt-2 w-56 rounded-lg border border-neutral-700 bg-neutral-900 p-1 shadow-xl">
                <button
                  type="button"
                  onClick={() => setDownscale(!downscale)}
                  aria-pressed={downscale}
                  title="Request downscaled WebP pages (max 1080px wide) for web reading"
                  className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-left text-xs text-neutral-200 hover:bg-neutral-800"
                >
                  <span
                    className={`flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded border ${
                      downscale
                        ? "border-brand-500 bg-brand-500/20 text-brand-200"
                        : "border-neutral-600 bg-neutral-900 text-transparent"
                    }`}
                  >
                    <Check className="h-3 w-3" />
                  </span>
                  Downscale Images
                </button>
                {detail && (
                  <>
                    <Link
                      to={`/admin/indexer?${new URLSearchParams({
                        q: detail.title || detail.normalizedKey || "",
                        ...(category ? { category } : {}),
                        sort: "seeders",
                        page: "1",
                      }).toString()}`}
                      onClick={() => setActionsOpen(false)}
                      className="flex items-center gap-2 rounded-md px-3 py-2 text-xs text-neutral-200 hover:bg-neutral-800"
                    >
                      <Search className="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                      Deep Search Indexer
                    </Link>
                    <Link
                      to={`/admin/library?${new URLSearchParams({
                        norm: detail.normalizedKey || "",
                        anilistId: detail.anilistId ? String(detail.anilistId) : "",
                        cover: detail.coverUrl || "",
                      }).toString()}`}
                      onClick={() => setActionsOpen(false)}
                      className="flex items-center gap-2 rounded-md px-3 py-2 text-xs text-neutral-200 hover:bg-neutral-800"
                    >
                      <Link2 className="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                      Override Mapping
                    </Link>
                  </>
                )}
                <Link
                  to={`/admin/explorer?${new URLSearchParams({ endpoint: "manga", seriesId: decodedId }).toString()}`}
                  onClick={() => setActionsOpen(false)}
                  className="flex items-center gap-2 rounded-md px-3 py-2 text-xs text-neutral-200 hover:bg-neutral-800"
                >
                  <Terminal className="h-3.5 w-3.5 shrink-0 text-neutral-400" />
                  Series JSON
                </Link>
              </div>
            )}
          </div>
        )}
      </div>

      <SeriesDetailCard
        detail={detail}
        loading={loadingDetail}
        showAdminBadges
        discovering={discovering}
        discoverDisabled={loadingReleases}
        onDiscover={(sort) => void fetchReleases({ discoverSort: sort, forceRefresh: true })}
      />

      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <h3 className="text-sm font-semibold text-neutral-100">
              Related Torrents ({torrentGroups.length}) · Releases ({releases.length})
            </h3>
            {hasDownloading && (
              <span className="inline-flex items-center gap-1 rounded-full bg-sky-500/15 px-2 py-0.5 text-[11px] text-sky-300">
                <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-sky-400" />
                Live progress
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <div
              className="inline-flex items-center overflow-hidden rounded-md border border-neutral-700 bg-neutral-950 text-xs"
              role="group"
              aria-label="View mode"
            >
              <button
                type="button"
                onClick={() => setViewMode("torrents")}
                className={`inline-flex items-center gap-1 px-2.5 py-1 transition-colors ${
                  viewMode === "torrents"
                    ? "bg-brand-600/80 font-medium text-white"
                    : "text-neutral-300 hover:bg-neutral-800/70 hover:text-neutral-100"
                }`}
              >
                <FolderTree className="h-3 w-3" />
                Torrents
              </button>
              <button
                type="button"
                onClick={() => setViewMode("files")}
                className={`inline-flex items-center gap-1 border-l border-neutral-700 px-2.5 py-1 transition-colors ${
                  viewMode === "files"
                    ? "bg-brand-600/80 font-medium text-white"
                    : "text-neutral-300 hover:bg-neutral-800/70 hover:text-neutral-100"
                }`}
              >
                <List className="h-3 w-3" />
                Files
              </button>
            </div>
            {viewMode === "files" && (
              <button
                type="button"
                onClick={() => setShowAllFiles(!showAllFiles)}
                title="Show all releases including duplicates, chapters, and unseeded items"
                className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs transition-colors ${
                  showAllFiles
                    ? "border-brand-500/50 bg-brand-500/20 font-medium text-brand-200"
                    : "border-neutral-700 bg-neutral-800 text-neutral-300 hover:border-neutral-500 hover:text-neutral-100"
                }`}
              >
                <Eye className="h-3 w-3" />
                Show All
              </button>
            )}
            {viewMode === "torrents" && (
              <TorrentSortSelect value={sortBy} onChange={setSortBy} />
            )}
            <label className="inline-flex items-center gap-1.5 rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs">
              <span className="text-neutral-400">Policy</span>
              <select
                value={uncached}
                onChange={(e) => updateFilter("uncached", e.target.value)}
                aria-label="Filter by uncached policy"
                className="bg-transparent text-neutral-200 outline-none"
              >
                <option value="" className="bg-neutral-900 text-neutral-200">
                  Default
                </option>
                <option value="p2p" className="bg-neutral-900 text-neutral-200">
                  P2P Fallback
                </option>
                <option value="debrid" className="bg-neutral-900 text-neutral-200">
                  Debrid-Only
                </option>
                <option value="hide" className="bg-neutral-900 text-neutral-200">
                  Hide Uncached
                </option>
              </select>
            </label>
            <label className="inline-flex items-center gap-1.5 rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs">
              <span className="text-neutral-400">Category</span>
              <select
                value={category}
                onChange={(e) => updateFilter("category", e.target.value)}
                aria-label="Filter by category"
                className="bg-transparent text-neutral-200 outline-none"
              >
                <option value="" className="bg-neutral-900 text-neutral-200">
                  {defaultCategoryLabel ? `Default (${defaultCategoryLabel})` : "Default"}
                </option>
                <option value="3_0" className="bg-neutral-900 text-neutral-200">
                  All Literature
                </option>
                <option value="3_1" className="bg-neutral-900 text-neutral-200">
                  English
                </option>
                <option value="3_2" className="bg-neutral-900 text-neutral-200">
                  Non-English
                </option>
                <option value="3_3" className="bg-neutral-900 text-neutral-200">
                  Raw
                </option>
              </select>
            </label>
            <button
              type="button"
              onClick={() => void fetchReleases({ forceRefresh: true })}
              disabled={loadingReleases || discovering}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
            >
              <RefreshCw
                className={`h-3 w-3 ${loadingReleases && !discovering ? "animate-spin" : ""}`}
              />
              Reload
            </button>
            {overview && (
              <Link
                to={`/admin/explorer?${new URLSearchParams({
                  endpoint: "releases",
                  seriesId: decodedId,
                  uncached,
                  category,
                }).toString()}`}
                title="Releases JSON"
                aria-label="Releases JSON"
                className="inline-flex items-center rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
              >
                <Terminal className="h-3 w-3" />
              </Link>
            )}
          </div>
        </div>

        {loadingReleases && releases.length === 0 ? (
          <div className="text-sm text-neutral-400">Expanding releases...</div>
        ) : viewMode === "files" ? (
          <ReleaseFilesList
            releases={releases}
            dimmed={loadingReleases}
            emptyMessage="No releases match the current filter/policy."
            renderFileActions={renderFileActions}
          />
        ) : (
          <TorrentGroupsList
            groups={torrentGroups}
            dimmed={loadingReleases}
            nyaaBaseUrl={nyaaBaseUrl}
            showTorrentActions
            emptyMessage="No releases match the current filter/policy."
            renderTorrentActions={renderTorrentActions}
            renderFileActions={renderFileActions}
          />
        )}
      </div>
    </div>
  );
}

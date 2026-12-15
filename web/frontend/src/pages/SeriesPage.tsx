// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useParams, useSearchParams } from "react-router-dom";
import {
  ArrowLeft,
  BookOpen,
  Check,
  Download,
  Link2,
  Loader2,
  MoreVertical,
  Search,
  Terminal,
} from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import {
  SeriesTorrentsCard,
  useSeriesViewMode,
  type DiscoverSort,
} from "../components/SeriesTorrentsCard";
import { groupReleasesByTorrent, type TorrentSortBy } from "../components/TorrentGroupsList";
import { useApp } from "../context/AppContext";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, peekCachedJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtReleaseChapterLabel } from "../lib/format";
import { useBackNavigation } from "../lib/useBackNavigation";
import { useWebReaderDownscale } from "../lib/useWebReaderPrefs";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

export function SeriesPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const location = useLocation();
  const { overview, notify } = useApp();
  const [downscale, setDownscale] = useWebReaderDownscale();
  const [searchParams, setSearchParams] = useSearchParams();
  const backTo = (location.state as { from?: string } | null)?.from || "/admin/browse";
  const goBack = useBackNavigation("/admin/browse");

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";

  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  useDocumentTitle(detail?.title || "Series", "Komabox Admin");
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [actionsOpen, setActionsOpen] = useState(false);
  const actionsRef = useRef<HTMLDivElement | null>(null);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);
  const [discovering, setDiscovering] = useState(false);
  const [downloadingKeys, setDownloadingKeys] = useState<Record<string, boolean>>({});
  const [sortBy, setSortBy] = useState<TorrentSortBy>("published");
  const { viewMode, setViewMode, showAllFiles, setShowAllFiles } = useSeriesViewMode();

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

  const detailEndpoint = useMemo(
    () => `/api/v1/manga/${encodeURIComponent(decodedId)}`,
    [decodedId],
  );

  const releasesEndpoint = useMemo(() => {
    const qs = new URLSearchParams();
    if (viewMode === "torrents") {
      qs.set("view", "web");
    } else if (showAllFiles) {
      qs.set("view", "all");
    }
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const s = qs.toString();
    return `/api/v1/manga/${encodeURIComponent(decodedId)}/releases${s ? `?${s}` : ""}`;
  }, [decodedId, viewMode, showAllFiles, uncached, category]);

  useEffect(() => {
    let cancelled = false;
    const cached = peekCachedJSON<SeriesDetail>(detailEndpoint);
    if (cached) {
      setDetail(cached);
      setLoadingDetail(false);
    } else {
      setLoadingDetail(true);
    }
    apiJSON<SeriesDetail>(detailEndpoint, { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS })
      .then((res) => {
        if (!cancelled) setDetail(res);
      })
      .catch((err) => {
        if (!cancelled && !cached) {
          notify(err instanceof Error ? err.message : "Failed to load series", "error");
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingDetail(false);
      });
    return () => {
      cancelled = true;
    };
  }, [detailEndpoint, notify]);

  const fetchReleases = useCallback(
    async (silent: boolean, discoverSort?: DiscoverSort, forceRefresh = false) => {
      const bypass = Boolean(discoverSort || forceRefresh || silent);
      const cached = !bypass ? peekCachedJSON<ReleasesResponse>(releasesEndpoint) : undefined;
      if (cached) {
        setReleases(cached.releases || []);
        setLoadingReleases(false);
      } else if (!silent) {
        setLoadingReleases(true);
      }
      if (discoverSort) setDiscovering(true);
      try {
        let url = releasesEndpoint;
        if (discoverSort) {
          const sep = url.includes("?") ? "&" : "?";
          url = `${url}${sep}discover=${encodeURIComponent(discoverSort)}`;
        }
        const res = await apiJSON<ReleasesResponse>(url, {
          cacheTtlMs: bypass ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
          bypassCache: bypass,
        });
        const nextReleases = res.releases || [];
        setReleases(nextReleases);
        if (discoverSort) {
          notify(
            `Indexer search (${discoverSort}) finished — ${nextReleases.length} release${nextReleases.length === 1 ? "" : "s"}`,
            "info",
          );
        }
      } catch (err) {
        if (!silent && !cached) {
          notify(err instanceof Error ? err.message : "Failed to load releases", "error");
        }
      } finally {
        setLoadingReleases(false);
        if (discoverSort) setDiscovering(false);
      }
    },
    [releasesEndpoint, notify],
  );

  useEffect(() => {
    void fetchReleases(false);
  }, [fetchReleases]);

  // Auto-refresh releases when any release is actively downloading.
  const hasDownloading = useMemo(
    () => releases.some((r) => r.availability === "downloading"),
    [releases],
  );

  const torrentGroups = useMemo(
    () => groupReleasesByTorrent(releases, { sortBy }),
    [releases, sortBy],
  );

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
        await fetchReleases(true);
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

  useEffect(() => {
    if (!hasDownloading) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void fetchReleases(true);
      }
    }, 3000);
    return () => window.clearInterval(id);
  }, [hasDownloading, fetchReleases]);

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
                  Downscale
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
                      to={`/admin/mappings?${new URLSearchParams({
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
        onDiscover={(sort) => void fetchReleases(false, sort, true)}
      />

      <SeriesTorrentsCard
        groups={torrentGroups}
        releases={releases}
        releaseCount={releases.length}
        loading={loadingReleases}
        discovering={discovering}
        hasDownloading={hasDownloading}
        viewMode={viewMode}
        onViewModeChange={setViewMode}
        showAllFiles={showAllFiles}
        onShowAllFilesChange={setShowAllFiles}
        sortBy={sortBy}
        onSortChange={setSortBy}
        uncached={uncached}
        onUncachedChange={(value) => updateFilter("uncached", value)}
        category={category}
        onCategoryChange={(value) => updateFilter("category", value)}
        onReload={() => void fetchReleases(false, undefined, true)}
        emptyMessage="No releases match the current filter/policy."
        renderTorrentActions={(g) => {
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
        }}
        renderFileActions={(r) => {
          const busyKey = `file:${r.releaseToken}`;
          const isBusy = Boolean(downloadingKeys[busyKey]);
          const isDownloading = r.availability === "downloading";
          return (
            <>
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
                Read / Stream
              </Link>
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
        }}
        extraControls={
          overview ? (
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
          ) : null
        }
      />
    </div>
  );
}

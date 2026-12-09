// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, BookOpen, Link2, Search, Terminal } from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import {
  SeriesTorrentsCard,
  useSeriesViewMode,
  type DiscoverSort,
} from "../components/SeriesTorrentsCard";
import { groupReleasesByTorrent, type TorrentSortBy } from "../components/TorrentGroupsList";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

export function SeriesPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const location = useLocation();
  const navigate = useNavigate();
  const { overview, notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const backTo = (location.state as { from?: string } | null)?.from || "/admin/browse";

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";

  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);
  const [discovering, setDiscovering] = useState(false);
  const [sortBy, setSortBy] = useState<TorrentSortBy>("published");
  const { viewMode, setViewMode, showAllFiles, setShowAllFiles } = useSeriesViewMode();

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
    setLoadingDetail(true);
    apiJSON<SeriesDetail>(`/api/v1/manga/${encodeURIComponent(decodedId)}`)
      .then((res) => {
        if (!cancelled) setDetail(res);
      })
      .catch((err) => {
        if (!cancelled) {
          notify(err instanceof Error ? err.message : "Failed to load series", "error");
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingDetail(false);
      });
    return () => {
      cancelled = true;
    };
  }, [decodedId, notify]);

  const fetchReleases = useCallback(
    async (silent: boolean, discoverSort?: DiscoverSort) => {
      if (!silent) setLoadingReleases(true);
      if (discoverSort) setDiscovering(true);
      try {
        let url = releasesEndpoint;
        if (discoverSort) {
          const sep = url.includes("?") ? "&" : "?";
          url = `${url}${sep}discover=${encodeURIComponent(discoverSort)}`;
        }
        const res = await apiJSON<ReleasesResponse>(url);
        const nextReleases = res.releases || [];
        setReleases(nextReleases);
        if (discoverSort) {
          notify(
            `Indexer search (${discoverSort}) finished — ${nextReleases.length} release${nextReleases.length === 1 ? "" : "s"}`,
            "info",
          );
        }
      } catch (err) {
        if (!silent) {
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
    setSearchParams(next);
  };

  const readerQS = useMemo(() => {
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (decodedId) qs.set("series", decodedId);
    const s = qs.toString();
    return s ? `?${s}` : "";
  }, [uncached, decodedId]);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          onClick={() => navigate(backTo)}
          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          Back
        </button>

        {overview && (
          <div className="flex flex-wrap gap-2">
            {detail && (
              <>
                <Link
                  to={`/admin/indexer?${new URLSearchParams({
                    q: detail.title || detail.normalizedKey || "",
                    ...(category ? { category } : {}),
                    sort: "seeders",
                    page: "1",
                  }).toString()}`}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                >
                  <Search className="h-3.5 w-3.5" />
                  Deep Search Indexer
                </Link>
                <Link
                  to={`/admin/mappings?${new URLSearchParams({
                    norm: detail.normalizedKey || "",
                    anilistId: detail.anilistId ? String(detail.anilistId) : "",
                    cover: detail.coverUrl || "",
                  }).toString()}`}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                >
                  <Link2 className="h-3.5 w-3.5" />
                  Override Mapping
                </Link>
              </>
            )}
            <Link
              to={`/admin/explorer?${new URLSearchParams({ endpoint: "manga", seriesId: decodedId }).toString()}`}
              className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
            >
              <Terminal className="h-3.5 w-3.5" />
              Series JSON
            </Link>
          </div>
        )}
      </div>

      <SeriesDetailCard
        detail={detail}
        loading={loadingDetail}
        showAdminBadges
        discovering={discovering}
        discoverDisabled={loadingReleases}
        onDiscover={(sort) => void fetchReleases(false, sort)}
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
        onReload={() => void fetchReleases(false)}
        emptyMessage="No releases match the current filter/policy."
        renderFileActions={(r) => (
          <>
            <Link
              to={`/admin/reader/${encodeURIComponent(r.releaseToken)}${readerQS}`}
              state={{
                backTo: `${location.pathname}${location.search}`,
                browseFrom: backTo,
              }}
              className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
            >
              <BookOpen className="h-3.5 w-3.5" />
              Read / Stream
            </Link>
            {overview && (
              <Link
                to={`/admin/explorer?${new URLSearchParams({
                  endpoint: "pages",
                  releaseToken: r.releaseToken,
                  uncached,
                }).toString()}`}
                className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
              >
                Pages JSON
              </Link>
            )}
          </>
        )}
        extraControls={
          overview ? (
            <Link
              to={`/admin/explorer?${new URLSearchParams({
                endpoint: "releases",
                seriesId: decodedId,
                uncached,
                category,
              }).toString()}`}
              className="rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
            >
              JSON
            </Link>
          ) : null
        }
      />
    </div>
  );
}

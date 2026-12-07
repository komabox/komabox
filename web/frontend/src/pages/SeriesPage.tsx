import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, BookOpen, Link2, RefreshCw, Terminal } from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import {
  groupReleasesByTorrent,
  TorrentGroupsList,
  TorrentSortSelect,
  type TorrentSortBy,
} from "../components/TorrentGroupsList";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

export function SeriesPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const navigate = useNavigate();
  const { overview, notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";

  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);
  const [sortBy, setSortBy] = useState<TorrentSortBy>("published");

  const releasesEndpoint = useMemo(() => {
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const s = qs.toString();
    return `/api/v1/manga/${encodeURIComponent(decodedId)}/releases${s ? `?${s}` : ""}`;
  }, [decodedId, uncached, category]);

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
    async (silent: boolean) => {
      if (!silent) setLoadingReleases(true);
      try {
        const res = await apiJSON<ReleasesResponse>(releasesEndpoint);
        setReleases(res.releases || []);
      } catch (err) {
        if (!silent) {
          notify(err instanceof Error ? err.message : "Failed to load releases", "error");
        }
      } finally {
        setLoadingReleases(false);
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

  const readerQS = uncached ? `?uncached=${encodeURIComponent(uncached)}` : "";

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          onClick={() => navigate(-1)}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          Back
        </button>

        {overview && (
          <div className="flex flex-wrap gap-2">
            {detail && (
              <Link
                to={`/mappings?${new URLSearchParams({
                  norm: detail.normalizedKey || "",
                  anilistId: detail.anilistId ? String(detail.anilistId) : "",
                  cover: detail.coverUrl || "",
                }).toString()}`}
                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
              >
                <Link2 className="h-3.5 w-3.5" />
                Override Mapping
              </Link>
            )}
            <Link
              to={`/explorer?${new URLSearchParams({ endpoint: "manga", seriesId: decodedId }).toString()}`}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
            >
              <Terminal className="h-3.5 w-3.5" />
              Series JSON
            </Link>
          </div>
        )}
      </div>

      <SeriesDetailCard detail={detail} loading={loadingDetail} showAdminBadges />

      {/* Related Torrents & Releases Card */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <h3 className="text-sm font-semibold text-slate-100">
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
            <TorrentSortSelect value={sortBy} onChange={setSortBy} />
            <select
              value={uncached}
              onChange={(e) => updateFilter("uncached", e.target.value)}
              className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
            >
              <option value="">Policy: Server Default</option>
              <option value="p2p">Policy: P2P Fallback</option>
              <option value="debrid">Policy: Debrid-Only</option>
              <option value="hide">Policy: Hide Uncached</option>
            </select>
            <select
              value={category}
              onChange={(e) => updateFilter("category", e.target.value)}
              className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
            >
              <option value="">Category: All</option>
              <option value="3_1">English</option>
              <option value="3_0">All Literature</option>
              <option value="3_2">Non-English</option>
              <option value="3_3">Raw</option>
            </select>
            <button
              type="button"
              onClick={() => void fetchReleases(false)}
              className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
            >
              <RefreshCw className={`h-3 w-3 ${loadingReleases ? "animate-spin" : ""}`} />
              Reload
            </button>
            {overview && (
              <Link
                to={`/explorer?${new URLSearchParams({
                  endpoint: "releases",
                  seriesId: decodedId,
                  uncached,
                  category,
                }).toString()}`}
                className="rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
              >
                JSON
              </Link>
            )}
          </div>
        </div>

        {loadingReleases && releases.length === 0 ? (
          <div className="text-sm text-slate-400">Expanding releases...</div>
        ) : (
          <TorrentGroupsList
            groups={torrentGroups}
            dimmed={loadingReleases}
            emptyMessage="No releases match the current filter/policy."
            renderFileActions={(r) => (
              <>
                <Link
                  to={`/reader/${encodeURIComponent(r.releaseToken)}${readerQS}`}
                  className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-500"
                >
                  <BookOpen className="h-3.5 w-3.5" />
                  Read / Stream
                </Link>
                {overview && (
                  <Link
                    to={`/explorer?${new URLSearchParams({
                      endpoint: "pages",
                      releaseToken: r.releaseToken,
                      uncached,
                    }).toString()}`}
                    className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs text-slate-200 hover:border-slate-500"
                  >
                    Pages JSON
                  </Link>
                )}
              </>
            )}
          />
        )}
      </div>
    </div>
  );
}

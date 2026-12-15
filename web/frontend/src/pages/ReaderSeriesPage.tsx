// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, BookOpen, Eye, RefreshCw, Shield } from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import { ReleaseFilesList } from "../components/TorrentGroupsList";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, fetchHealthz } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { buildReadPath } from "../lib/readerPaths";
import { getReadingProgress } from "../lib/readingProgress";
import { useBackNavigation } from "../lib/useBackNavigation";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

export function ReaderSeriesPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const navigate = useNavigate();
  const goBack = useBackNavigation("/browse");
  const [searchParams, setSearchParams] = useSearchParams();
  const { accessToken, gateOpen } = useReaderAuth();

  const highlightedRelease = searchParams.get("release")?.trim() || "";
  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";
  const view = searchParams.get("view") || "";
  const showAll = view === "all" || view === "web";

  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  useDocumentTitle(detail?.title || "");
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [releasesError, setReleasesError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [showAdminLink, setShowAdminLink] = useState(false);
  const progress = getReadingProgress(decodedId);

  const detailEndpoint = useMemo(
    () => `/api/v1/manga/${encodeURIComponent(decodedId)}`,
    [decodedId],
  );

  const releasesEndpoint = useMemo(() => {
    const qs = new URLSearchParams();
    if (showAll) qs.set("view", "all");
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const s = qs.toString();
    return `/api/v1/manga/${encodeURIComponent(decodedId)}/releases${s ? `?${s}` : ""}`;
  }, [decodedId, showAll, uncached, category]);

  useEffect(() => {
    if (gateOpen) return;
    let cancelled = false;
    void fetchHealthz({ accessTokenOnly: true }).then((h) => {
      if (cancelled || !h) return;
      const mode = h.seriesAdminMode || "show";
      if (mode === "admin") {
        navigate(`/admin/series/${encodeURIComponent(decodedId)}`, { replace: true });
        return;
      }
      setShowAdminLink(mode === "show" && Boolean(h.adminEnabled));
    });
    return () => {
      cancelled = true;
    };
  }, [accessToken, decodedId, gateOpen, navigate]);

  useEffect(() => {
    if (gateOpen) return;
    let cancelled = false;
    setLoadingDetail(true);
    setError(null);
    apiJSON<SeriesDetail>(detailEndpoint, {
      cacheTtlMs: reloadNonce > 0 ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
      bypassCache: reloadNonce > 0,
      accessTokenOnly: true,
    })
      .then((res) => {
        if (!cancelled) setDetail(res);
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "Failed to load manga details.");
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingDetail(false);
      });
    return () => {
      cancelled = true;
    };
  }, [detailEndpoint, reloadNonce, accessToken, gateOpen]);

  const fetchReleases = useCallback(
    async (silent: boolean) => {
      if (gateOpen) return;
      if (!silent) {
        setLoadingReleases(true);
        setReleasesError(null);
      }
      try {
        const res = await apiJSON<ReleasesResponse>(releasesEndpoint, {
          cacheTtlMs: silent ? 0 : reloadNonce > 0 ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
          bypassCache: reloadNonce > 0,
          accessTokenOnly: true,
        });
        setReleases(res.releases || []);
        setReleasesError(null);
      } catch (err) {
        if (!silent) {
          setReleasesError(err instanceof Error ? err.message : "Failed to load releases.");
        }
      } finally {
        if (!silent) setLoadingReleases(false);
      }
    },
    [releasesEndpoint, reloadNonce, accessToken, gateOpen],
  );

  useEffect(() => {
    void fetchReleases(false);
  }, [fetchReleases]);

  const hasDownloading = useMemo(
    () => releases.some((r) => r.availability === "downloading"),
    [releases],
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

  const toggleShowAll = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("token");
    if (showAll) next.delete("view");
    else next.set("view", "all");
    setSearchParams(next, { replace: true });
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
        {showAdminLink && (
          <Link
            to={`/admin/series/${encodeURIComponent(decodedId)}`}
            className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-800 bg-neutral-900/60 px-3 py-1.5 text-xs font-medium text-neutral-400 transition hover:border-neutral-700 hover:text-neutral-300"
          >
            <Shield className="h-3.5 w-3.5 text-neutral-500" />
            Admin View
          </Link>
        )}
      </div>

      {error ? (
        <div className="rounded-xl border border-red-500/30 bg-red-950/30 p-5 text-sm text-red-200">
          <p>{error}</p>
          <button
            type="button"
            onClick={() => setReloadNonce((n) => n + 1)}
            className="mt-3 inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-100 hover:bg-red-900/50"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            Retry
          </button>
        </div>
      ) : (
        <>
          <SeriesDetailCard detail={detail} loading={loadingDetail} />

          <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
            <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
              <h3 className="text-sm font-semibold text-neutral-100">
                Chapters &amp; Files ({releases.length})
              </h3>
              <button
                type="button"
                onClick={toggleShowAll}
                aria-pressed={showAll}
                className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs transition-colors ${
                  showAll
                    ? "border-brand-500/50 bg-brand-500/20 font-medium text-brand-200"
                    : "border-neutral-700 bg-neutral-800 text-neutral-300 hover:border-neutral-500 hover:text-neutral-100"
                }`}
              >
                <Eye className="h-3 w-3" />
                {showAll ? "Showing all files" : "Show all files"}
              </button>
            </div>

            {releasesError ? (
              <div className="rounded-lg border border-red-500/30 bg-red-950/30 p-4 text-sm text-red-200">
                <p>{releasesError}</p>
                <button
                  type="button"
                  onClick={() => void fetchReleases(false)}
                  className="mt-2 inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-100 hover:bg-red-900/50"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  Retry
                </button>
              </div>
            ) : loadingReleases ? (
              <div className="rounded-lg border border-dashed border-neutral-800 p-6 text-center text-sm text-neutral-400">
                Loading chapters…
              </div>
            ) : (
              <ReleaseFilesList
                releases={releases}
                highlightedRelease={highlightedRelease}
                emptyMessage="No releases match the current filter/policy."
                renderFileActions={(item: ReleaseItem) => {
                  const isCurrent = progress?.releaseToken === item.releaseToken;
                  return (
                    <Link
                      to={buildReadPath(item.releaseToken, {
                        seriesId: decodedId,
                        uncached,
                        category,
                        viewAll: showAll,
                        page: isCurrent ? progress.page : undefined,
                      })}
                      className="inline-flex items-center gap-1 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
                    >
                      <BookOpen className="h-3.5 w-3.5" />
                      {isCurrent ? "Continue" : "Read"}
                    </Link>
                  );
                }}
              />
            )}
          </section>
        </>
      )}
    </div>
  );
}

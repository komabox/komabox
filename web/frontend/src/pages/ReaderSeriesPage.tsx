// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Link, Navigate, useLocation, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, BookOpen, Eye, RefreshCw, Shield } from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import { ReleaseFilesList } from "../components/TorrentGroupsList";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtReleaseChapterLabel } from "../lib/format";
import { buildReaderNavState, buildReadPath, buildSeriesPath } from "../lib/readerHost";
import { getReadingProgress } from "../lib/readingProgress";
import { useSeriesData } from "../lib/seriesData";
import { useBackNavigation } from "../lib/useBackNavigation";
import type { ReleaseItem } from "../types/api";

export function ReaderSeriesPage() {
  const { seriesId = "" } = useParams();
  const location = useLocation();
  const goBack = useBackNavigation("/browse");
  const [searchParams, setSearchParams] = useSearchParams();
  const { gateOpen, capabilities } = useReaderAuth();
  const seriesAdminMode = capabilities?.seriesAdminMode || "show";
  const redirectToAdmin = seriesAdminMode === "admin";
  const showAdminLink = seriesAdminMode === "show" && Boolean(capabilities?.adminEnabled);

  const highlightedRelease = searchParams.get("release")?.trim() || "";
  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";
  const view = searchParams.get("view") || "";
  const showAll = view === "all" || view === "web";
  const progress = getReadingProgress(seriesId);

  const {
    detail,
    releases,
    showAllAvailable,
    loadingDetail,
    loadingReleases,
    detailError: error,
    releasesError,
    fetchReleases,
    reload,
  } = useSeriesData({
    seriesId,
    accessTokenOnly: true,
    view: showAll ? "all" : "",
    uncached,
    category,
    enabled: !gateOpen && !redirectToAdmin,
  });
  useDocumentTitle(detail?.title || "");

  const toggleShowAll = () => {
    const next = new URLSearchParams(searchParams);
    next.delete("token");
    if (showAll) next.delete("view");
    else next.set("view", "all");
    setSearchParams(next, { replace: true });
  };

  const adminSeriesPath = buildSeriesPath(seriesId, { uncached, category }, "admin");

  if (redirectToAdmin) {
    return <Navigate to={adminSeriesPath} replace />;
  }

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
            to={adminSeriesPath}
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
            onClick={reload}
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
              {showAllAvailable && (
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
              )}
            </div>

            {releasesError ? (
              <div className="rounded-lg border border-red-500/30 bg-red-950/30 p-4 text-sm text-red-200">
                <p>{releasesError}</p>
                <button
                  type="button"
                  onClick={() => void fetchReleases()}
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
                        seriesId,
                        uncached,
                        category,
                        viewAll: showAll,
                        page: isCurrent ? progress.page : undefined,
                      })}
                      state={buildReaderNavState({
                        backTo: `${location.pathname}${location.search}`,
                        chapterLabel: fmtReleaseChapterLabel(item),
                        seriesTitle: detail?.title,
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

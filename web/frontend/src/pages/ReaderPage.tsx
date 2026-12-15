// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useMemo } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, Files, Terminal } from "lucide-react";
import { Reader } from "komabox-reader";
import type { ChapterRef, ReaderHostActionEvent } from "komabox-reader";
import { useApp } from "../context/AppContext";
import { formatReaderTitle, useDocumentTitle } from "../lib/documentTitle";
import { canGoBackInApp } from "../lib/navigation";
import {
  READER_MESSAGES,
  useReaderExperience,
  type ReaderNavState,
} from "../lib/useReaderExperience";

export function ReaderPage() {
  const { releaseToken = "" } = useParams();
  const decodedToken = decodeURIComponent(releaseToken);
  const location = useLocation();
  const navigate = useNavigate();
  const { token, accessToken, notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const navState = location.state as ReaderNavState | null;

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";
  const seriesParam = searchParams.get("series") || "";
  const viewAll = searchParams.get("view") === "all" || searchParams.get("view") === "web";

  const experience = useReaderExperience({
    releaseToken: decodedToken,
    seriesParam,
    uncached,
    category,
    viewAll,
    pageParam: searchParams.has("page")
      ? Math.max(0, Number(searchParams.get("page") || "0") || 0)
      : null,
    apiToken: accessToken || token,
    navState,
    resumeFromProgress: false,
  });
  const { seriesId, seriesTitle, chapterLabel, labelReady, source, initialPage, recordPage } =
    experience;
  useDocumentTitle(formatReaderTitle(seriesTitle, chapterLabel), "Komabox Admin");

  const updatePageParam = useCallback(
    (page: number) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (page > 0) next.set("page", String(page));
          else next.delete("page");
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const toggleViewAll = useCallback(() => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (viewAll) next.delete("view");
        else next.set("view", "all");
        return next;
      },
      { replace: true },
    );
  }, [setSearchParams, viewAll]);

  const requestChapter = useCallback(
    (ref: ChapterRef) => {
      const qs = new URLSearchParams();
      if (seriesId) qs.set("series", seriesId);
      if (uncached) qs.set("uncached", uncached);
      if (category) qs.set("category", category);
      if (viewAll) qs.set("view", "all");
      const label = typeof ref.name === "string" && ref.name ? ref.name : undefined;
      navigate(`/admin/reader/${encodeURIComponent(ref.id)}${qs.size > 0 ? `?${qs}` : ""}`, {
        state: {
          ...(navState?.backTo ? { backTo: navState.backTo } : {}),
          ...(navState?.browseFrom ? { browseFrom: navState.browseFrom } : {}),
          ...(label ? { chapterLabel: label } : {}),
          ...(seriesTitle ? { seriesTitle } : {}),
        },
      });
    },
    [navigate, seriesId, seriesTitle, uncached, category, viewAll, navState?.backTo, navState?.browseFrom],
  );

  const goBack = () => {
    if (canGoBackInApp()) {
      navigate(-1);
      return;
    }
    if (navState?.backTo) {
      navigate(
        navState.backTo,
        navState.browseFrom ? { state: { from: navState.browseFrom } } : undefined,
      );
      return;
    }
    if (seriesId) {
      const qs = uncached ? `?uncached=${encodeURIComponent(uncached)}` : "";
      navigate(`/admin/series/${encodeURIComponent(seriesId)}${qs}`);
      return;
    }
    navigate("/admin/browse");
  };

  const bookHref = useMemo(() => {
    if (!seriesId) return undefined;
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const query = qs.toString();
    return `/admin/series/${encodeURIComponent(seriesId)}${query ? `?${query}` : ""}`;
  }, [seriesId, uncached, category]);

  const openBookDetails = useCallback(
    (event: ReaderHostActionEvent) => {
      if (!bookHref) return;
      event.preventDefault();
      navigate(bookHref);
    },
    [navigate, bookHref],
  );

  return (
    <div className="flex h-[calc(100dvh-1.5rem)] min-h-[520px] flex-col gap-3 sm:h-[calc(100dvh-2.5rem)]">
      {/* Top Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-neutral-800 bg-neutral-900/90 px-3.5 py-2.5">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            onClick={goBack}
            className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            Back
          </button>
          <div>
            <h2 className="text-sm font-semibold text-neutral-100">
              {seriesTitle || "Stream Reader"}
            </h2>
            {chapterLabel && <div className="truncate text-[11px] text-neutral-400">{chapterLabel}</div>}
            {uncached && (
              <div className="truncate text-[11px] text-neutral-400">uncached: {uncached}</div>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={toggleViewAll}
            aria-pressed={viewAll}
            title={
              viewAll
                ? "Showing all files in Files. Click to match the Files list."
                : "Show all files in Files, including chapters and duplicates."
            }
            className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs ${
              viewAll
                ? "border-brand-500/50 bg-brand-500/20 text-brand-200 hover:bg-brand-500/30"
                : "border-neutral-700 bg-neutral-800 text-neutral-200 hover:border-neutral-500"
            }`}
          >
            <Files className="h-3 w-3" />
            {viewAll ? "All files shown in Files" : "Show all files in Files"}
          </button>
          <Link
            to={`/admin/explorer?${new URLSearchParams({
              endpoint: "pages",
              releaseToken: decodedToken,
              uncached,
            }).toString()}`}
            title="Pages JSON"
            aria-label="Pages JSON"
            className="inline-flex items-center rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <Terminal className="h-3 w-3" />
          </Link>
        </div>
      </div>

      {/* Reader viewport — the library fills its container and owns paging,
          strip mode, RTL, settings, keyboard, fullscreen, and placeholder UI. */}
      <div className="min-h-0 flex-1 overflow-hidden rounded-xl border border-neutral-800 bg-black/70">
        {labelReady ? (
          <Reader
            key={viewAll ? "all" : "files"}
            source={source}
            chapterId={decodedToken}
            initialPage={initialPage}
            theme="dark"
            messages={READER_MESSAGES}
            pollIntervalMs={2500}
            onPageChange={(page) => {
              updatePageParam(page);
              recordPage(page);
            }}
            onChapterRequest={requestChapter}
            bookHref={bookHref}
            onBook={bookHref ? openBookDetails : undefined}
            onNotify={(message, level) => notify(message, level)}
            onError={(error) => notify(error.message, "error")}
          />
        ) : (
          <div className="flex h-full items-center justify-center text-sm text-neutral-400">
            Loading chapter…
          </div>
        )}
      </div>
    </div>
  );
}

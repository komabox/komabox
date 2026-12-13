// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, Files, Terminal } from "lucide-react";
import { Reader } from "@erid3/komabox-reader";
import type { ChapterRef, ReaderChapter, ReaderSource } from "@erid3/komabox-reader";
import { createKomaboxSource } from "@erid3/komabox-reader/komabox";
import { useApp } from "../context/AppContext";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS } from "../lib/api";
import { fmtAvailability, fmtReleaseChapterLabel } from "../lib/format";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

/** Ascending reading order; volume-only releases follow numbered chapters. */
function chapterSortKey(release: ReleaseItem): number {
  if (release.chapterNumber >= 0) return release.chapterNumber;
  if (release.volumeNumber > 0) return release.volumeNumber;
  return Number.POSITIVE_INFINITY;
}

function orderReleases(releases: readonly ReleaseItem[]): ReleaseItem[] {
  return [...releases].sort((a, b) => {
    const left = chapterSortKey(a);
    const right = chapterSortKey(b);
    if (left !== right) return left - right;
    return a.publishedAt - b.publishedAt;
  });
}

function ChapterRow({ release }: { release: ReleaseItem }) {
  return (
    <span className="flex min-w-0 items-center justify-between gap-2">
      <span className="truncate">{fmtReleaseChapterLabel(release)}</span>
      <span className="flex shrink-0 items-center gap-1">
        {release.group && (
          <span className="rounded-full bg-neutral-800 px-1.5 py-0.5 text-[10px] text-neutral-300">
            {release.group}
          </span>
        )}
        <span className="rounded-full bg-neutral-800 px-1.5 py-0.5 text-[10px] text-neutral-400">
          {fmtAvailability(release.availability)}
        </span>
      </span>
    </span>
  );
}

function releaseToRef(release: ReleaseItem): ChapterRef {
  // The panel sorts by `number`. The Files list is often volume-only
  // (chapterNumber = -1), so fall back to the volume number; without it every
  // row is unnumbered and the newest/oldest toggle cannot reorder anything.
  const sortNumber =
    release.chapterNumber >= 0
      ? release.chapterNumber
      : release.volumeNumber > 0
        ? release.volumeNumber
        : undefined;
  return {
    id: release.releaseToken,
    ...(sortNumber !== undefined ? { number: sortNumber } : {}),
    name: fmtReleaseChapterLabel(release),
    content: <ChapterRow release={release} />,
  };
}

export function ReaderPage() {
  const { releaseToken = "" } = useParams();
  const decodedToken = decodeURIComponent(releaseToken);
  const location = useLocation();
  const navigate = useNavigate();
  const { token, accessToken, notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const navState = location.state as
    | { backTo?: string; browseFrom?: string; chapterLabel?: string; seriesTitle?: string }
    | null;

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";
  const seriesParam = searchParams.get("series") || "";
  const initialPage = Math.max(0, Number(searchParams.get("page") || "0") || 0);
  const viewAll = searchParams.get("view") === "all" || searchParams.get("view") === "web";
  const [resolvedSeriesId, setResolvedSeriesId] = useState(seriesParam);
  const [chapterLabel, setChapterLabel] = useState(navState?.chapterLabel ?? "");
  const [labelReady, setLabelReady] = useState(Boolean(navState?.chapterLabel));
  const [seriesTitle, setSeriesTitle] = useState(navState?.seriesTitle ?? "");

  const seriesIdRef = useRef(seriesParam);
  useEffect(() => {
    seriesIdRef.current = seriesParam || resolvedSeriesId;
  }, [seriesParam, resolvedSeriesId]);

  const ensureSeriesId = useCallback(async (): Promise<string> => {
    if (seriesIdRef.current) return seriesIdRef.current;
    const res = await apiJSON<{ seriesId?: string }>(
      `/api/v1/release/${encodeURIComponent(decodedToken)}/series`,
      { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS },
    );
    const seriesId = res.seriesId || "";
    if (seriesId) {
      seriesIdRef.current = seriesId;
      setResolvedSeriesId(seriesId);
    }
    return seriesId;
  }, [decodedToken]);

  // Shared metadata, so it is intentionally not tied to a caller's abort
  // signal: StrictMode remounts abort the first signal, and apiJSON dedupes
  // concurrent GETs, which would otherwise reject the shared promise for the
  // surviving mount too and leave prev/next (and the panel) empty.
  const loadReleases = useCallback(
    async (all = viewAll): Promise<ReleaseItem[]> => {
      const seriesId = await ensureSeriesId();
      if (!seriesId) return [];
      // The default response is the manga page's Files list (dedup and
      // hide-chapters policy applied); "show all files" adds view=all.
      const qs = new URLSearchParams();
      if (all) qs.set("view", "all");
      if (uncached) qs.set("uncached", uncached);
      if (category) qs.set("category", category);
      const query = qs.toString();
      const res = await apiJSON<ReleasesResponse>(
        `/api/v1/manga/${encodeURIComponent(seriesId)}/releases${query ? `?${query}` : ""}`,
        { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS },
      );
      return res.releases ?? [];
    },
    [ensureSeriesId, uncached, category, viewAll],
  );

  useEffect(() => {
    if (!decodedToken) return;
    let cancelled = false;

    const resolve = async () => {
      try {
        // Resolve the series and warm the release list before mounting, so the
        // chapter panel and prev/next are available on the first render.
        let releases = await loadReleases();
        let release = releases.find((item) => item.releaseToken === decodedToken);
        if (!release && !viewAll) {
          // A release hidden from the Files list (for example a chapter when
          // hide-chapters is on) still needs its label in the reader.
          releases = await loadReleases(true);
          release = releases.find((item) => item.releaseToken === decodedToken);
        }
        if (!cancelled && release) setChapterLabel(fmtReleaseChapterLabel(release));
      } catch {
        // Fall back to the generic label below.
      } finally {
        if (!cancelled) {
          setChapterLabel((prev) => prev || "Chapter");
          setLabelReady(true);
        }
      }
    };

    void resolve();
    return () => {
      cancelled = true;
    };
  }, [chapterLabel, decodedToken, loadReleases, viewAll]);

  // The title lives on the series detail, not on a release. Router state from
  // the series page supplies it instantly; direct links fetch it.
  useEffect(() => {
    if (seriesTitle) return;
    const seriesId = seriesParam || resolvedSeriesId;
    if (!seriesId) return;
    let cancelled = false;
    apiJSON<SeriesDetail>(`/api/v1/manga/${encodeURIComponent(seriesId)}`, {
      cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS,
    })
      .then((detail) => {
        if (!cancelled && detail.title) setSeriesTitle(detail.title);
      })
      .catch(() => {
        // Keep the neutral fallback title.
      });
    return () => {
      cancelled = true;
    };
  }, [seriesParam, resolvedSeriesId, seriesTitle]);

  // The adapter owns the reader contract: it loads chapter metadata, polls the
  // placeholder state, and fetches page bytes with the client API token. Tokens
  // stay in Authorization headers; the reader turns the bytes into blob URLs.
  const baseSource = useMemo(
    () =>
      createKomaboxSource({
        releaseToken: decodedToken,
        apiToken: accessToken || token,
        ...(uncached ? { uncached } : {}),
      }),
    [decodedToken, uncached, accessToken, token],
  );

  // The streaming API has no title metadata, so the adapter's chapter id is the
  // release token. Decorate it from the series release list: display name,
  // prev/next neighbours, and the chapter panel's refs and rich rows.
  const source = useMemo<ReaderSource>(() => {
    const label = chapterLabel.trim();

    const decorate = (chapter: ReaderChapter, releases: ReleaseItem[]): ReaderChapter => {
      const ordered = orderReleases(releases);
      const position = ordered.findIndex((release) => release.releaseToken === chapter.id);
      const prev = position > 0 ? releaseToRef(ordered[position - 1]) : null;
      const next =
        position >= 0 && position < ordered.length - 1
          ? releaseToRef(ordered[position + 1])
          : null;
      return {
        ...chapter,
        ...(label ? { name: label } : {}),
        prev,
        next,
      };
    };

    const refresh = baseSource.refreshChapter;
    return {
      ...baseSource,
      loadChapter: async (request) => {
        const [chapter, releases] = await Promise.all([
          baseSource.loadChapter(request),
          loadReleases().catch(() => []),
        ]);
        return decorate(chapter, releases);
      },
      ...(refresh
        ? {
            refreshChapter: async (request) => {
              const [chapter, releases] = await Promise.all([
                refresh(request),
                loadReleases().catch(() => []),
              ]);
              return decorate(chapter, releases);
            },
          }
        : {}),
      loadChapterList: async () => {
        const releases = await loadReleases().catch(() => []);
        return releases.map(releaseToRef);
      },
    };
  }, [baseSource, chapterLabel, loadReleases]);

  const requestChapter = useCallback(
    (ref: ChapterRef) => {
      const qs = new URLSearchParams();
      const seriesId = seriesParam || resolvedSeriesId;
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
    [navigate, seriesParam, resolvedSeriesId, uncached, category, viewAll, seriesTitle, navState?.backTo, navState?.browseFrom],
  );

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

  const goBack = () => {
    if (navState?.backTo) {
      navigate(
        navState.backTo,
        navState.browseFrom ? { state: { from: navState.browseFrom } } : undefined,
      );
      return;
    }
    const targetSeries = seriesParam || resolvedSeriesId;
    if (targetSeries) {
      const qs = uncached ? `?uncached=${encodeURIComponent(uncached)}` : "";
      navigate(`/admin/series/${encodeURIComponent(targetSeries)}${qs}`);
      return;
    }
    navigate("/admin/browse");
  };

  // Library "book details" action in the reader toolbar: open the manga/series
  // page, keeping the current file filters.
  const openBookDetails = useCallback(() => {
    const seriesId = seriesParam || resolvedSeriesId;
    if (!seriesId) return;
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const query = qs.toString();
    navigate(`/admin/series/${encodeURIComponent(seriesId)}${query ? `?${query}` : ""}`);
  }, [navigate, seriesParam, resolvedSeriesId, uncached, category]);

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
            key={`${decodedToken}:${viewAll ? "all" : "files"}`}
            source={source}
            initialChapterId={decodedToken}
            initialPage={initialPage}
            theme="dark"
            pollIntervalMs={2500}
            onPageChange={updatePageParam}
            onChapterRequest={requestChapter}
            onBook={seriesParam || resolvedSeriesId ? openBookDetails : undefined}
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

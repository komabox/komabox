// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Reader } from "komabox-reader";
import type { ChapterRef, ReaderChapter, ReaderHostActionEvent, ReaderSource } from "komabox-reader";
import { createKomaboxSource } from "komabox-reader/komabox";
import { DEFAULT_PAGE_CACHE_TTL_MS } from "./api";
import { clientApi } from "./transport";
import { reportUnauthorizedResponse } from "./session";
import { formatReaderTitle, useDocumentTitle } from "./documentTitle";
import { availabilityBadgeTone, fmtAvailability, fmtReleaseChapterLabel } from "./format";
import {
  buildAdminReadPath,
  buildReaderNavState,
  buildReadPath,
  buildSeriesPath,
  findReleaseNeighbors,
  parseReaderRouteParams,
  type ReaderNavState,
} from "./readerHost";
import {
  findReadingProgressByRelease,
  saveReadingProgress,
  type ReadingProgressFilters,
} from "./readingProgress";
import { canGoBackInApp } from "./useBackNavigation";
import { useWebReaderDownscale, withDownscaleParam } from "./useWebReaderPrefs";
import type { ReleaseItem } from "../types/api";

/** Host labels already include volume/chapter numbers, so show the name as-is. */
const READER_MESSAGES = { chapterLabel: "{name}" };

interface ReaderExperienceOptions {
  releaseToken: string;
  seriesParam: string;
  uncached: string;
  category: string;
  viewAll: boolean;
  pageParam: number | null;
  apiToken: string;
  navState?: ReaderNavState | null;
  resumeFromProgress?: boolean;
  accessTokenOnly?: boolean;
  trackShowAllAvailability?: boolean;
}

interface ReaderExperienceResult {
  seriesId: string;
  seriesTitle: string;
  chapterLabel: string;
  labelReady: boolean;
  source: ReaderSource;
  initialPage: number;
  recordPage: (page: number) => void;
  showAllAvailable: boolean;
}

function isModifiedNavigationClick(event: ReaderHostActionEvent): boolean {
  return (
    event.defaultPrevented ||
    event.button !== 0 ||
    event.metaKey ||
    event.ctrlKey ||
    event.shiftKey ||
    event.altKey
  );
}

const authAwareFetch: typeof fetch = async (input, init) => {
  const resp = await fetch(input, init);
  if (resp.status === 401) {
    const path =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    await reportUnauthorizedResponse(resp, path);
  }
  return resp;
};

function ChapterRow({ release }: { release: ReleaseItem }) {
  return (
    <span className="flex min-w-0 items-center justify-between gap-2">
      <span className="truncate">{fmtReleaseChapterLabel(release)}</span>
      <span className="flex shrink-0 items-center gap-1">
        <span
          className={`rounded-full border px-1.5 py-0.5 text-[10px] font-medium ${availabilityBadgeTone(release.availability)}`}
        >
          {fmtAvailability(release.availability)}
        </span>
        {release.group && (
          <span className="rounded-full bg-neutral-800 px-1.5 py-0.5 text-[10px] text-neutral-300">
            {release.group}
          </span>
        )}
      </span>
    </span>
  );
}

function releaseToRef(release: ReleaseItem, order?: number): ChapterRef {
  return {
    id: release.releaseToken,
    ...(release.chapterNumber >= 0 ? { number: release.chapterNumber } : {}),
    ...(order !== undefined ? { order } : {}),
    name: fmtReleaseChapterLabel(release),
    content: <ChapterRow release={release} />,
  };
}

function useReaderExperience(opts: ReaderExperienceOptions): ReaderExperienceResult {
  const {
    releaseToken: decodedToken,
    seriesParam,
    uncached,
    category,
    viewAll,
    pageParam,
    apiToken,
    navState,
    resumeFromProgress = false,
    accessTokenOnly = false,
    trackShowAllAvailability = false,
  } = opts;

  const navLabel = navState?.chapterLabel?.trim() || "";
  const navTitle = navState?.seriesTitle?.trim() || "";

  const [downscale] = useWebReaderDownscale();
  const [resolvedSeriesId, setResolvedSeriesId] = useState(seriesParam);
  const [chapterLabel, setChapterLabel] = useState(navLabel);
  const [showAllAvailable, setShowAllAvailable] = useState(false);
  const [labelReady, setLabelReady] = useState(Boolean(navLabel));
  const [seriesTitle, setSeriesTitle] = useState(navTitle);
  const [coverUrl, setCoverUrl] = useState("");
  const seriesIdRef = useRef(seriesParam);
  const chapterLabelRef = useRef(chapterLabel);
  chapterLabelRef.current = chapterLabel;

  const prevContextRef = useRef({ token: decodedToken, seriesParam });
  useEffect(() => {
    const prev = prevContextRef.current;
    if (prev.token === decodedToken && prev.seriesParam === seriesParam) {
      if (navLabel) {
        setChapterLabel(navLabel);
        setLabelReady(true);
      }
      return;
    }
    const sameKnownSeries = Boolean(seriesParam && seriesParam === prev.seriesParam);
    prevContextRef.current = { token: decodedToken, seriesParam };

    if (!sameKnownSeries) {
      seriesIdRef.current = seriesParam;
      setResolvedSeriesId(seriesParam);
      setSeriesTitle(navTitle);
      setCoverUrl("");
    } else if (navTitle) {
      setSeriesTitle(navTitle);
    }

    setChapterLabel(navLabel);
    setLabelReady(Boolean(navLabel));
  }, [decodedToken, seriesParam, navLabel, navTitle]);

  useEffect(() => {
    seriesIdRef.current = seriesParam || resolvedSeriesId;
  }, [seriesParam, resolvedSeriesId]);

  const ensureSeriesId = useCallback(async (): Promise<string> => {
    if (seriesIdRef.current) return seriesIdRef.current;
    const res = await clientApi.resolveReleaseSeries(decodedToken, {
      cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS,
      accessTokenOnly,
    });
    const seriesId = res.seriesId || "";
    if (seriesId) {
      seriesIdRef.current = seriesId;
      setResolvedSeriesId(seriesId);
    }
    return seriesId;
  }, [decodedToken, apiToken, accessTokenOnly]);

  // Shared metadata, so it is intentionally not tied to a caller's abort
  // signal: StrictMode remounts abort the first signal, and apiJSON dedupes
  // concurrent GETs, which would otherwise reject the shared promise for the
  // surviving mount too and leave prev/next (and the panel) empty.
  const loadReleases = useCallback(
    async (all = viewAll): Promise<ReleaseItem[]> => {
      const seriesId = await ensureSeriesId();
      if (!seriesId) return [];
      const res = await clientApi.getReleases(
        seriesId,
        {
          view: all ? "all" : "",
          uncached,
          category,
          checkShowAll: trackShowAllAvailability,
        },
        { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS, accessTokenOnly },
      );
      if (res.hasMoreForShowAll !== undefined) {
        setShowAllAvailable(res.hasMoreForShowAll);
      }
      return res.releases ?? [];
    },
    [
      ensureSeriesId,
      uncached,
      category,
      viewAll,
      apiToken,
      accessTokenOnly,
      trackShowAllAvailability,
    ],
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
    // chapterLabel intentionally omitted: it is output state, not an input, and
    // including it re-triggered this resolve loop after every label update.
  }, [decodedToken, loadReleases, viewAll]);

  // The title lives on the series detail, not on a release. Router state from
  // the series page supplies it instantly; direct links fetch it.
  useEffect(() => {
    const seriesId = seriesParam || resolvedSeriesId;
    if (!seriesId) return;
    let cancelled = false;
    clientApi.getSeries(seriesId, {
      cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS,
      accessTokenOnly,
    })
      .then((detail) => {
        if (cancelled) return;
        if (detail.title) setSeriesTitle(detail.title);
        if (detail.coverUrl) setCoverUrl(detail.coverUrl);
      })
      .catch(() => {
        // Keep the neutral fallback title.
      });
    return () => {
      cancelled = true;
    };
  }, [seriesParam, resolvedSeriesId, apiToken, accessTokenOnly]);

  // The adapter owns the reader contract: it loads chapter metadata, polls the
  // placeholder state, and fetches page bytes with the client API token. Tokens
  // stay in Authorization headers; the reader turns the bytes into blob URLs.
  const baseSource = useMemo(
    () =>
      createKomaboxSource({
        releaseToken: decodedToken,
        apiToken,
        fetchImpl: authAwareFetch,
        ...(uncached ? { uncached } : {}),
      }),
    [decodedToken, uncached, apiToken],
  );

  // The streaming API has no title metadata, so the adapter's chapter id is the
  // release token. Decorate it from the series release list: display name,
  // prev/next neighbours, and the chapter panel's refs and rich rows.
  const source = useMemo<ReaderSource>(() => {
    const decorate = (chapter: ReaderChapter, releases: ReleaseItem[]): ReaderChapter => {
      const { release, prev, next } = findReleaseNeighbors(releases, chapter.id, {
        dedupe: viewAll,
      });
      const label = release ? fmtReleaseChapterLabel(release) : chapterLabelRef.current.trim();
      return {
        ...chapter,
        ...(label ? { name: label } : {}),
        prev: prev ? releaseToRef(prev) : null,
        next: next ? releaseToRef(next) : null,
      };
    };

    const refresh = baseSource.refreshChapter;
    return {
      ...baseSource,
      resolvePageUrl: (page, chapter) =>
        withDownscaleParam(baseSource.resolvePageUrl(page, chapter), downscale),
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
        return releases.map((release, index) =>
          releaseToRef(release, releases.length - index),
        );
      },
    };
  }, [baseSource, loadReleases, downscale, viewAll]);

  const resolvedInitialPage = useMemo(() => {
    if (pageParam !== null) {
      return Math.max(0, Number.isFinite(pageParam) ? Math.floor(pageParam) : 0);
    }
    if (resumeFromProgress) {
      const progress = findReadingProgressByRelease(decodedToken);
      if (progress) return Math.max(0, progress.page);
    }
    return 0;
  }, [decodedToken, pageParam, resumeFromProgress]);
  const initialPageRef = useRef(resolvedInitialPage);
  initialPageRef.current = resolvedInitialPage;

  const seriesId = seriesParam || resolvedSeriesId;
  const latestRef = useRef<{
    seriesId: string;
    seriesTitle: string;
    coverUrl: string;
    chapterLabel: string;
    filters: ReadingProgressFilters;
  }>({
    seriesId,
    seriesTitle,
    coverUrl,
    chapterLabel: chapterLabel || "Chapter",
    filters: {},
  });

  useEffect(() => {
    latestRef.current = {
      seriesId,
      seriesTitle,
      coverUrl,
      chapterLabel: chapterLabel || "Chapter",
      filters: {
        ...(uncached ? { uncached } : {}),
        ...(category ? { category } : {}),
        ...(viewAll ? { viewAll: true } : {}),
      },
    };
  }, [seriesId, seriesTitle, coverUrl, chapterLabel, uncached, category, viewAll]);

  const pendingPageRef = useRef<number | null>(null);
  const timerRef = useRef<number | null>(null);

  const flushProgress = useCallback(() => {
    const page = pendingPageRef.current;
    if (page === null) return;
    pendingPageRef.current = null;
    const latest = latestRef.current;
    if (!latest.seriesId) return;
    saveReadingProgress({
      seriesId: latest.seriesId,
      seriesTitle: latest.seriesTitle,
      coverUrl: latest.coverUrl,
      releaseToken: decodedToken,
      chapterLabel: latest.chapterLabel,
      page,
      filters: latest.filters,
    });
  }, [decodedToken]);

  const recordPage = useCallback(
    (page: number) => {
      pendingPageRef.current = Math.max(0, Math.floor(Number.isFinite(page) ? page : 0));
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => {
        timerRef.current = null;
        flushProgress();
      }, 300);
    },
    [flushProgress],
  );

  // Seed initial reading progress once per chapter/series readiness without re-running on page turns.
  useEffect(() => {
    if (!labelReady || !seriesId) return;
    if (pendingPageRef.current === null) {
      pendingPageRef.current = initialPageRef.current;
    }
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      flushProgress();
    }, 300);
  }, [decodedToken, labelReady, seriesId, flushProgress]);

  useEffect(
    () => () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
        flushProgress();
      }
    },
    [flushProgress],
  );

  return {
    seriesId,
    seriesTitle,
    chapterLabel,
    labelReady,
    source,
    initialPage: resolvedInitialPage,
    recordPage,
    showAllAvailable,
  };
}

export interface ReaderHostChrome {
  decodedToken: string;
  seriesId: string;
  seriesTitle: string;
  chapterLabel: string;
  labelReady: boolean;
  viewAll: boolean;
  showAllAvailable: boolean;
  uncached: string;
  toggleViewAll: () => void;
  goBack: () => void;
}

export interface ReaderHostProps {
  mode: "admin" | "public";
  apiToken: string;
  accessTokenOnly?: boolean;
  resumeFromProgress?: boolean;
  onNotify: (message: string, tone?: "info" | "success" | "error") => void;
  renderChrome?: (chrome: ReaderHostChrome) => ReactNode;
  renderOverlay?: () => ReactNode;
}

export function ReaderHost({
  mode,
  apiToken,
  accessTokenOnly = mode === "public",
  resumeFromProgress = mode === "public",
  onNotify,
  renderChrome,
  renderOverlay,
}: ReaderHostProps) {
  const { releaseToken = "" } = useParams();
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const navState = location.state as ReaderNavState | null;
  const route = parseReaderRouteParams(searchParams);
  const { uncached, category, viewAll, pageParam, seriesParam } = route;

  const experience = useReaderExperience({
    releaseToken,
    seriesParam,
    uncached,
    category,
    viewAll,
    pageParam,
    apiToken,
    navState,
    resumeFromProgress,
    accessTokenOnly,
    trackShowAllAvailability: mode === "admin",
  });
  const {
    seriesId,
    seriesTitle,
    chapterLabel,
    labelReady,
    source,
    initialPage,
    recordPage,
    showAllAvailable,
  } = experience;
  useDocumentTitle(
    formatReaderTitle(seriesTitle, chapterLabel),
    mode === "admin" ? "Komabox Admin" : "Komabox",
  );

  const updatePageParam = useCallback(
    (page: number) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          if (mode === "public") next.delete("token");
          if (page > 0) next.set("page", String(page));
          else next.delete("page");
          return next;
        },
        { replace: true, state: location.state },
      );
    },
    [mode, setSearchParams, location.state],
  );

  const toggleViewAll = useCallback(() => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (viewAll) next.delete("view");
        else next.set("view", "all");
        return next;
      },
      { replace: true, state: location.state },
    );
  }, [setSearchParams, viewAll, location.state]);

  const requestChapter = useCallback(
    (ref: ChapterRef) => {
      const label = typeof ref.name === "string" && ref.name ? ref.name : undefined;
      const opts = { seriesId, uncached, category, viewAll };
      const path =
        mode === "admin" ? buildAdminReadPath(ref.id, opts) : buildReadPath(ref.id, opts);
      navigate(path, {
        state: buildReaderNavState({
          backTo: navState?.backTo,
          browseFrom: navState?.browseFrom,
          chapterLabel: label,
          seriesTitle,
        }),
      });
    },
    [
      mode,
      navigate,
      seriesId,
      seriesTitle,
      uncached,
      category,
      viewAll,
      navState?.backTo,
      navState?.browseFrom,
    ],
  );

  const goBack = useCallback(() => {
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
    navigate(buildSeriesPath(seriesId, { uncached, category }, mode));
  }, [navigate, navState?.backTo, navState?.browseFrom, seriesId, uncached, category, mode]);

  const bookHref = useMemo(() => {
    if (!seriesId) return undefined;
    return buildSeriesPath(seriesId, { uncached, category }, mode);
  }, [mode, seriesId, uncached, category]);

  const openBookDetails = useCallback(
    (event: ReaderHostActionEvent) => {
      if (!bookHref || isModifiedNavigationClick(event)) return;
      event.preventDefault();
      navigate(bookHref);
    },
    [navigate, bookHref],
  );

  const openHome = useCallback(
    (event: ReaderHostActionEvent) => {
      if (isModifiedNavigationClick(event)) return;
      event.preventDefault();
      navigate("/");
    },
    [navigate],
  );

  const chrome: ReaderHostChrome = {
    decodedToken: releaseToken,
    seriesId,
    seriesTitle,
    chapterLabel,
    labelReady,
    viewAll,
    showAllAvailable,
    uncached,
    toggleViewAll,
    goBack,
  };

  const readerElement = (
    <Reader
      key={viewAll ? "all" : "files"}
      source={source}
      chapterId={releaseToken}
      initialPage={initialPage}
      theme="dark"
      messages={READER_MESSAGES}
      pollIntervalMs={2500}
      onPageChange={(page) => {
        updatePageParam(page);
        recordPage(page);
      }}
      onChapterRequest={requestChapter}
      {...(mode === "public" ? { homeHref: "/", onHome: openHome } : {})}
      bookHref={bookHref}
      onBook={bookHref ? openBookDetails : undefined}
      onNotify={onNotify}
      onError={(error) => onNotify(error.message, "error")}
    />
  );

  if (mode === "admin") {
    return (
      <div className="flex h-[calc(100dvh-1.5rem)] min-h-[520px] flex-col gap-3 sm:h-[calc(100dvh-2.5rem)]">
        {renderChrome?.(chrome)}
        <div className="min-h-0 flex-1 overflow-hidden rounded-xl border border-neutral-800 bg-black/70">
          {labelReady ? (
            readerElement
          ) : (
            <div className="flex h-full items-center justify-center text-sm text-neutral-400">
              Loading chapter…
            </div>
          )}
        </div>
      </div>
    );
  }

  if (!labelReady) {
    return (
      <div className="flex h-dvh w-full items-center justify-center bg-neutral-950 text-sm text-neutral-400">
        Loading chapter…
      </div>
    );
  }

  return (
    <div className="relative h-dvh w-full overflow-hidden bg-black text-neutral-100">
      {readerElement}
      {renderOverlay?.()}
    </div>
  );
}

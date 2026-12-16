// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ChapterRef, ReaderChapter, ReaderSource } from "komabox-reader";
import { createKomaboxSource } from "komabox-reader/komabox";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS } from "./api";
import { reportUnauthorizedResponse } from "./session";
import { fmtReleaseChapterLabel } from "./format";
import { useWebReaderDownscale } from "./useWebReaderPrefs";
import { withDownscaleParam } from "./webReaderPrefs";
import {
  findReadingProgressByRelease,
  saveReadingProgress,
  type ReadingProgressFilters,
} from "./readingProgress";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

export interface ReaderNavState {
  backTo?: string;
  browseFrom?: string;
  chapterLabel?: string;
  seriesTitle?: string;
}

/** Host labels already include volume/chapter numbers, so show the name as-is. */
export const READER_MESSAGES = { chapterLabel: "{name}" };

export interface ReaderExperienceOptions {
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
}

export interface ReaderExperienceResult {
  seriesId: string;
  seriesTitle: string;
  chapterLabel: string;
  labelReady: boolean;
  source: ReaderSource;
  initialPage: number;
  recordPage: (page: number) => void;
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

/** Ascending reading order; volume-only releases follow numbered chapters. */
function chapterSortKey(release: ReleaseItem): number {
  if (release.chapterNumber >= 0) return release.chapterNumber;
  if (release.volumeNumber > 0) return release.volumeNumber;
  return Number.POSITIVE_INFINITY;
}

export function orderReleases(releases: readonly ReleaseItem[]): ReleaseItem[] {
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

export function useReaderExperience(opts: ReaderExperienceOptions): ReaderExperienceResult {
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
  } = opts;

  const [downscale] = useWebReaderDownscale();
  const [resolvedSeriesId, setResolvedSeriesId] = useState(seriesParam);
  const [chapterLabel, setChapterLabel] = useState(navState?.chapterLabel ?? "");
  const [labelReady, setLabelReady] = useState(Boolean(navState?.chapterLabel));
  const [seriesTitle, setSeriesTitle] = useState(navState?.seriesTitle ?? "");
  const [coverUrl, setCoverUrl] = useState("");
  const seriesIdRef = useRef(seriesParam);

  useEffect(() => {
    seriesIdRef.current = seriesParam || resolvedSeriesId;
  }, [seriesParam, resolvedSeriesId]);

  useEffect(() => {
    const nextLabel = navState?.chapterLabel?.trim();
    if (!nextLabel) return;
    setChapterLabel(nextLabel);
    setLabelReady(true);
  }, [decodedToken, navState?.chapterLabel]);

  const ensureSeriesId = useCallback(async (): Promise<string> => {
    if (seriesIdRef.current) return seriesIdRef.current;
    const res = await apiJSON<{ seriesId?: string }>(
      `/api/v1/release/${encodeURIComponent(decodedToken)}/series`,
      { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS, accessTokenOnly },
    );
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
      const qs = new URLSearchParams();
      if (all) qs.set("view", "all");
      if (uncached) qs.set("uncached", uncached);
      if (category) qs.set("category", category);
      const query = qs.toString();
      const res = await apiJSON<ReleasesResponse>(
        `/api/v1/manga/${encodeURIComponent(seriesId)}/releases${query ? `?${query}` : ""}`,
        { cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS, accessTokenOnly },
      );
      return res.releases ?? [];
    },
    [ensureSeriesId, uncached, category, viewAll, apiToken, accessTokenOnly],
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
    const seriesId = seriesParam || resolvedSeriesId;
    if (!seriesId) return;
    let cancelled = false;
    apiJSON<SeriesDetail>(`/api/v1/manga/${encodeURIComponent(seriesId)}`, {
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
    const fallbackLabel = chapterLabel.trim();

    const decorate = (chapter: ReaderChapter, releases: ReleaseItem[]): ReaderChapter => {
      const ordered = orderReleases(releases);
      const position = ordered.findIndex((release) => release.releaseToken === chapter.id);
      const release = position >= 0 ? ordered[position] : undefined;
      const label = release ? fmtReleaseChapterLabel(release) : fallbackLabel;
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
        return releases.map(releaseToRef);
      },
    };
  }, [baseSource, chapterLabel, loadReleases, downscale]);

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

  useEffect(() => {
    if (!labelReady || !seriesId) return;
    pendingPageRef.current = resolvedInitialPage;
    if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      flushProgress();
    }, 300);
    return () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current);
        timerRef.current = null;
        flushProgress();
      }
    };
  }, [decodedToken, labelReady, seriesId, resolvedInitialPage, flushProgress]);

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
  };
}

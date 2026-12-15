// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Reader } from "komabox-reader";
import type { ChapterRef, ReaderHostActionEvent } from "komabox-reader";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { formatReaderTitle, useDocumentTitle } from "../lib/documentTitle";
import { buildReadPath } from "../lib/readerPaths";
import {
  READER_MESSAGES,
  useReaderExperience,
  type ReaderNavState,
} from "../lib/useReaderExperience";

export function ReaderPlayPage() {
  const { releaseToken = "" } = useParams();
  const decodedToken = decodeURIComponent(releaseToken);
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const { accessToken } = useReaderAuth();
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
    apiToken: accessToken,
    navState,
    resumeFromProgress: true,
    accessTokenOnly: true,
  });
  const { seriesId, seriesTitle, chapterLabel, labelReady, source, initialPage, recordPage } =
    experience;
  useDocumentTitle(formatReaderTitle(seriesTitle, chapterLabel));

  const [toast, setToast] = useState<string | null>(null);
  const toastTimer = useRef<number | null>(null);
  const notifyUser = useCallback((message: string) => {
    setToast(message);
    if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => {
      toastTimer.current = null;
      setToast(null);
    }, 3200);
  }, []);

  useEffect(
    () => () => {
      if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    },
    [],
  );

  const updatePageParam = useCallback(
    (page: number) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.delete("token");
          if (page > 0) next.set("page", String(page));
          else next.delete("page");
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const requestChapter = useCallback(
    (ref: ChapterRef) => {
      const label = typeof ref.name === "string" && ref.name ? ref.name : undefined;
      navigate(
        buildReadPath(ref.id, {
          seriesId,
          uncached,
          category,
          viewAll,
        }),
        {
          state: {
            ...(navState?.backTo ? { backTo: navState.backTo } : {}),
            ...(navState?.browseFrom ? { browseFrom: navState.browseFrom } : {}),
            ...(label ? { chapterLabel: label } : {}),
            ...(seriesTitle ? { seriesTitle } : {}),
          },
        },
      );
    },
    [navigate, seriesId, seriesTitle, uncached, category, viewAll, navState?.backTo, navState?.browseFrom],
  );

  const openHome = useCallback(
    (event: ReaderHostActionEvent) => {
      event.preventDefault();
      navigate("/");
    },
    [navigate],
  );

  const bookHref = useMemo(() => {
    if (!seriesId) return undefined;
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const query = qs.toString();
    return `/manga/${encodeURIComponent(seriesId)}${query ? `?${query}` : ""}`;
  }, [seriesId, uncached, category]);

  const openBookDetails = useCallback(
    (event: ReaderHostActionEvent) => {
      if (!bookHref) return;
      event.preventDefault();
      navigate(bookHref);
    },
    [navigate, bookHref],
  );

  if (!labelReady) {
    return (
      <div className="flex h-dvh w-full items-center justify-center bg-neutral-950 text-sm text-neutral-400">
        Loading chapter…
      </div>
    );
  }

  return (
    <div className="relative h-dvh w-full overflow-hidden bg-black text-neutral-100">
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
        homeHref="/"
        onHome={openHome}
        bookHref={bookHref}
        onBook={bookHref ? openBookDetails : undefined}
        onNotify={(message) => notifyUser(message)}
        onError={(error) => notifyUser(error.message)}
      />
      {toast && (
        <div
          role="status"
          className="pointer-events-none absolute bottom-6 left-1/2 z-50 max-w-[calc(100%-2rem)] -translate-x-1/2 rounded-lg border border-neutral-700 bg-neutral-900/95 px-4 py-2 text-xs text-neutral-100 shadow-xl"
        >
          {toast}
        </div>
      )}
    </div>
  );
}

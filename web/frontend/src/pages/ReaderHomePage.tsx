// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { ChevronLeft, ChevronRight, RefreshCw } from "lucide-react";
import { ReaderProgressCard } from "../components/ReaderProgressCard";
import { ReaderSeriesCard } from "../components/ReaderSeriesCard";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { listReadingProgress } from "../lib/readingProgress";
import type { BrowseResult } from "../types/api";

const SECTIONS = [
  { title: "Popular", sort: "seeders" },
  { title: "Latest", sort: "id" },
  { title: "Recently Added", sort: "recent" },
] as const;

const CARD_CLASS = "reader-carousel-card shrink-0 snap-start";
const ROW_CLASS =
  "no-scrollbar flex snap-x snap-mandatory gap-3 overflow-x-auto overscroll-x-contain pb-2";
const CARD_GAP_PX = 12;
const SCROLL_ITEMS_PER_CLICK = 2;
const SCROLL_CONTROL_CLASS =
  "inline-flex h-9 w-9 items-center justify-center rounded-lg border border-neutral-700 bg-neutral-800 p-0 text-neutral-200 transition-colors hover:border-neutral-500 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:ring-offset-2 focus-visible:ring-offset-neutral-950 disabled:cursor-default disabled:opacity-35 disabled:hover:border-neutral-700 disabled:hover:text-neutral-200";

function useScrollRow(itemCount: number) {
  const rowRef = useRef<HTMLDivElement | null>(null);
  const [scrollState, setScrollState] = useState({ left: false, right: false });

  const syncScrollState = useCallback(() => {
    const el = rowRef.current;
    if (!el) {
      setScrollState((prev) => (prev.left || prev.right ? { left: false, right: false } : prev));
      return;
    }
    const max = el.scrollWidth - el.clientWidth;
    const left = el.scrollLeft > 1;
    const right = el.scrollLeft < max - 1;
    setScrollState((prev) =>
      prev.left === left && prev.right === right ? prev : { left, right },
    );
  }, []);

  useEffect(() => {
    const el = rowRef.current;
    if (!el) {
      syncScrollState();
      return;
    }
    syncScrollState();
    el.addEventListener("scroll", syncScrollState, { passive: true });
    const observer = new ResizeObserver(syncScrollState);
    observer.observe(el);
    return () => {
      el.removeEventListener("scroll", syncScrollState);
      observer.disconnect();
    };
  }, [itemCount, syncScrollState]);

  const scrollByItems = useCallback((direction: -1 | 1) => {
    const el = rowRef.current;
    if (!el) return;
    const first = el.children[0];
    const second = el.children[1];
    let step =
      first && second
        ? second.getBoundingClientRect().left - first.getBoundingClientRect().left
        : 0;
    if (step <= 0) {
      step = (first?.getBoundingClientRect().width ?? 144) + CARD_GAP_PX;
    }
    const max = el.scrollWidth - el.clientWidth;
    const target = Math.max(
      0,
      Math.min(max, el.scrollLeft + direction * step * SCROLL_ITEMS_PER_CLICK),
    );
    const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    el.scrollTo({ left: target, behavior: reduceMotion ? "auto" : "smooth" });
  }, []);

  return {
    rowRef,
    canScrollLeft: scrollState.left,
    canScrollRight: scrollState.right,
    scrollByItems,
  };
}

function SectionHeader({
  title,
  to,
  canScrollLeft,
  canScrollRight,
  onScroll,
}: {
  title: string;
  to: string;
  canScrollLeft: boolean;
  canScrollRight: boolean;
  onScroll: (direction: -1 | 1) => void;
}) {
  return (
    <div className="mb-3 flex items-center justify-between gap-3">
      <Link
        to={to}
        className="group flex min-w-0 items-center gap-2 text-neutral-100 hover:text-white"
      >
        <span className="truncate text-base font-bold">{title}</span>
        <span className="inline-flex shrink-0 items-center gap-1 text-xs font-medium text-brand-300 group-hover:text-brand-200">
          See all
          <ChevronRight className="h-3.5 w-3.5" />
        </span>
      </Link>
      <div className="flex shrink-0 items-center gap-1.5">
        <button
          type="button"
          onClick={() => onScroll(-1)}
          disabled={!canScrollLeft}
          aria-label={`Scroll ${title} left`}
          className={SCROLL_CONTROL_CLASS}
        >
          <ChevronLeft className="h-4 w-4" />
        </button>
        <button
          type="button"
          onClick={() => onScroll(1)}
          disabled={!canScrollRight}
          aria-label={`Scroll ${title} right`}
          className={SCROLL_CONTROL_CLASS}
        >
          <ChevronRight className="h-4 w-4" />
        </button>
      </div>
    </div>
  );
}

function CatalogSection({
  title,
  sort,
  accessToken,
  gateOpen,
}: {
  title: string;
  sort: string;
  accessToken: string;
  gateOpen: boolean;
}) {
  const [result, setResult] = useState<BrowseResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [retryNonce, setRetryNonce] = useState(0);
  const browsePath = `/browse?sort=${encodeURIComponent(sort)}`;
  const { rowRef, canScrollLeft, canScrollRight, scrollByItems } = useScrollRow(
    result?.items.length ?? 0,
  );

  useEffect(() => {
    if (gateOpen) return;
    let cancelled = false;
    setLoading(true);
    setError(null);
    apiJSON<BrowseResult>(`/api/v1/browse?sort=${encodeURIComponent(sort)}&page=1`, {
      cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS,
      accessTokenOnly: true,
    })
      .then((res) => {
        if (!cancelled) setResult(res);
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "Failed to load this section.");
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [sort, retryNonce, accessToken, gateOpen]);

  return (
    <section>
      <SectionHeader
        title={title}
        to={browsePath}
        canScrollLeft={canScrollLeft}
        canScrollRight={canScrollRight}
        onScroll={scrollByItems}
      />
      {error ? (
        <div className="rounded-xl border border-red-500/30 bg-red-950/30 p-4 text-sm text-red-200">
          <span>{error}</span>
          <button
            type="button"
            onClick={() => setRetryNonce((n) => n + 1)}
            className="ml-3 inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-100 hover:bg-red-900/50"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            Retry
          </button>
        </div>
      ) : loading ? (
        <div className="flex gap-3 overflow-hidden pb-2">
          {Array.from({ length: 7 }).map((_, i) => (
            <div key={i} className="reader-carousel-card shrink-0 space-y-2">
              <div className="aspect-[2/3] animate-pulse rounded-lg bg-neutral-900" />
              <div className="h-3 w-3/4 animate-pulse rounded bg-neutral-900" />
            </div>
          ))}
        </div>
      ) : !result || result.items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-neutral-800 p-6 text-sm text-neutral-400">
          Nothing here yet.
        </div>
      ) : (
        <div ref={rowRef} className={ROW_CLASS}>
          {result.items.map((series) => (
            <ReaderSeriesCard key={series.id} series={series} className={CARD_CLASS} />
          ))}
        </div>
      )}
    </section>
  );
}

export function ReaderHomePage() {
  const { accessToken, gateOpen } = useReaderAuth();
  const [continueEntries] = useState(() => listReadingProgress());
  const {
    rowRef: continueRowRef,
    canScrollLeft: canContinueLeft,
    canScrollRight: canContinueRight,
    scrollByItems: scrollContinue,
  } = useScrollRow(continueEntries.length);
  useDocumentTitle("Home");

  return (
    <div className="space-y-8">
      {continueEntries.length > 0 && (
        <section>
          <SectionHeader
            title="Continue Reading"
            to="/browse?view=continue"
            canScrollLeft={canContinueLeft}
            canScrollRight={canContinueRight}
            onScroll={scrollContinue}
          />
          <div ref={continueRowRef} className={ROW_CLASS}>
            {continueEntries.map((entry) => (
              <ReaderProgressCard key={entry.seriesId} entry={entry} className={CARD_CLASS} />
            ))}
          </div>
        </section>
      )}

      {SECTIONS.map((section) => (
        <CatalogSection
          key={section.sort}
          title={section.title}
          sort={section.sort}
          accessToken={accessToken}
          gateOpen={gateOpen}
        />
      ))}
    </div>
  );
}

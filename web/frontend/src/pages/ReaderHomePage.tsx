// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Link } from "react-router-dom";
import { ChevronRight, RefreshCw } from "lucide-react";
import { CarouselScrollButtons } from "../components/CarouselScrollButtons";
import { ReaderProgressCard } from "../components/ReaderProgressCard";
import { ReaderSeriesCard } from "../components/ReaderSeriesCard";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { useCatalogResult } from "../lib/catalogQuery";
import { buildCatalogEndpoint, clientApi } from "../lib/transport";
import { sortLabel } from "../lib/catalogLabels";
import { useDocumentTitle } from "../lib/documentTitle";
import { listReadingProgress, removeReadingProgress } from "../lib/readingProgress";
import { useScrollRow } from "../lib/useScrollRow";

const SECTIONS = [
  { title: sortLabel("seeders"), sort: "seeders" },
  { title: sortLabel("latest"), sort: "id" },
  { title: sortLabel("recent"), sort: "recent" },
] as const;

const CARD_CLASS = "carousel-card shrink-0 snap-start";
const ROW_CLASS =
  "no-scrollbar flex snap-x snap-mandatory gap-3 overflow-x-auto overscroll-x-contain pb-2";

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
      <CarouselScrollButtons
        label={title}
        canScrollLeft={canScrollLeft}
        canScrollRight={canScrollRight}
        onScroll={onScroll}
      />
    </div>
  );
}

function CatalogSection({
  title,
  sort,
  gateOpen,
}: {
  title: string;
  sort: string;
  gateOpen: boolean;
}) {
  const endpoint = buildCatalogEndpoint({ sort, page: 1 });
  const { result, loading, error, retry } = useCatalogResult(
    endpoint,
    (init) => clientApi.browse({ sort, page: 1 }, init),
    {
      accessTokenOnly: true,
      enabled: !gateOpen,
    },
  );
  const browsePath = `/browse?sort=${encodeURIComponent(sort)}`;
  const { rowRef, canScrollLeft, canScrollRight, scrollByItems } = useScrollRow(
    result?.items.length ?? 0,
  );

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
            onClick={retry}
            className="ml-3 inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-100 hover:bg-red-900/50"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            Retry
          </button>
        </div>
      ) : loading ? (
        <div className="flex gap-3 overflow-hidden pb-2">
          {Array.from({ length: 7 }).map((_, i) => (
            <div key={i} className="carousel-card shrink-0 space-y-2">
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
  const { gateOpen } = useReaderAuth();
  const [continueEntries, setContinueEntries] = useState(() => listReadingProgress());
  const handleRemoveProgress = (seriesId: string) => {
    removeReadingProgress(seriesId);
    setContinueEntries((entries) => entries.filter((entry) => entry.seriesId !== seriesId));
  };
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
              <ReaderProgressCard
                key={entry.seriesId}
                entry={entry}
                className={CARD_CLASS}
                onRemove={() => handleRemoveProgress(entry.seriesId)}
              />
            ))}
          </div>
        </section>
      )}

      {SECTIONS.map((section) => (
        <CatalogSection
          key={section.sort}
          title={section.title}
          sort={section.sort}
          gateOpen={gateOpen}
        />
      ))}
    </div>
  );
}

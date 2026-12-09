// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronUp, ExternalLink, Search } from "lucide-react";
import { ANILIST_LOGO_URL, cleanDescription, fmtSeriesStatus } from "../lib/format";
import type { SeriesDetail } from "../types/api";
import { FormattedDescription } from "./FormattedDescription";
import type { DiscoverSort } from "./SeriesTorrentsCard";

interface SeriesDetailCardProps {
  detail: SeriesDetail | null;
  loading: boolean;
  showAdminBadges?: boolean;
  discovering?: boolean;
  discoverDisabled?: boolean;
  onDiscover?: (sort: DiscoverSort) => void;
}

export function SeriesDetailCard({
  detail,
  loading,
  showAdminBadges = false,
  discovering = false,
  discoverDisabled = false,
  onDiscover,
}: SeriesDetailCardProps) {
  const desc = cleanDescription(detail?.description);
  const [descExpanded, setDescExpanded] = useState(false);
  const [descOverflows, setDescOverflows] = useState(false);
  const [discoverSort, setDiscoverSort] = useState<DiscoverSort>("seeders");
  const descRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setDescExpanded(false);
  }, [detail?.id, desc]);

  useEffect(() => {
    const el = descRef.current;
    if (!el || !desc) {
      setDescOverflows(false);
      return;
    }
    const measure = () => {
      setDescOverflows(el.scrollHeight > 104);
    };
    measure();
    if (typeof ResizeObserver !== "undefined") {
      const ro = new ResizeObserver(measure);
      ro.observe(el);
      return () => ro.disconnect();
    }
  }, [desc]);

  return (
    <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 sm:p-5">
      {loading ? (
        <div className="text-sm text-neutral-400">Loading series metadata...</div>
      ) : !detail ? (
        <div className="text-sm text-red-300">Series metadata could not be loaded.</div>
      ) : (
        <div className="flex flex-col gap-5 sm:flex-row">
          <div className="w-36 shrink-0 self-center space-y-2 sm:self-start">
            <div className="overflow-hidden rounded-lg border border-neutral-800 bg-neutral-950 aspect-[2/3]">
              {detail.coverUrl ? (
                <img src={detail.coverUrl} alt={detail.title} className="h-full w-full object-cover" />
              ) : (
                <div className="flex h-full items-center justify-center p-3 text-center text-xs text-neutral-500">
                  No Cover
                </div>
              )}
            </div>
            {onDiscover && (
              <div className="flex flex-col overflow-hidden rounded-lg border border-brand-500/40 bg-brand-950/30 text-xs">
                <label className="flex items-center justify-between gap-1 px-2 py-1.5">
                  <span className="text-[11px] text-brand-300/80">Sort</span>
                  <select
                    value={discoverSort}
                    onChange={(e) => setDiscoverSort(e.target.value as DiscoverSort)}
                    disabled={discoverDisabled || discovering}
                    aria-label="Indexer search sort order"
                    className="bg-transparent text-right text-brand-200 outline-none disabled:opacity-50"
                  >
                    <option value="seeders" className="bg-neutral-900 text-neutral-200">
                      Seeders
                    </option>
                    <option value="latest" className="bg-neutral-900 text-neutral-200">
                      Latest
                    </option>
                  </select>
                </label>
                <button
                  type="button"
                  onClick={() => onDiscover(discoverSort)}
                  disabled={discoverDisabled || discovering}
                  title={
                    detail.title
                      ? `Search the indexer (${discoverSort}) using "${detail.title}"`
                      : `Search the indexer (${discoverSort})`
                  }
                  className="inline-flex w-full items-center justify-center gap-1.5 border-t border-brand-500/40 bg-brand-600/80 px-2.5 py-1.5 font-medium text-white hover:bg-brand-500 disabled:opacity-50"
                >
                  <Search className={`h-3 w-3 ${discovering ? "animate-pulse" : ""}`} />
                  {discovering ? "Rediscovering..." : "Rediscover"}
                </button>
              </div>
            )}
          </div>

          <div className="min-w-0 flex-1 space-y-3">
            <div className="min-w-0">
              <h2 className="text-xl font-bold text-neutral-100 sm:text-2xl">{detail.title}</h2>
              {detail.altTitles && detail.altTitles.length > 0 && (
                <p className="mt-1 text-xs text-neutral-400">{detail.altTitles.join(" / ")}</p>
              )}
            </div>

            <div className="flex flex-wrap gap-1.5">
              {detail.anilistId && detail.anilistId > 0 ? (
                <a
                  href={`https://anilist.co/manga/${detail.anilistId}`}
                  target="_blank"
                  rel="noreferrer"
                  title="Open on AniList"
                  className="inline-flex items-center gap-1.5 rounded-full border border-[#02A9FF]/30 bg-[#152232] px-2.5 py-0.5 font-mono text-xs text-sky-300 hover:border-[#02A9FF]/60 hover:bg-[#1b2c42]"
                >
                  <img src={ANILIST_LOGO_URL} alt="AniList" className="h-3.5 w-3.5" />
                  {detail.anilistId}
                  <ExternalLink className="h-3 w-3 text-[#02A9FF]" />
                </a>
              ) : (
                <span className="rounded-full bg-brand-500/20 px-2.5 py-0.5 font-mono text-xs text-brand-300">
                  {detail.id}
                </span>
              )}
              {!detail.matched && (
                <span className="rounded-full bg-amber-500/20 px-2.5 py-0.5 text-xs text-amber-300">
                  Indexer Fallback
                </span>
              )}
              {showAdminBadges && detail.manualOverride && (
                <span className="rounded-full bg-sky-500/20 px-2.5 py-0.5 text-xs text-sky-300">
                  Manual Override
                </span>
              )}
              {detail.status && (
                <span className="rounded-full bg-neutral-800 px-2.5 py-0.5 text-xs text-neutral-300">
                  {fmtSeriesStatus(detail.status)}
                </span>
              )}
              {showAdminBadges && detail.normalizedKey && (
                <span className="rounded-full bg-neutral-800 px-2.5 py-0.5 text-xs text-neutral-400">
                  Key: {detail.normalizedKey}
                </span>
              )}
            </div>

            {detail.genres && detail.genres.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {detail.genres.map((g) => (
                  <span
                    key={g}
                    className="rounded-md border border-neutral-800 bg-neutral-950 px-2 py-0.5 text-xs text-neutral-300"
                  >
                    {g}
                  </span>
                ))}
              </div>
            )}

            {desc ? (
              <div>
                <div
                  ref={descRef}
                  className={`relative ${!descExpanded ? "max-h-24 overflow-hidden" : ""}`}
                >
                  <FormattedDescription text={desc} />
                  {!descExpanded && descOverflows && (
                    <div className="pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-t from-neutral-900 to-transparent" />
                  )}
                </div>
                {descOverflows && (
                  <button
                    type="button"
                    onClick={() => setDescExpanded((v) => !v)}
                    className="mt-1.5 inline-flex items-center gap-1 text-xs font-medium text-brand-400 hover:text-brand-300"
                  >
                    {descExpanded ? (
                      <>
                        Show less <ChevronUp className="h-3.5 w-3.5" />
                      </>
                    ) : (
                      <>
                        Show more <ChevronDown className="h-3.5 w-3.5" />
                      </>
                    )}
                  </button>
                )}
              </div>
            ) : (
              <p className="text-xs text-neutral-500">No description available.</p>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

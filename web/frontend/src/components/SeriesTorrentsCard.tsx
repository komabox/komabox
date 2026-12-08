// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useState, type ReactNode } from "react";
import { RefreshCw, Search } from "lucide-react";
import { fetchHealthz } from "../lib/api";
import { fmtCategory } from "../lib/format";
import type { ReleaseItem } from "../types/api";
import {
  TorrentGroupsList,
  TorrentSortSelect,
  type TorrentGroup,
  type TorrentSortBy,
} from "./TorrentGroupsList";

export type DiscoverSort = "seeders" | "latest";

export interface SeriesTorrentsCardProps {
  groups: TorrentGroup[];
  releaseCount: number;
  loading?: boolean;
  discovering?: boolean;
  discoverQuery?: string;
  hasDownloading?: boolean;
  sortBy: TorrentSortBy;
  onSortChange: (value: TorrentSortBy) => void;
  uncached: string;
  onUncachedChange: (value: string) => void;
  category: string;
  onCategoryChange: (value: string) => void;
  onReload: () => void;
  onDiscover?: (sort: DiscoverSort) => void;
  highlightedRelease?: string;
  emptyMessage?: string;
  renderFileActions?: (item: ReleaseItem) => ReactNode;
  extraControls?: ReactNode;
}

export function SeriesTorrentsCard({
  groups,
  releaseCount,
  loading = false,
  discovering = false,
  discoverQuery,
  hasDownloading = false,
  sortBy,
  onSortChange,
  uncached,
  onUncachedChange,
  category,
  onCategoryChange,
  onReload,
  onDiscover,
  highlightedRelease,
  emptyMessage = "No releases match the current filter/policy.",
  renderFileActions,
  extraControls,
}: SeriesTorrentsCardProps) {
  const [nyaaBaseUrl, setNyaaBaseUrl] = useState("");
  const [defaultCategory, setDefaultCategory] = useState("");
  const [discoverSort, setDiscoverSort] = useState<DiscoverSort>("seeders");

  useEffect(() => {
    let cancelled = false;
    void fetchHealthz().then((h) => {
      if (cancelled || !h) return;
      if (h.nyaaUrl) {
        setNyaaBaseUrl(h.nyaaUrl.replace(/\/+$/, ""));
      }
      if (h.defaultCategory) {
        setDefaultCategory(h.defaultCategory);
      }
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const defaultCategoryLabel = defaultCategory ? fmtCategory(defaultCategory) : "";

  return (
    <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <h3 className="text-sm font-semibold text-slate-100">
            Related Torrents ({groups.length}) · Releases ({releaseCount})
          </h3>
          {hasDownloading && (
            <span className="inline-flex items-center gap-1 rounded-full bg-sky-500/15 px-2 py-0.5 text-[11px] text-sky-300">
              <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-sky-400" />
              Live progress
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <TorrentSortSelect value={sortBy} onChange={onSortChange} />
          <select
            value={uncached}
            onChange={(e) => onUncachedChange(e.target.value)}
            aria-label="Filter by uncached policy"
            className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
          >
            <option value="">Policy: Server Default</option>
            <option value="p2p">Policy: P2P Fallback</option>
            <option value="debrid">Policy: Debrid-Only</option>
            <option value="hide">Policy: Hide Uncached</option>
          </select>
          <select
            value={category}
            onChange={(e) => onCategoryChange(e.target.value)}
            aria-label="Filter by category"
            className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
          >
            <option value="">
              {defaultCategoryLabel
                ? `Category: Server Default (${defaultCategoryLabel})`
                : "Category: Server Default"}
            </option>
            <option value="3_0">All Literature</option>
            <option value="3_1">English</option>
            <option value="3_2">Non-English</option>
            <option value="3_3">Raw</option>
          </select>
          <button
            type="button"
            onClick={onReload}
            disabled={loading || discovering}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500 disabled:opacity-50"
          >
            <RefreshCw className={`h-3 w-3 ${loading && !discovering ? "animate-spin" : ""}`} />
            Reload
          </button>
          {onDiscover && (
            <div className="inline-flex items-center overflow-hidden rounded-md border border-indigo-500/40 bg-indigo-950/30 text-xs">
              <select
                value={discoverSort}
                onChange={(e) => setDiscoverSort(e.target.value as DiscoverSort)}
                disabled={loading || discovering}
                aria-label="Indexer discovery sort order"
                className="bg-transparent py-1 pl-2 pr-1 text-indigo-200 outline-none disabled:opacity-50"
              >
                <option value="seeders" className="bg-slate-900 text-slate-200">
                  Seeders
                </option>
                <option value="latest" className="bg-slate-900 text-slate-200">
                  Latest
                </option>
              </select>
              <button
                type="button"
                onClick={() => onDiscover(discoverSort)}
                disabled={loading || discovering}
                title={
                  discoverQuery
                    ? `Search the indexer (${discoverSort}) using "${discoverQuery}"`
                    : `Search the indexer (${discoverSort})`
                }
                className="inline-flex items-center gap-1 border-l border-indigo-500/40 bg-indigo-600/80 px-2.5 py-1 font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
              >
                <Search className={`h-3 w-3 ${discovering ? "animate-pulse" : ""}`} />
                {discovering ? "Discovering..." : "Discover"}
              </button>
            </div>
          )}
          {extraControls}
        </div>
      </div>

      {loading && releaseCount === 0 ? (
        <div className="text-sm text-slate-400">Expanding releases...</div>
      ) : (
        <TorrentGroupsList
          groups={groups}
          dimmed={loading}
          highlightedRelease={highlightedRelease}
          nyaaBaseUrl={nyaaBaseUrl}
          showTorrentActions
          emptyMessage={emptyMessage}
          renderFileActions={renderFileActions}
        />
      )}
    </div>
  );
}

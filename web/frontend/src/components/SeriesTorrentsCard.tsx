// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Eye, FolderTree, List, RefreshCw } from "lucide-react";
import { fetchHealthz } from "../lib/api";
import { fmtCategory } from "../lib/format";
import type { ReleaseItem } from "../types/api";
import {
  ReleaseFilesList,
  TorrentGroupsList,
  TorrentSortSelect,
  type TorrentGroup,
  type TorrentSortBy,
} from "./TorrentGroupsList";

export type DiscoverSort = "seeders" | "latest";
export type SeriesViewMode = "torrents" | "files";

const VIEW_MODE_STORAGE_KEY = "komabox.seriesViewMode";

function loadStoredViewMode(): SeriesViewMode {
  try {
    const v = window.localStorage.getItem(VIEW_MODE_STORAGE_KEY);
    if (v === "files" || v === "torrents") return v;
  } catch {
    // ignore storage errors
  }
  return "torrents";
}

export function useSeriesViewMode() {
  const [viewMode, setViewModeState] = useState<SeriesViewMode>(loadStoredViewMode);
  const [showAllFiles, setShowAllFiles] = useState(false);

  const setViewMode = (mode: SeriesViewMode) => {
    setViewModeState(mode);
    try {
      window.localStorage.setItem(VIEW_MODE_STORAGE_KEY, mode);
    } catch {
      // ignore storage errors
    }
  };

  return { viewMode, setViewMode, showAllFiles, setShowAllFiles };
}

export interface SeriesTorrentsCardProps {
  groups: TorrentGroup[];
  releases?: ReleaseItem[];
  releaseCount: number;
  loading?: boolean;
  discovering?: boolean;
  hasDownloading?: boolean;
  viewMode?: SeriesViewMode;
  onViewModeChange?: (mode: SeriesViewMode) => void;
  showAllFiles?: boolean;
  onShowAllFilesChange?: (showAll: boolean) => void;
  sortBy: TorrentSortBy;
  onSortChange: (value: TorrentSortBy) => void;
  uncached: string;
  onUncachedChange: (value: string) => void;
  category: string;
  onCategoryChange: (value: string) => void;
  onReload: () => void;
  highlightedRelease?: string;
  emptyMessage?: string;
  renderTorrentActions?: (group: TorrentGroup) => ReactNode;
  renderFileActions?: (item: ReleaseItem) => ReactNode;
  extraControls?: ReactNode;
}

export function SeriesTorrentsCard({
  groups,
  releases,
  releaseCount,
  loading = false,
  discovering = false,
  hasDownloading = false,
  viewMode: controlledViewMode,
  onViewModeChange,
  showAllFiles: controlledShowAllFiles,
  onShowAllFilesChange,
  sortBy,
  onSortChange,
  uncached,
  onUncachedChange,
  category,
  onCategoryChange,
  onReload,
  highlightedRelease,
  emptyMessage = "No releases match the current filter/policy.",
  renderTorrentActions,
  renderFileActions,
  extraControls,
}: SeriesTorrentsCardProps) {
  const [nyaaBaseUrl, setNyaaBaseUrl] = useState("");
  const [defaultCategory, setDefaultCategory] = useState("");
  const internalView = useSeriesViewMode();
  const viewMode = controlledViewMode ?? internalView.viewMode;
  const handleViewModeChange = onViewModeChange ?? internalView.setViewMode;
  const showAllFiles = controlledShowAllFiles ?? internalView.showAllFiles;
  const handleShowAllFilesChange = onShowAllFilesChange ?? internalView.setShowAllFiles;

  const flatReleases = useMemo(
    () => releases ?? groups.flatMap((g) => g.items),
    [releases, groups],
  );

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
    <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <h3 className="text-sm font-semibold text-neutral-100">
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
          <div
            className="inline-flex items-center overflow-hidden rounded-md border border-neutral-700 bg-neutral-950 text-xs"
            role="group"
            aria-label="View mode"
          >
            <button
              type="button"
              onClick={() => handleViewModeChange("torrents")}
              className={`inline-flex items-center gap-1 px-2.5 py-1 transition-colors ${
                viewMode === "torrents"
                  ? "bg-brand-600/80 font-medium text-white"
                  : "text-neutral-300 hover:bg-neutral-800/70 hover:text-neutral-100"
              }`}
            >
              <FolderTree className="h-3 w-3" />
              Torrents
            </button>
            <button
              type="button"
              onClick={() => handleViewModeChange("files")}
              className={`inline-flex items-center gap-1 border-l border-neutral-700 px-2.5 py-1 transition-colors ${
                viewMode === "files"
                  ? "bg-brand-600/80 font-medium text-white"
                  : "text-neutral-300 hover:bg-neutral-800/70 hover:text-neutral-100"
              }`}
            >
              <List className="h-3 w-3" />
              Files
            </button>
          </div>
          {viewMode === "files" && (
            <button
              type="button"
              onClick={() => handleShowAllFilesChange(!showAllFiles)}
              title="Show all releases including duplicates, chapters, and unseeded items"
              className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs transition-colors ${
                showAllFiles
                  ? "border-brand-500/50 bg-brand-500/20 font-medium text-brand-200"
                  : "border-neutral-700 bg-neutral-800 text-neutral-300 hover:border-neutral-500 hover:text-neutral-100"
              }`}
            >
              <Eye className="h-3 w-3" />
              Show All
            </button>
          )}
          {viewMode === "torrents" && (
            <TorrentSortSelect value={sortBy} onChange={onSortChange} />
          )}
          <label className="inline-flex items-center gap-1.5 rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs">
            <span className="text-neutral-400">Policy</span>
            <select
              value={uncached}
              onChange={(e) => onUncachedChange(e.target.value)}
              aria-label="Filter by uncached policy"
              className="bg-transparent text-neutral-200 outline-none"
            >
              <option value="" className="bg-neutral-900 text-neutral-200">
                Default
              </option>
              <option value="p2p" className="bg-neutral-900 text-neutral-200">
                P2P Fallback
              </option>
              <option value="debrid" className="bg-neutral-900 text-neutral-200">
                Debrid-Only
              </option>
              <option value="hide" className="bg-neutral-900 text-neutral-200">
                Hide Uncached
              </option>
            </select>
          </label>
          <label className="inline-flex items-center gap-1.5 rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs">
            <span className="text-neutral-400">Category</span>
            <select
              value={category}
              onChange={(e) => onCategoryChange(e.target.value)}
              aria-label="Filter by category"
              className="bg-transparent text-neutral-200 outline-none"
            >
              <option value="" className="bg-neutral-900 text-neutral-200">
                {defaultCategoryLabel ? `Default (${defaultCategoryLabel})` : "Default"}
              </option>
              <option value="3_0" className="bg-neutral-900 text-neutral-200">
                All Literature
              </option>
              <option value="3_1" className="bg-neutral-900 text-neutral-200">
                English
              </option>
              <option value="3_2" className="bg-neutral-900 text-neutral-200">
                Non-English
              </option>
              <option value="3_3" className="bg-neutral-900 text-neutral-200">
                Raw
              </option>
            </select>
          </label>
          <button
            type="button"
            onClick={onReload}
            disabled={loading || discovering}
            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            <RefreshCw className={`h-3 w-3 ${loading && !discovering ? "animate-spin" : ""}`} />
            Reload
          </button>
          {extraControls}
        </div>
      </div>

      {loading && releaseCount === 0 ? (
        <div className="text-sm text-neutral-400">Expanding releases...</div>
      ) : viewMode === "files" ? (
        <ReleaseFilesList
          releases={flatReleases}
          dimmed={loading}
          highlightedRelease={highlightedRelease}
          emptyMessage={emptyMessage}
          renderFileActions={renderFileActions}
        />
      ) : (
        <TorrentGroupsList
          groups={groups}
          dimmed={loading}
          highlightedRelease={highlightedRelease}
          nyaaBaseUrl={nyaaBaseUrl}
          showTorrentActions
          emptyMessage={emptyMessage}
          renderTorrentActions={renderTorrentActions}
          renderFileActions={renderFileActions}
        />
      )}
    </div>
  );
}

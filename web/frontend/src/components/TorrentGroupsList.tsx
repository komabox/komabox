// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useRef, useState, type ReactNode } from "react";
import { ChevronDown, ChevronUp, ExternalLink } from "lucide-react";
import { availabilityBadgeTone, fmtAvailability, fmtBytes, fmtCategory, fmtDate, isSafeHttpUrl } from "../lib/format";
import type { ReleaseItem } from "../types/api";

export interface TorrentGroup {
  key: string;
  infoHash: string;
  nyaaId: number;
  torrentTitle: string;
  category: string;
  torrentSize: number;
  seeders: number;
  leechers: number;
  completed: number;
  publishedAt: number;
  availability: string;
  downloadProgress?: number;
  localCount: number;
  totalCount: number;
  items: ReleaseItem[];
  hasHighlighted: boolean;
}

const AVAILABILITY_RANK: Record<string, number> = {
  local: 5,
  debrid_cached: 4,
  downloading: 3,
  p2p_seeded: 2,
  uncached: 1,
};

export type TorrentSortBy = "published" | "seeders" | "availability" | "size";

export const TORRENT_SORT_OPTIONS: ReadonlyArray<{ value: TorrentSortBy; label: string }> = [
  { value: "published", label: "Newest" },
  { value: "seeders", label: "Seeders" },
  { value: "availability", label: "Availability" },
  { value: "size", label: "Size" },
];

export function TorrentSortSelect({
  value,
  onChange,
}: {
  value: TorrentSortBy;
  onChange: (value: TorrentSortBy) => void;
}) {
  return (
    <label className="inline-flex items-center gap-1.5 rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs">
      <span className="text-neutral-400">Sort</span>
      <select
        value={value}
        onChange={(e) => onChange(e.target.value as TorrentSortBy)}
        aria-label="Sort torrents"
        className="bg-transparent text-neutral-200 outline-none"
      >
        {TORRENT_SORT_OPTIONS.map((opt) => (
          <option key={opt.value} value={opt.value} className="bg-neutral-900 text-neutral-200">
            {opt.label}
          </option>
        ))}
      </select>
    </label>
  );
}

export function groupReleasesByTorrent(
  releases: ReleaseItem[],
  options?: { highlightedRelease?: string; sortBy?: TorrentSortBy },
): TorrentGroup[] {
  const highlighted = options?.highlightedRelease || "";
  const map = new Map<string, TorrentGroup>();

  for (const r of releases) {
    const key = (r.infoHash || `${r.nyaaId}:${r.torrentTitle || r.releaseToken}`).toLowerCase();
    let g = map.get(key);
    if (!g) {
      g = {
        key,
        infoHash: r.infoHash,
        nyaaId: r.nyaaId,
        torrentTitle: r.torrentTitle || r.title,
        category: r.category,
        torrentSize: r.torrentSize || 0,
        seeders: r.seeders,
        leechers: r.leechers,
        completed: r.completed,
        publishedAt: r.publishedAt,
        availability: r.availability,
        downloadProgress: r.downloadProgress,
        localCount: 0,
        totalCount: 0,
        items: [],
        hasHighlighted: false,
      };
      map.set(key, g);
    }

    g.items.push(r);
    g.totalCount++;
    if (r.availability === "local") {
      g.localCount++;
    }
    if (highlighted && r.releaseToken === highlighted) {
      g.hasHighlighted = true;
    }
    if ((AVAILABILITY_RANK[r.availability] || 0) > (AVAILABILITY_RANK[g.availability] || 0)) {
      g.availability = r.availability;
      g.downloadProgress = r.downloadProgress;
    } else if (
      r.availability === "downloading" &&
      typeof r.downloadProgress === "number" &&
      (g.downloadProgress === undefined || r.downloadProgress > g.downloadProgress)
    ) {
      g.downloadProgress = r.downloadProgress;
    }
  }

  const groups = Array.from(map.values()).map((g) => ({
    ...g,
    torrentSize:
      g.torrentSize > 0
        ? g.torrentSize
        : g.items.reduce((sum, item) => sum + (item.size || 0), 0),
  }));

  if (options?.sortBy) {
    const sortBy = options.sortBy;
    groups.sort((a, b) => {
      if (a.hasHighlighted !== b.hasHighlighted) return a.hasHighlighted ? -1 : 1;
      switch (sortBy) {
        case "seeders":
          if (b.seeders !== a.seeders) return b.seeders - a.seeders;
          return b.publishedAt - a.publishedAt;
        case "availability": {
          const rankDiff = (AVAILABILITY_RANK[b.availability] || 0) - (AVAILABILITY_RANK[a.availability] || 0);
          if (rankDiff !== 0) return rankDiff;
          return b.publishedAt - a.publishedAt;
        }
        case "size":
          if (b.torrentSize !== a.torrentSize) return b.torrentSize - a.torrentSize;
          return b.publishedAt - a.publishedAt;
        case "published":
        default:
          if (b.publishedAt !== a.publishedAt) return b.publishedAt - a.publishedAt;
          return b.seeders - a.seeders;
      }
    });
  }

  return groups;
}

interface TorrentGroupsListProps {
  groups: TorrentGroup[];
  highlightedRelease?: string;
  nyaaBaseUrl?: string;
  showTorrentActions?: boolean;
  dimmed?: boolean;
  emptyMessage?: string;
  renderTorrentActions?: (group: TorrentGroup) => ReactNode;
  renderFileActions?: (item: ReleaseItem) => ReactNode;
}

interface ReleaseRowProps {
  item: ReleaseItem;
  isHighlighted: boolean;
  highlightedRef?: React.RefObject<HTMLDivElement | null>;
  renderFileActions?: (item: ReleaseItem) => ReactNode;
}

function ReleaseRow({ item, isHighlighted, highlightedRef, renderFileActions }: ReleaseRowProps) {
  const itemPct =
    item.downloadProgress && item.downloadProgress > 0
      ? Math.round(item.downloadProgress * 100)
      : null;
  const hasVol = Boolean(item.volume) || item.volumeNumber > 0;
  const hasCh = Boolean(item.chapter) || item.chapterNumber >= 0;

  return (
    <div
      ref={isHighlighted ? highlightedRef : undefined}
      className={`rounded-lg border px-2.5 py-2 ${
        isHighlighted
          ? "border-brand-400/80 bg-brand-950/50 ring-1 ring-brand-400/50"
          : "border-neutral-800/90 bg-neutral-900/70"
      }`}
    >
      <div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="mr-0.5 break-words text-xs font-semibold text-neutral-100">
              {item.title}
            </span>
            {isHighlighted && (
              <span className="rounded-full bg-brand-500 px-2 py-0.5 text-[10px] font-semibold text-white">
                Highlighted Release
              </span>
            )}
            <span
              className={`rounded-full border px-2 py-0.5 text-[10px] font-medium ${availabilityBadgeTone(item.availability)}`}
            >
              {fmtAvailability(item.availability)}
              {itemPct !== null ? ` (${itemPct}%)` : ""}
            </span>
            {item.edition && (
              <span className="rounded-full bg-purple-500/20 px-2 py-0.5 text-[10px] text-purple-300">
                {item.edition}
              </span>
            )}
            {hasVol && (
              <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[10px] text-neutral-300">
                Vol. {item.volume || item.volumeNumber}
              </span>
            )}
            {hasCh && (
              <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[10px] text-neutral-300">
                Ch. {item.chapter || item.chapterNumber}
              </span>
            )}
            {item.group && (
              <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[10px] text-neutral-300">
                {item.group}
              </span>
            )}
            {item.format && (
              <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[10px] uppercase text-neutral-300">
                {item.format}
              </span>
            )}
            <span className="text-[11px] text-neutral-400">{fmtBytes(item.size)}</span>
          </div>

          {item.filePath && (
            <div className="[overflow-wrap:anywhere] font-mono text-[11px] text-neutral-400">
              {item.filePath}
            </div>
          )}
        </div>

        {renderFileActions && (
          <div className="flex flex-wrap gap-2 sm:shrink-0">{renderFileActions(item)}</div>
        )}
      </div>

      {item.availability === "downloading" && itemPct !== null && (
        <div className="mt-1.5 h-1.5 w-full overflow-hidden rounded-full bg-neutral-800">
          <div
            className="h-full bg-sky-500 transition-all"
            style={{ width: `${itemPct}%` }}
          />
        </div>
      )}
    </div>
  );
}

export interface ReleaseFilesListProps {
  releases: ReleaseItem[];
  dimmed?: boolean;
  highlightedRelease?: string;
  emptyMessage?: string;
  renderFileActions?: (item: ReleaseItem) => ReactNode;
}

export function ReleaseFilesList({
  releases,
  dimmed = false,
  highlightedRelease,
  emptyMessage = "No releases match the current filter/policy.",
  renderFileActions,
}: ReleaseFilesListProps) {
  const highlightedRef = useRef<HTMLDivElement | null>(null);
  const didAutoScroll = useRef(false);

  useEffect(() => {
    didAutoScroll.current = false;
  }, [highlightedRelease]);

  useEffect(() => {
    if (!highlightedRelease || didAutoScroll.current || !highlightedRef.current) return;
    didAutoScroll.current = true;
    highlightedRef.current.scrollIntoView({ behavior: "smooth", block: "center" });
  }, [highlightedRelease, releases]);

  if (releases.length === 0) {
    return (
      <div className="rounded-lg border border-dashed border-neutral-800 p-6 text-center text-sm text-neutral-400">
        {emptyMessage}
      </div>
    );
  }

  return (
    <div
      className={`space-y-2 transition-opacity duration-150 ${
        dimmed ? "pointer-events-none opacity-60" : "opacity-100"
      }`}
    >
      {releases.map((item) => (
        <ReleaseRow
          key={item.releaseToken}
          item={item}
          isHighlighted={Boolean(highlightedRelease) && item.releaseToken === highlightedRelease}
          highlightedRef={highlightedRef}
          renderFileActions={renderFileActions}
        />
      ))}
    </div>
  );
}

export function TorrentGroupsList({
  groups,
  highlightedRelease = "",
  nyaaBaseUrl = "",
  showTorrentActions = false,
  dimmed = false,
  emptyMessage = "No torrents found.",
  renderTorrentActions,
  renderFileActions,
}: TorrentGroupsListProps) {
  const [expandedKeys, setExpandedKeys] = useState<Record<string, boolean>>({});
  const highlightedRef = useRef<HTMLDivElement | null>(null);
  const didAutoScroll = useRef(false);

  useEffect(() => {
    didAutoScroll.current = false;
  }, [highlightedRelease]);

  useEffect(() => {
    if (!highlightedRelease || groups.length === 0) return;
    const match = groups.find((g) => g.hasHighlighted);
    if (!match) return;
    setExpandedKeys((prev) => (prev[match.key] ? prev : { ...prev, [match.key]: true }));
  }, [highlightedRelease, groups]);

  useEffect(() => {
    if (!highlightedRelease || didAutoScroll.current || !highlightedRef.current) return;
    didAutoScroll.current = true;
    highlightedRef.current.scrollIntoView({ behavior: "smooth", block: "center" });
  }, [groups, expandedKeys, highlightedRelease]);

  if (groups.length === 0) {
    return (
      <div className="rounded-lg border border-dashed border-neutral-800 p-6 text-center text-sm text-neutral-400">
        {emptyMessage}
      </div>
    );
  }

  return (
    <div className={`space-y-3 transition-opacity ${dimmed ? "pointer-events-none opacity-60" : ""}`}>
      {groups.map((g) => {
        const isExpanded = Boolean(expandedKeys[g.key]);
        const pct =
          g.downloadProgress && g.downloadProgress > 0
            ? Math.round(g.downloadProgress * 100)
            : null;

        return (
          <div
            key={g.key}
            className={`rounded-xl border p-4 transition-colors ${
              g.hasHighlighted
                ? "border-brand-500/70 bg-brand-950/20 ring-1 ring-brand-500/40"
                : "border-neutral-800 bg-neutral-950/70"
            }`}
          >
            <div className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between">
              <div className="min-w-0 flex-1 space-y-2">
                <div className="break-words text-sm font-semibold text-neutral-100">
                  {g.torrentTitle}
                  {showTorrentActions && g.nyaaId > 0 && isSafeHttpUrl(nyaaBaseUrl) && (
                    <>
                      {" "}
                      <a
                        href={`${nyaaBaseUrl}/view/${g.nyaaId}`}
                        target="_blank"
                        rel="noreferrer"
                        title="Open on indexer"
                        className="ml-0.5 inline-flex align-middle text-neutral-500 hover:text-brand-400"
                      >
                        <ExternalLink className="h-3.5 w-3.5" />
                      </a>
                    </>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  {g.hasHighlighted && (
                    <span className="rounded-full border border-brand-400/50 bg-brand-500/25 px-2 py-0.5 text-[11px] font-medium text-brand-200">
                      Selected Chapter Torrent
                    </span>
                  )}
                  <span
                    className={`rounded-full border px-2 py-0.5 text-[11px] font-medium ${availabilityBadgeTone(g.availability)}`}
                  >
                    {fmtAvailability(g.availability)}
                    {g.availability === "local" && g.totalCount > 1 && g.localCount < g.totalCount
                      ? ` (${g.localCount}/${g.totalCount})`
                      : g.availability === "downloading" && pct !== null
                        ? ` (${pct}%)`
                        : ""}
                  </span>
                  {g.category && (
                    <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-300">
                      {fmtCategory(g.category)}
                    </span>
                  )}
                  <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-300">
                    {g.items.length} {g.items.length === 1 ? "File" : "Files"}
                  </span>
                </div>

                <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-neutral-400">
                  <span>Size: {fmtBytes(g.torrentSize)}</span>
                  <span className="text-emerald-300">Seeds {g.seeders}</span>
                  <span className="text-sky-300">Leech {g.leechers}</span>
                  <span>Done {g.completed}</span>
                  <span>Published: {fmtDate(g.publishedAt)}</span>
                  {g.nyaaId > 0 && <span className="hidden sm:inline">Indexer #{g.nyaaId}</span>}
                </div>

                {g.infoHash && (
                  <div className="hidden break-all font-mono text-[11px] text-neutral-400 sm:block">
                    InfoHash: {g.infoHash}
                  </div>
                )}
              </div>

              <div className="flex flex-wrap gap-2 md:shrink-0 md:justify-end">
                {renderTorrentActions && renderTorrentActions(g)}
                <button
                  type="button"
                  onClick={() =>
                    setExpandedKeys((prev) => ({ ...prev, [g.key]: !isExpanded }))
                  }
                  className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-900 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                >
                  {isExpanded ? (
                    <>
                      <ChevronUp className="h-3.5 w-3.5" />
                      Hide Files ({g.items.length})
                    </>
                  ) : (
                    <>
                      <ChevronDown className="h-3.5 w-3.5" />
                      Show Files ({g.items.length})
                    </>
                  )}
                </button>
              </div>
            </div>

            {g.availability === "downloading" && pct !== null && (
              <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-neutral-800">
                <div className="h-full bg-sky-500 transition-all" style={{ width: `${pct}%` }} />
              </div>
            )}

            {isExpanded && (
              <div className="mt-2.5 space-y-1.5 border-t border-neutral-800/80 pt-2.5">
                {g.items.map((item) => (
                  <ReleaseRow
                    key={item.releaseToken}
                    item={item}
                    isHighlighted={
                      Boolean(highlightedRelease) && item.releaseToken === highlightedRelease
                    }
                    highlightedRef={highlightedRef}
                    renderFileActions={renderFileActions}
                  />
                ))}
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ReleaseItem } from "../types/api";

export interface ReaderPathOptions {
  seriesId?: string;
  uncached?: string;
  category?: string;
  viewAll?: boolean;
  page?: number;
}

export interface ReaderNavState {
  backTo?: string;
  browseFrom?: string;
  chapterLabel?: string;
  seriesTitle?: string;
}

export function buildReaderNavState(input: {
  backTo?: string;
  browseFrom?: string;
  chapterLabel?: string;
  seriesTitle?: string;
}): ReaderNavState {
  const out: ReaderNavState = {};
  if (input.backTo?.trim()) out.backTo = input.backTo.trim();
  if (input.browseFrom?.trim()) out.browseFrom = input.browseFrom.trim();
  if (input.chapterLabel?.trim()) out.chapterLabel = input.chapterLabel.trim();
  if (input.seriesTitle?.trim()) out.seriesTitle = input.seriesTitle.trim();
  return out;
}

export function buildSeriesPath(
  seriesId: string,
  options: { uncached?: string; category?: string; release?: string } = {},
  mode: "admin" | "public" = "public",
): string {
  if (!seriesId) return mode === "admin" ? "/admin/browse" : "/browse";
  const qs = new URLSearchParams();
  if (options.uncached) qs.set("uncached", options.uncached);
  if (options.category) qs.set("category", options.category);
  if (options.release) qs.set("release", options.release);
  const query = qs.toString();
  const base =
    mode === "admin"
      ? `/admin/series/${encodeURIComponent(seriesId)}`
      : `/manga/${encodeURIComponent(seriesId)}`;
  return `${base}${query ? `?${query}` : ""}`;
}

function readerPathQuery(opts: ReaderPathOptions): string {
  const qs = new URLSearchParams();
  if (opts.seriesId) qs.set("series", opts.seriesId);
  if (opts.uncached) qs.set("uncached", opts.uncached);
  if (opts.category) qs.set("category", opts.category);
  if (opts.viewAll) qs.set("view", "all");
  if (opts.page !== undefined && opts.page > 0) qs.set("page", String(opts.page));
  const query = qs.toString();
  return query ? `?${query}` : "";
}

export function buildReadPath(releaseToken: string, opts: ReaderPathOptions = {}): string {
  return `/read/${encodeURIComponent(releaseToken)}${readerPathQuery(opts)}`;
}

export function buildAdminReadPath(releaseToken: string, opts: ReaderPathOptions = {}): string {
  return `/admin/reader/${encodeURIComponent(releaseToken)}${readerPathQuery(opts)}`;
}

export interface ReaderRouteParams {
  seriesParam: string;
  uncached: string;
  category: string;
  viewAll: boolean;
  pageParam: number | null;
}

export function parseReaderRouteParams(searchParams: URLSearchParams): ReaderRouteParams {
  return {
    seriesParam: searchParams.get("series") || "",
    uncached: searchParams.get("uncached") || "",
    category: searchParams.get("category") || "",
    viewAll: searchParams.get("view") === "all" || searchParams.get("view") === "web",
    pageParam: searchParams.has("page")
      ? Math.max(0, Number(searchParams.get("page") || "0") || 0)
      : null,
  };
}

export interface ReleaseNeighbors {
  release: ReleaseItem | null;
  prev: ReleaseItem | null;
  next: ReleaseItem | null;
}

function releaseGroupKey(release: ReleaseItem): string {
  if (release.chapterNumber >= 0) return `chapter:${release.chapterNumber}`;
  if (release.volumeNumber >= 0) return `volume:${release.volumeNumber}`;
  return `release:${release.releaseToken}`;
}

function selectFromGroup(
  group: readonly ReleaseItem[] | undefined,
  current: ReleaseItem,
): ReleaseItem | null {
  if (!group) return null;
  const infoHash = current.infoHash.trim().toLowerCase();
  if (infoHash) {
    const sameTorrent = group.find(
      (release) => release.infoHash.trim().toLowerCase() === infoHash,
    );
    if (sameTorrent) return sameTorrent;
  }
  return group[0];
}

/**
 * Find prev/next for a reader chapter over the server's canonical newest-first
 * order. Reading progression walks the list in reverse: `next` is earlier in
 * the list, `prev` is later. With `dedupe`, duplicate chapter/volume groups are
 * skipped and the same-torrent sibling is preferred in the target group.
 */
export function findReleaseNeighbors(
  ordered: readonly ReleaseItem[],
  currentToken: string,
  options: { dedupe?: boolean } = {},
): ReleaseNeighbors {
  const index = ordered.findIndex((release) => release.releaseToken === currentToken);
  if (index < 0) return { release: null, prev: null, next: null };
  const release = ordered[index];

  if (!options.dedupe) {
    return {
      release,
      prev: ordered[index + 1] ?? null,
      next: ordered[index - 1] ?? null,
    };
  }

  const groups = new Map<string, ReleaseItem[]>();
  for (const item of ordered) {
    const key = releaseGroupKey(item);
    const group = groups.get(key);
    if (group) group.push(item);
    else groups.set(key, [item]);
  }
  const orderedGroups = [...groups.values()];
  const groupIndex = orderedGroups.findIndex((group) =>
    group.some((item) => item.releaseToken === currentToken),
  );

  return {
    release,
    prev: selectFromGroup(orderedGroups[groupIndex + 1], release),
    next: selectFromGroup(orderedGroups[groupIndex - 1], release),
  };
}

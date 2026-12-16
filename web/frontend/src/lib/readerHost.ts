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

/** Build a reader URL for the reader-facing shell. */
export function buildReadPath(releaseToken: string, opts: ReaderPathOptions = {}): string {
  return `/read/${encodeURIComponent(releaseToken)}${readerPathQuery(opts)}`;
}

/** Build a reader URL for the admin dashboard shell. */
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

/** Ascending reading order; volume-only releases follow numbered chapters. */
export function chapterSortKey(release: ReleaseItem): number {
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

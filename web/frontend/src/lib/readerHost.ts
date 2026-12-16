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

/** Build a reader link state object containing only non-empty navigation values. */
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

/** Build a series page URL for the admin or public reader-facing shell. */
export function buildSeriesPath(
  seriesId: string,
  options: { uncached?: string; category?: string } = {},
  mode: "admin" | "public" = "public",
): string {
  if (!seriesId) return mode === "admin" ? "/admin/browse" : "/browse";
  const qs = new URLSearchParams();
  if (options.uncached) qs.set("uncached", options.uncached);
  if (options.category) qs.set("category", options.category);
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

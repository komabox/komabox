// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

export interface ReaderPathOptions {
  seriesId?: string;
  uncached?: string;
  category?: string;
  viewAll?: boolean;
  page?: number;
}

/** Build a reader URL for the reader-facing shell. */
export function buildReadPath(releaseToken: string, opts: ReaderPathOptions = {}): string {
  const qs = new URLSearchParams();
  if (opts.seriesId) qs.set("series", opts.seriesId);
  if (opts.uncached) qs.set("uncached", opts.uncached);
  if (opts.category) qs.set("category", opts.category);
  if (opts.viewAll) qs.set("view", "all");
  if (opts.page !== undefined && opts.page > 0) qs.set("page", String(opts.page));
  const query = qs.toString();
  return `/read/${encodeURIComponent(releaseToken)}${query ? `?${query}` : ""}`;
}

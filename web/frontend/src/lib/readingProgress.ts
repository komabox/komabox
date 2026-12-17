// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { buildReadPath, buildSeriesPath } from "./readerHost.ts";

export const READING_PROGRESS_KEY = "komabox_reading_progress_v1";

export interface ReadingProgressFilters {
  uncached?: string;
  category?: string;
  viewAll?: boolean;
}

export interface ReadingProgressEntry {
  seriesId: string;
  seriesTitle: string;
  coverUrl: string;
  releaseToken: string;
  chapterLabel: string;
  page: number;
  filters: ReadingProgressFilters;
  updatedAt: number;
}

type ProgressMap = Record<string, ReadingProgressEntry>;

function normalizeFilters(raw: unknown): ReadingProgressFilters {
  if (!raw || typeof raw !== "object") return {};
  const r = raw as Record<string, unknown>;
  const filters: ReadingProgressFilters = {};
  if (typeof r.uncached === "string" && r.uncached) filters.uncached = r.uncached;
  if (typeof r.category === "string" && r.category) filters.category = r.category;
  if (r.viewAll === true) filters.viewAll = true;
  return filters;
}

function normalizeEntry(raw: unknown): ReadingProgressEntry | null {
  if (!raw || typeof raw !== "object") return null;
  const r = raw as Record<string, unknown>;
  if (typeof r.seriesId !== "string" || !r.seriesId) return null;
  if (typeof r.releaseToken !== "string" || !r.releaseToken) return null;
  if (typeof r.page !== "number" || !Number.isFinite(r.page) || r.page < 0) return null;
  const updatedAt =
    typeof r.updatedAt === "number" && Number.isFinite(r.updatedAt) ? r.updatedAt : 0;
  return {
    seriesId: r.seriesId,
    seriesTitle: typeof r.seriesTitle === "string" ? r.seriesTitle : "",
    coverUrl: typeof r.coverUrl === "string" ? r.coverUrl : "",
    releaseToken: r.releaseToken,
    chapterLabel: typeof r.chapterLabel === "string" ? r.chapterLabel : "",
    page: Math.floor(r.page),
    filters: normalizeFilters(r.filters),
    updatedAt,
  };
}

function loadMap(): ProgressMap {
  const map: ProgressMap = {};
  try {
    const raw = window.localStorage.getItem(READING_PROGRESS_KEY);
    if (!raw) return map;
    const parsed: unknown = JSON.parse(raw);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return map;
    for (const [key, value] of Object.entries(parsed as Record<string, unknown>)) {
      const entry = normalizeEntry(value);
      if (entry) map[key] = entry;
    }
  } catch {
    return {};
  }
  return map;
}

function saveMap(map: ProgressMap): void {
  try {
    window.localStorage.setItem(READING_PROGRESS_KEY, JSON.stringify(map));
  } catch {
    // Storage may be unavailable (private mode/quota); progress is best-effort.
  }
}

/** Newest updated entries first; malformed or legacy storage returns an empty list. */
export function listReadingProgress(): ReadingProgressEntry[] {
  return Object.values(loadMap()).sort((a, b) => b.updatedAt - a.updatedAt);
}

export function getReadingProgress(seriesId: string): ReadingProgressEntry | undefined {
  return loadMap()[seriesId];
}

export function findReadingProgressByRelease(
  releaseToken: string,
): ReadingProgressEntry | undefined {
  return listReadingProgress().find((entry) => entry.releaseToken === releaseToken);
}

export function saveReadingProgress(
  input: Omit<ReadingProgressEntry, "updatedAt"> & { updatedAt?: number },
): void {
  if (!input.seriesId || !input.releaseToken) return;
  const map = loadMap();
  const page =
    typeof input.page === "number" && Number.isFinite(input.page) && input.page > 0
      ? Math.floor(input.page)
      : 0;
  map[input.seriesId] = {
    seriesId: input.seriesId,
    seriesTitle: input.seriesTitle || "",
    coverUrl: input.coverUrl || "",
    releaseToken: input.releaseToken,
    chapterLabel: input.chapterLabel || "",
    page,
    filters: normalizeFilters(input.filters),
    updatedAt: input.updatedAt ?? Date.now(),
  };
  saveMap(map);
}

export function removeReadingProgress(seriesId: string): void {
  const map = loadMap();
  delete map[seriesId];
  saveMap(map);
}

export function clearReadingProgress(): void {
  try {
    window.localStorage.removeItem(READING_PROGRESS_KEY);
  } catch {
    // Storage may be unavailable (private mode/quota); progress is best-effort.
  }
}

export function resumePathForProgress(entry: ReadingProgressEntry): string {
  return buildReadPath(entry.releaseToken, {
    seriesId: entry.seriesId,
    uncached: entry.filters.uncached,
    category: entry.filters.category,
    viewAll: entry.filters.viewAll,
    page: entry.page,
  });
}

export function seriesPathForProgress(entry: ReadingProgressEntry): string {
  return buildSeriesPath(entry.seriesId, {
    uncached: entry.filters.uncached,
    category: entry.filters.category,
  });
}

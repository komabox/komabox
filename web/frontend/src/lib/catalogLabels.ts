// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  SHARED_CATEGORY_OPTIONS,
  SHARED_SETTINGS_DEFAULT_LABEL,
  SHARED_SORT_LABELS,
  SHARED_UNCACHED_POLICY_OPTIONS,
} from "./sharedMessages.generated.ts";

function sharedCategoryLabel(id: string): string {
  const found = SHARED_CATEGORY_OPTIONS.find((option) => option.id === id);
  return found?.label ?? id;
}

export const DEFAULT_OPTION_LABEL = SHARED_SETTINGS_DEFAULT_LABEL;

export const CATEGORY_OPTIONS = [
  { value: "3_1", label: sharedCategoryLabel("3_1") },
  { value: "3_0", label: sharedCategoryLabel("3_0") },
  { value: "3_2", label: sharedCategoryLabel("3_2") },
  { value: "3_3", label: sharedCategoryLabel("3_3") },
] as const;

export const CATEGORY_LABELS: Record<string, string> = Object.fromEntries(
  CATEGORY_OPTIONS.map((option) => [option.value, option.label]),
);

export function categoryLabel(raw?: string): string {
  const key = (raw || "").trim();
  if (!key) return "";
  return CATEGORY_LABELS[key] ?? (key === "default" ? DEFAULT_OPTION_LABEL : key);
}

export function sortLabel(raw?: string): string {
  const key = (raw || "").trim().toLowerCase();
  switch (key) {
    case "seeders":
      return SHARED_SORT_LABELS.seeders;
    case "id":
    case "latest":
    case "date":
      return SHARED_SORT_LABELS.latest;
    case "recent":
    case "recently_added":
    case "recently-added":
      return SHARED_SORT_LABELS.recent;
    case "leechers":
    case "active":
      return SHARED_SORT_LABELS.leechers;
    case "downloads":
    case "completed":
      return SHARED_SORT_LABELS.downloads;
    default:
      return "";
  }
}

export const SORT_OPTIONS = [
  { value: "seeders", label: sortLabel("seeders") },
  { value: "id", label: sortLabel("id") },
  { value: "recent", label: sortLabel("recent") },
  { value: "leechers", label: sortLabel("leechers") },
  { value: "downloads", label: sortLabel("downloads") },
] as const;

export function sharedUncachedPolicyLabel(id: string): string {
  return SHARED_UNCACHED_POLICY_OPTIONS.find((option) => option.id === id)?.label ?? id;
}

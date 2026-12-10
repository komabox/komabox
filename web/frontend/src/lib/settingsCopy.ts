// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

export const NYAA_WIKI_URL = "https://en.wikipedia.org/wiki/Nyaa_Torrents";

export const CATEGORY_OPTIONS = [
  { value: "3_1", label: "English" },
  { value: "3_0", label: "All Literature" },
  { value: "3_2", label: "Non-English" },
  { value: "3_3", label: "Raw" },
] as const;

export const CATEGORY_LABELS: Record<string, string> = Object.fromEntries(
  CATEGORY_OPTIONS.map((o) => [o.value, o.label]),
);

export const UNCACHED_POLICY_OPTIONS = [
  {
    value: "p2p",
    label: "P2P Fallback",
    recommended: true,
    description:
      "Streams from local storage or Debrid when cached; otherwise falls back to the embedded P2P BitTorrent engine.",
  },
  {
    value: "debrid",
    label: "Debrid-Only",
    recommended: false,
    description:
      "Queues uncached releases on the configured Debrid provider and never falls back to P2P.",
  },
  {
    value: "hide",
    label: "Hide Uncached",
    recommended: false,
    description:
      "Only shows releases available locally or cached on Debrid. Requires a bulk cache-check provider (not on-demand probe).",
  },
] as const;

export const UNCACHED_POLICY_LABELS: Record<string, string> = Object.fromEntries(
  UNCACHED_POLICY_OPTIONS.map((o) => [o.value, o.label]),
);

export const UNCACHED_POLICY_DESCRIPTIONS: Record<string, string> = Object.fromEntries(
  UNCACHED_POLICY_OPTIONS.map((o) => [o.value, o.description]),
);

export const SETTINGS_COPY = {
  indexerUrl: {
    label: "Indexer URL",
    placeholder: "https://example.com",
  },
  defaultCategory: {
    label: "Default Category",
    description: "Default language category for browse and search.",
  },
  storageLimit: {
    label: "Storage Limit (GiB, 0 = unlimited)",
    description: "For unpinned torrents, usually for P2P downloads.",
  },
  streamingSection: {
    title: "Streaming & Client Filtering",
    description: "Uncached fallback behavior and release visibility for client extensions",
  },
  defaultUncachedPolicy: {
    label: "Default Uncached Policy",
  },
  hideUncachedTorrents: {
    label: "Hide Uncached Torrents",
    description:
      "Only hides uncached torrents with 0 seeds in client apps.",
  },
  dedupVolumes: {
    label: "Deduplicate Volumes",
    description:
      "When multiple torrents contain the same volume, only show the one with the highest seeds.",
  },
  hideChapters: {
    label: "Hide Chapters",
    description:
      "Hides individual chapter releases in client apps.",
  },
  debridCacheCheckGroup: {
    title: "Debrid Providers",
    description:
      "Supports bulk cache checks while browsing — cached releases show [Debrid] badges upfront.",
  },
  debridProbeGroup: {
    title: "On-Demand Probe Providers",
    description:
      "These providers do not offer a bulk cache-check API. Releases appear as P2P while browsing; when you open one, Komabox probes the provider and streams immediately if cached, or follows your Uncached Policy if not (P2P fallback: deletes the probe and uses P2P, Debrid-Only mode: keeps it queued on the provider).",
  },
} as const;

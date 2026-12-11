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
      "Streams from local storage or Debrid when cached; otherwise stream and download directly using P2P.",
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
  dedupReleases: {
    label: "Deduplicate Releases",
    description:
      "When multiple torrents contain the same volume or chapter, only show the best one (such as non-compilation, local, or most seeds).",
  },
  hideChapters: {
    label: "Hide Chapters",
    description:
      "Hides individual chapter releases in client apps when volume releases are available.",
  },
  debridCacheCheckGroup: {
    title: "Debrid Providers",
    description:
      "Supports bulk cache checks while browsing — cached releases show [Debrid] badges upfront.",
  },
  debridProbeGroup: {
    title: "On-Demand Probe Providers",
    description:
      "No bulk cache-check API available. Komabox directly streams the file when you open a release, streaming immediately if cached or follow your Uncached Policy.",
    deleteUncachedProbe: {
      label: "Delete uncached torrent",
      description:
        "If the file is uncached in the debrid, it will be immediately deleted from your Debrid account to stop its download. The file will be downloaded locally via P2P.",
    },
  },
} as const;

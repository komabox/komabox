// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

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

export interface ReleaseSections {
  volumes: ReleaseItem[];
  chapters: ReleaseItem[];
  other: ReleaseItem[];
}

function isChapterRelease(release: ReleaseItem): boolean {
  return Boolean(release.chapter?.trim()) || release.chapterNumber >= 0;
}

function isVolumeRelease(release: ReleaseItem): boolean {
  return (
    !isChapterRelease(release) &&
    (Boolean(release.volume?.trim()) || release.volumeNumber >= 0)
  );
}

export function splitReleaseSections(releases: readonly ReleaseItem[]): ReleaseSections {
  const sections: ReleaseSections = { volumes: [], chapters: [], other: [] };
  for (const release of releases) {
    if (isChapterRelease(release)) sections.chapters.push(release);
    else if (isVolumeRelease(release)) sections.volumes.push(release);
    else sections.other.push(release);
  }
  return sections;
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
          const rankDiff =
            (AVAILABILITY_RANK[b.availability] || 0) - (AVAILABILITY_RANK[a.availability] || 0);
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

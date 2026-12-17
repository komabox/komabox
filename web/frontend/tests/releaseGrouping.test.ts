import test from "node:test";
import assert from "node:assert/strict";
import {
  groupReleasesByTorrent,
  splitReleaseSections,
  TORRENT_SORT_OPTIONS,
  type TorrentGroup,
} from "../src/lib/releaseGrouping.ts";
import type { ReleaseItem } from "../src/types/api.ts";

function release(partial: Partial<ReleaseItem> & { releaseToken: string }): ReleaseItem {
  return {
    nyaaId: 1,
    infoHash: "1111111111111111111111111111111111111111",
    fileIndex: 0,
    title: "Sample Ch. 1",
    torrentTitle: "Sample Torrent",
    volumeNumber: -1,
    chapterNumber: 1,
    category: "3_1",
    size: 100,
    seeders: 10,
    leechers: 1,
    completed: 5,
    publishedAt: 100,
    availability: "uncached",
    ...partial,
  };
}

function byKey(groups: TorrentGroup[], key: string): TorrentGroup {
  const found = groups.find((g) => g.key === key);
  assert.ok(found, `missing group ${key}`);
  return found;
}

test("groupReleasesByTorrent groups by infohash and tracks availability/counts", () => {
  const groups = groupReleasesByTorrent([
    release({
      releaseToken: "a-uncached",
      infoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      availability: "uncached",
      size: 100,
      seeders: 5,
      publishedAt: 50,
    }),
    release({
      releaseToken: "a-local",
      infoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      availability: "local",
      size: 200,
      seeders: 5,
      publishedAt: 60,
      torrentSize: 0,
      torrentTitle: "Sample Torrent",
    }),
    release({
      releaseToken: "a-debrid",
      infoHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      availability: "debrid_cached",
      size: 50,
      seeders: 8,
      publishedAt: 70,
    }),
    release({
      releaseToken: "b-downloading",
      infoHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      availability: "downloading",
      downloadProgress: 0.4,
      size: 300,
      seeders: 2,
      publishedAt: 90,
    }),
    release({
      releaseToken: "b-downloading-2",
      infoHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      availability: "downloading",
      downloadProgress: 0.7,
      size: 20,
      seeders: 3,
      publishedAt: 95,
    }),
  ]);

  assert.equal(groups.length, 2);
  const a = byKey(groups, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa");
  assert.equal(a.totalCount, 3);
  assert.equal(a.localCount, 1);
  assert.equal(a.availability, "local");
  assert.equal(a.torrentSize, 350);
  assert.equal(a.items.length, 3);

  const b = byKey(groups, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb");
  assert.equal(b.totalCount, 2);
  assert.equal(b.localCount, 0);
  assert.equal(b.availability, "downloading");
  assert.equal(b.downloadProgress, 0.7);
  assert.equal(b.torrentSize, 320);
});

test("groupReleasesByTorrent falls back to nyaaId/title key without infohash", () => {
  const groups = groupReleasesByTorrent([
    release({
      releaseToken: "x1",
      infoHash: "",
      nyaaId: 42,
      torrentTitle: "Sample Bundle",
      title: "Sample Ch. 1",
    }),
    release({
      releaseToken: "x2",
      infoHash: "",
      nyaaId: 42,
      torrentTitle: "Sample Bundle",
      title: "Sample Ch. 2",
    }),
  ]);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].key, "42:sample bundle");
  assert.equal(groups[0].totalCount, 2);
});

test("groupReleasesByTorrent highlights and sorts groups", () => {
  const groups = groupReleasesByTorrent(
    [
      release({
        releaseToken: "older-seeders",
        infoHash: "1111111111111111111111111111111111111111",
        seeders: 5,
        publishedAt: 10,
        availability: "uncached",
      }),
      release({
        releaseToken: "newer-low",
        infoHash: "2222222222222222222222222222222222222222",
        seeders: 50,
        publishedAt: 100,
        availability: "local",
        size: 10,
      }),
      release({
        releaseToken: "highlighted",
        infoHash: "3333333333333333333333333333333333333333",
        seeders: 1,
        publishedAt: 1,
        availability: "debrid_cached",
        size: 3,
      }),
    ],
    { highlightedRelease: "highlighted", sortBy: "seeders" },
  );

  assert.equal(groups[0].hasHighlighted, true);
  assert.equal(groups[0].key, "3333333333333333333333333333333333333333");
  assert.equal(groups[1].key, "2222222222222222222222222222222222222222");
  assert.equal(groups[2].key, "1111111111111111111111111111111111111111");

  assert.deepEqual(
    TORRENT_SORT_OPTIONS.map((o) => o.value),
    ["published", "seeders", "availability", "size"],
  );
});

test("splitReleaseSections separates volumes, chapters, and other files in source order", () => {
  const releases = [
    release({ releaseToken: "ch2", chapterNumber: 2 }),
    release({ releaseToken: "vol2", chapterNumber: -1, volumeNumber: 2 }),
    release({ releaseToken: "ch1", chapterNumber: 1 }),
    release({ releaseToken: "vol1", chapterNumber: -1, volumeNumber: 1 }),
    release({ releaseToken: "extra", chapterNumber: -1, volumeNumber: -1 }),
  ];

  const sections = splitReleaseSections(releases);

  assert.deepEqual(
    sections.volumes.map((item) => item.releaseToken),
    ["vol2", "vol1"],
  );
  assert.deepEqual(
    sections.chapters.map((item) => item.releaseToken),
    ["ch2", "ch1"],
  );
  assert.deepEqual(
    sections.other.map((item) => item.releaseToken),
    ["extra"],
  );

  // A chapter that also carries a volume belongs to chapters (reading progress order).
  const withVolume = splitReleaseSections([
    release({ releaseToken: "both", chapterNumber: 3, volumeNumber: 1 }),
  ]);
  assert.deepEqual(Object.keys(withVolume), ["volumes", "chapters", "other"]);
  assert.equal(withVolume.chapters[0]?.releaseToken, "both");
});

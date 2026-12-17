import test from "node:test";
import assert from "node:assert/strict";
import {
  buildAdminReadPath,
  buildReaderNavState,
  buildReadPath,
  buildSeriesPath,
  findReleaseNeighbors,
  parseReaderRouteParams,
} from "../src/lib/readerHost.ts";
import type { ReleaseItem } from "../src/types/api.ts";

function release(partial: Partial<ReleaseItem> & { releaseToken: string }): ReleaseItem {
  return {
    nyaaId: 1,
    infoHash: "1111111111111111111111111111111111111111",
    fileIndex: 0,
    title: "Sample",
    torrentTitle: "Sample Torrent",
    volumeNumber: -1,
    chapterNumber: -1,
    category: "3_1",
    size: 100,
    seeders: 1,
    leechers: 1,
    completed: 1,
    publishedAt: 100,
    availability: "local",
    ...partial,
  };
}

test("buildReadPath and buildAdminReadPath share query encoding", () => {
  const opts = {
    seriesId: "al:777",
    uncached: "p2p",
    category: "3_1",
    viewAll: true,
    page: 2,
  };
  assert.equal(
    buildReadPath("token/with space", opts),
    "/read/token%2Fwith%20space?series=al%3A777&uncached=p2p&category=3_1&view=all&page=2",
  );
  assert.equal(
    buildAdminReadPath("tok", opts),
    "/admin/reader/tok?series=al%3A777&uncached=p2p&category=3_1&view=all&page=2",
  );
  assert.equal(buildReadPath("tok"), "/read/tok");
  assert.equal(buildReadPath("tok", { page: 0 }), "/read/tok");
});

test("buildSeriesPath and buildReaderNavState share reader link semantics", () => {
  assert.equal(
    buildSeriesPath("al:777", { uncached: "p2p", category: "3_1" }, "admin"),
    "/admin/series/al%3A777?uncached=p2p&category=3_1",
  );
  assert.equal(
    buildSeriesPath("al:777", { uncached: "p2p", category: "3_1" }, "public"),
    "/manga/al%3A777?uncached=p2p&category=3_1",
  );
  assert.equal(
    buildSeriesPath("al:777", { release: "tok/1" }, "public"),
    "/manga/al%3A777?release=tok%2F1",
  );
  assert.equal(buildSeriesPath("", {}, "admin"), "/admin/browse");
  assert.equal(buildSeriesPath("", {}, "public"), "/browse");
  assert.deepEqual(
    buildReaderNavState({
      backTo: "/admin/series/al%3A777",
      chapterLabel: " ",
      seriesTitle: "",
    }),
    { backTo: "/admin/series/al%3A777" },
  );
  assert.deepEqual(
    buildReaderNavState({
      browseFrom: "/admin/browse",
      chapterLabel: "Ch. 1",
      seriesTitle: "Sample Series",
    }),
    {
      browseFrom: "/admin/browse",
      chapterLabel: "Ch. 1",
      seriesTitle: "Sample Series",
    },
  );
});

test("parseReaderRouteParams parses route state with safe page fallback", () => {
  const parsed = parseReaderRouteParams(
    new URLSearchParams("series=al:777&uncached=debrid&category=3_3&view=web&page=3"),
  );
  assert.deepEqual(parsed, {
    seriesParam: "al:777",
    uncached: "debrid",
    category: "3_3",
    viewAll: true,
    pageParam: 3,
  });
  assert.deepEqual(parseReaderRouteParams(new URLSearchParams("view=all")), {
    seriesParam: "",
    uncached: "",
    category: "",
    viewAll: true,
    pageParam: null,
  });
  assert.equal(parseReaderRouteParams(new URLSearchParams("page=nope")).pageParam, 0);
  assert.equal(parseReaderRouteParams(new URLSearchParams("page=-2")).pageParam, 0);
});

test("findReleaseNeighbors walks forward in reading order over newest-first server order", () => {
  const ordered = [
    release({ releaseToken: "ch10", chapterNumber: 10, publishedAt: 400 }),
    release({ releaseToken: "ch9", chapterNumber: 9, publishedAt: 300 }),
    release({ releaseToken: "ch8", chapterNumber: 8, publishedAt: 200 }),
  ];
  const mid = findReleaseNeighbors(ordered, "ch9");
  assert.equal(mid.release?.releaseToken, "ch9");
  assert.equal(mid.next?.releaseToken, "ch10");
  assert.equal(mid.prev?.releaseToken, "ch8");
  assert.equal(findReleaseNeighbors(ordered, "ch10").next, null);
  assert.equal(findReleaseNeighbors(ordered, "ch8").prev, null);
  assert.deepEqual(findReleaseNeighbors(ordered, "missing"), {
    release: null,
    prev: null,
    next: null,
  });
});

test("dedupe skips duplicate chapter groups and prefers same torrent", () => {
  const ordered = [
    release({ releaseToken: "ch10-g1", infoHash: "aaaa", chapterNumber: 10 }),
    release({ releaseToken: "ch10-g2", infoHash: "bbbb", chapterNumber: 10 }),
    release({ releaseToken: "ch9-g1", infoHash: "aaaa", chapterNumber: 9 }),
    release({ releaseToken: "ch9-g2", infoHash: "bbbb", chapterNumber: 9 }),
    release({ releaseToken: "vol5-g1", infoHash: "aaaa", volumeNumber: 5 }),
    release({ releaseToken: "vol1-g1", infoHash: "aaaa", volumeNumber: 1 }),
  ];
  const fromCh10G2 = findReleaseNeighbors(ordered, "ch10-g2", { dedupe: true });
  assert.equal(fromCh10G2.next, null);
  assert.equal(fromCh10G2.prev?.releaseToken, "ch9-g2");

  const fromCh9G2 = findReleaseNeighbors(ordered, "ch9-g2", { dedupe: true });
  assert.equal(fromCh9G2.next?.releaseToken, "ch10-g2");
  assert.equal(fromCh9G2.prev?.releaseToken, "vol5-g1");

  const fromCh10G1 = findReleaseNeighbors(ordered, "ch10-g1", { dedupe: true });
  assert.equal(fromCh10G1.prev?.releaseToken, "ch9-g1");
});

test("dedupe keeps volume/chapter numbers and unnumbered releases distinct", () => {
  const ordered = [
    release({ releaseToken: "ch1", chapterNumber: 1 }),
    release({ releaseToken: "vol1", volumeNumber: 1 }),
    release({ releaseToken: "extra-a", volumeNumber: -1, chapterNumber: -1 }),
    release({ releaseToken: "extra-b", volumeNumber: -1, chapterNumber: -1 }),
  ];
  const fromVol1 = findReleaseNeighbors(ordered, "vol1", { dedupe: true });
  assert.equal(fromVol1.next?.releaseToken, "ch1");
  assert.equal(fromVol1.prev?.releaseToken, "extra-a");
  const fromExtraA = findReleaseNeighbors(ordered, "extra-a", { dedupe: true });
  assert.equal(fromExtraA.prev?.releaseToken, "extra-b");
});

test("without dedupe adjacent duplicates remain navigable", () => {
  const ordered = [
    release({ releaseToken: "ch10-g1", infoHash: "aaaa", chapterNumber: 10 }),
    release({ releaseToken: "ch10-g2", infoHash: "bbbb", chapterNumber: 10 }),
    release({ releaseToken: "ch9-g1", infoHash: "aaaa", chapterNumber: 9 }),
  ];
  const fromCh10G1 = findReleaseNeighbors(ordered, "ch10-g1");
  assert.equal(fromCh10G1.prev?.releaseToken, "ch10-g2");
  const fromCh10G2 = findReleaseNeighbors(ordered, "ch10-g2");
  assert.equal(fromCh10G2.next?.releaseToken, "ch10-g1");
  assert.equal(fromCh10G2.prev?.releaseToken, "ch9-g1");
});

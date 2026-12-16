import test from "node:test";
import assert from "node:assert/strict";
import {
  buildAdminReadPath,
  buildReaderNavState,
  buildReadPath,
  buildSeriesPath,
  orderReleases,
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

test("orderReleases sorts numbered chapters, volume fallbacks, and unnumbered last", () => {
  const ordered = orderReleases([
    release({ releaseToken: "unnumbered", publishedAt: 1 }),
    release({ releaseToken: "vol-2", volumeNumber: 2, publishedAt: 1 }),
    release({ releaseToken: "ch-10", chapterNumber: 10, publishedAt: 5 }),
    release({ releaseToken: "ch-2-old", chapterNumber: 2, publishedAt: 3 }),
    release({ releaseToken: "ch-2-new", chapterNumber: 2, publishedAt: 8 }),
    release({ releaseToken: "vol-1", volumeNumber: 1, publishedAt: 2 }),
  ]);
  assert.deepEqual(
    ordered.map((r) => r.releaseToken),
    ["vol-1", "vol-2", "ch-2-old", "ch-2-new", "ch-10", "unnumbered"],
  );
});

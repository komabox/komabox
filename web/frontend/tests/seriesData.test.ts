import test from "node:test";
import assert from "node:assert/strict";
import {
  buildSeriesDetailEndpoint,
  buildSeriesReleasesEndpoint,
} from "../src/lib/seriesData.ts";

test("series data endpoint builders encode series ids and query options", () => {
  assert.equal(buildSeriesDetailEndpoint("al:777"), "/api/v1/manga/al%3A777");
  assert.equal(
    buildSeriesReleasesEndpoint("nyaa:sample series"),
    "/api/v1/manga/nyaa%3Asample%20series/releases",
  );
  assert.equal(
    buildSeriesReleasesEndpoint("al:777", {
      view: "all",
      uncached: "p2p",
      category: "3_1",
      discover: "latest",
    }),
    "/api/v1/manga/al%3A777/releases?view=all&uncached=p2p&category=3_1&discover=latest",
  );
});

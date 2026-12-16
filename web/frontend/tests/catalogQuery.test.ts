import test from "node:test";
import assert from "node:assert/strict";
import { parseCatalogQuery } from "../src/lib/catalogQuery.ts";
import { sortLabel } from "../src/lib/catalogLabels.ts";
import { buildCatalogEndpoint } from "../src/lib/transport.ts";

test("parseCatalogQuery reads URL params with defaults", () => {
  assert.deepEqual(parseCatalogQuery(new URLSearchParams("")), {
    q: "",
    category: "",
    sort: "",
    page: 1,
    nocache: false,
  });
  assert.deepEqual(
    parseCatalogQuery(
      new URLSearchParams("q=Sample+Series&category=3_3&sort=downloads&page=4&nocache=1"),
    ),
    {
      q: "Sample Series",
      category: "3_3",
      sort: "downloads",
      page: 4,
      nocache: true,
    },
  );
  assert.equal(parseCatalogQuery(new URLSearchParams("page=-3")).page, 1);
});

test("buildCatalogEndpoint builds browse/search URLs consistently", () => {
  assert.equal(buildCatalogEndpoint({ page: 1 }), "/api/v1/browse?page=1");
  assert.equal(
    buildCatalogEndpoint({
      q: "  Sample Series ",
      category: "3_1",
      sort: "id",
      page: 2,
      nocache: true,
    }),
    "/api/v1/search?page=2&category=3_1&sort=id&q=Sample+Series&nocache=1",
  );
  assert.equal(
    buildCatalogEndpoint({ q: "Sample", page: 1 }),
    "/api/v1/search?page=1&q=Sample",
  );
});

test("sortLabel unifies reader/admin labels", () => {
  assert.equal(sortLabel("id"), "Latest");
  assert.equal(sortLabel("seeders"), "Popular");
  assert.equal(sortLabel("leechers"), "Active");
  assert.equal(sortLabel("downloads"), "Most Completed");
  assert.equal(sortLabel(undefined), "");
  assert.equal(sortLabel("recent"), "Recently Added");
});

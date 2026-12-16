import test from "node:test";
import assert from "node:assert/strict";
import { withDownscaleParam } from "../src/lib/useWebReaderPrefs.ts";

test("withDownscaleParam appends only when enabled", () => {
  assert.equal(
    withDownscaleParam("/api/v1/stream/t/pages/0", true),
    "/api/v1/stream/t/pages/0?downscale=1",
  );
  assert.equal(
    withDownscaleParam("/api/v1/stream/t/pages/0?uncached=p2p", true),
    "/api/v1/stream/t/pages/0?uncached=p2p&downscale=1",
  );
  assert.equal(
    withDownscaleParam("/api/v1/stream/t/pages/0?downscale=1", true),
    "/api/v1/stream/t/pages/0?downscale=1",
  );
  assert.equal(withDownscaleParam("/api/v1/stream/t/pages/0", false), "/api/v1/stream/t/pages/0");
});

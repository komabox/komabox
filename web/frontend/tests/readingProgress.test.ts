import test from "node:test";
import assert from "node:assert/strict";
import {
  READING_PROGRESS_KEY,
  clearReadingProgress,
  findReadingProgressByRelease,
  getReadingProgress,
  listReadingProgress,
  removeReadingProgress,
  resumePathForProgress,
  saveReadingProgress,
  seriesPathForProgress,
} from "../src/lib/readingProgress.ts";

class MemoryStorage {
  private data = new Map<string, string>();
  getItem(key: string): string | null {
    return this.data.get(key) ?? null;
  }
  setItem(key: string, value: string): void {
    this.data.set(key, value);
  }
  removeItem(key: string): void {
    this.data.delete(key);
  }
  clear(): void {
    this.data.clear();
  }
}

function withWindowStorage(fn: (storage: MemoryStorage) => void): void {
  const storage = new MemoryStorage();
  const originalWindow = (globalThis as { window?: unknown }).window;
  (globalThis as { window?: unknown }).window = { localStorage: storage };
  try {
    fn(storage);
  } finally {
    if (originalWindow === undefined) delete (globalThis as { window?: unknown }).window;
    else (globalThis as { window?: unknown }).window = originalWindow;
  }
}

test("reading progress saves, lists newest-first, and resolves resume paths", () => {
  withWindowStorage((storage) => {
    saveReadingProgress({
      seriesId: "al:1",
      seriesTitle: "Sample One",
      coverUrl: "https://img.example.test/1.jpg",
      releaseToken: "tok-1",
      chapterLabel: "Ch. 1",
      page: 2,
      filters: { category: "3_1", viewAll: true },
      updatedAt: 100,
    });
    saveReadingProgress({
      seriesId: "nyaa:two",
      seriesTitle: "Sample Two",
      coverUrl: "",
      releaseToken: "tok-2",
      chapterLabel: "Vol. 2",
      page: 0,
      filters: { uncached: "p2p" },
      updatedAt: 200,
    });

    const list = listReadingProgress();
    assert.deepEqual(
      list.map((e) => e.seriesId),
      ["nyaa:two", "al:1"],
    );
    assert.equal(getReadingProgress("al:1")?.page, 2);
    assert.equal(findReadingProgressByRelease("tok-2")?.seriesTitle, "Sample Two");
    assert.equal(
      resumePathForProgress(getReadingProgress("al:1")!),
      "/read/tok-1?series=al%3A1&category=3_1&view=all&page=2",
    );
    assert.equal(
      resumePathForProgress(getReadingProgress("nyaa:two")!),
      "/read/tok-2?series=nyaa%3Atwo&uncached=p2p",
    );
    assert.equal(
      seriesPathForProgress(getReadingProgress("al:1")!),
      "/manga/al%3A1?category=3_1",
    );
    assert.equal(
      seriesPathForProgress(getReadingProgress("nyaa:two")!),
      "/manga/nyaa%3Atwo?uncached=p2p",
    );
    assert.match(storage.getItem(READING_PROGRESS_KEY) || "", /al:1/);
  });
});

test("reading progress removes one entry or clears all history", () => {
  withWindowStorage((storage) => {
    saveReadingProgress({
      seriesId: "al:1",
      seriesTitle: "Sample One",
      coverUrl: "",
      releaseToken: "tok-1",
      chapterLabel: "Ch. 1",
      page: 2,
      filters: {},
      updatedAt: 100,
    });
    saveReadingProgress({
      seriesId: "nyaa:two",
      seriesTitle: "Sample Two",
      coverUrl: "",
      releaseToken: "tok-2",
      chapterLabel: "Vol. 2",
      page: 0,
      filters: {},
      updatedAt: 200,
    });

    removeReadingProgress("al:1");
    assert.deepEqual(
      listReadingProgress().map((e) => e.seriesId),
      ["nyaa:two"],
    );
    // Missing IDs are a no-op.
    removeReadingProgress("missing");
    assert.deepEqual(
      listReadingProgress().map((e) => e.seriesId),
      ["nyaa:two"],
    );

    clearReadingProgress();
    assert.deepEqual(listReadingProgress(), []);
    assert.equal(storage.getItem(READING_PROGRESS_KEY), null);
  });
});

test("reading progress ignores malformed storage and invalid entries", () => {
  withWindowStorage((storage) => {
    storage.setItem(READING_PROGRESS_KEY, "{bad json");
    assert.deepEqual(listReadingProgress(), []);
    // Invalid progress input is ignored (no seriesId/releaseToken).
    saveReadingProgress({
      seriesId: "",
      seriesTitle: "",
      coverUrl: "",
      releaseToken: "tok",
      chapterLabel: "",
      page: 1,
      filters: {},
    });
    assert.deepEqual(listReadingProgress(), []);
  });
});

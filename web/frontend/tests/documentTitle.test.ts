import test from "node:test";
import assert from "node:assert/strict";
import { formatDocumentTitle, formatReaderTitle } from "../src/lib/documentTitle.ts";

test("formatDocumentTitle appends app name", () => {
  assert.equal(formatDocumentTitle("Home"), "Home | Komabox");
  assert.equal(formatDocumentTitle("Sample Series"), "Sample Series | Komabox");
});

test("formatReaderTitle puts chapter before series", () => {
  assert.equal(
    formatDocumentTitle(formatReaderTitle("Sample Series", "Ch. 1")),
    "Ch. 1 – Sample Series | Komabox",
  );
  assert.equal(formatReaderTitle("", "Ch. 1"), "Ch. 1");
  assert.equal(formatReaderTitle("Sample Series", ""), "Sample Series");
});

test("formatDocumentTitle supports admin brand", () => {
  assert.equal(formatDocumentTitle("Home", "Komabox Admin"), "Home | Komabox Admin");
  assert.equal(formatDocumentTitle("Downloads & Queue", "Komabox Admin"), "Downloads & Queue | Komabox Admin");
});

test("formatDocumentTitle falls back to app name", () => {
  assert.equal(formatDocumentTitle(""), "Komabox");
  assert.equal(formatDocumentTitle("   "), "Komabox");
});

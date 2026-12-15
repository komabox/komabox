// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect } from "react";

export function formatDocumentTitle(title: string, brand = "Komabox"): string {
  const trimmed = title.trim();
  return trimmed ? `${trimmed} | ${brand}` : brand;
}

export function formatReaderTitle(seriesTitle: string, chapterLabel: string): string {
  const series = seriesTitle.trim();
  const chapter = chapterLabel.trim();
  if (chapter && series) return `${chapter} – ${series}`;
  return chapter || series || "Reader";
}

export function useDocumentTitle(title: string, brand = "Komabox"): void {
  useEffect(() => {
    document.title = formatDocumentTitle(title, brand);
    return () => {
      document.title = brand;
    };
  }, [title, brand]);
}

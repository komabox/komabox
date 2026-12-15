// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { SeriesCard } from "./SeriesCard";
import { fmtRelativeTime } from "../lib/format";
import { resumePathForProgress, type ReadingProgressEntry } from "../lib/readingProgress";

export function ReaderProgressCard({
  entry,
  className = "w-36 shrink-0 sm:w-40",
}: {
  entry: ReadingProgressEntry;
  className?: string;
}) {
  return (
    <SeriesCard
      to={resumePathForProgress(entry)}
      coverUrl={entry.coverUrl}
      title={entry.seriesTitle || "Untitled series"}
      className={className}
      subtitle={
        <div className="truncate text-[11px] text-neutral-300">
          {entry.chapterLabel || "Chapter"}
        </div>
      }
      footer={
        <div className="flex items-center justify-between gap-2 text-[11px] text-neutral-400">
          <span>Page {entry.page + 1}</span>
          <span className="shrink-0">{fmtRelativeTime(entry.updatedAt)}</span>
        </div>
      }
    />
  );
}

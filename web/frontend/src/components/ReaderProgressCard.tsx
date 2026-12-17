// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Link } from "react-router-dom";
import { BookOpen } from "lucide-react";
import { SeriesCard } from "./SeriesCard";
import { fmtRelativeTime } from "../lib/format";
import {
  resumePathForProgress,
  seriesPathForProgress,
  type ReadingProgressEntry,
} from "../lib/readingProgress";

export function ReaderProgressCard({
  entry,
  className = "w-36 shrink-0 sm:w-40",
}: {
  entry: ReadingProgressEntry;
  className?: string;
}) {
  const title = entry.seriesTitle || "Untitled series";

  return (
    <SeriesCard
      to={resumePathForProgress(entry)}
      coverUrl={entry.coverUrl}
      title={title}
      className={className}
      action={
        <Link
          to={seriesPathForProgress(entry)}
          aria-label={`Open book page for ${title}`}
          title="Open book page"
          className="pointer-events-none absolute right-2 top-2 z-10 inline-flex h-9 w-9 scale-90 items-center justify-center rounded-full border border-neutral-700/80 bg-neutral-900/90 text-neutral-100 opacity-0 shadow-lg transition duration-200 ease-out group-hover:pointer-events-auto group-hover:scale-100 group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:scale-100 group-focus-within:opacity-100 hover:border-brand-400 hover:bg-brand-600 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400"
        >
          <BookOpen className="h-4 w-4" aria-hidden="true" />
        </Link>
      }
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

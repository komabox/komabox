// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Link } from "react-router-dom";
import { BookOpen, X } from "lucide-react";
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
  onRemove,
}: {
  entry: ReadingProgressEntry;
  className?: string;
  onRemove?: () => void;
}) {
  const title = entry.seriesTitle || "Untitled series";

  return (
    <SeriesCard
      to={resumePathForProgress(entry)}
      coverUrl={entry.coverUrl}
      title={title}
      className={className}
      action={
        <div className="pointer-events-none absolute right-2 top-2 z-10 flex flex-col items-end gap-1">
          <Link
            to={seriesPathForProgress(entry)}
            aria-label={`Open book page for ${title}`}
            title="Open book page"
            className="pointer-events-none inline-flex h-8 w-8 scale-90 items-center justify-center rounded-full border border-neutral-700/80 bg-neutral-900/90 text-neutral-100 opacity-0 shadow-lg transition duration-200 ease-out group-hover:pointer-events-auto group-hover:scale-100 group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:scale-100 group-focus-within:opacity-100 hover:border-brand-400 hover:bg-brand-600 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400"
          >
            <BookOpen className="h-3.5 w-3.5" aria-hidden="true" />
          </Link>
          {onRemove && (
            <button
              type="button"
              onClick={onRemove}
              aria-label={`Remove ${title} from Continue Reading`}
              title="Remove from Continue Reading"
              className="pointer-events-auto inline-flex h-8 w-8 scale-90 cursor-pointer items-center justify-center rounded-full border border-neutral-700/80 bg-neutral-900/90 text-neutral-100 opacity-100 shadow-lg transition duration-200 ease-out sm:pointer-events-none sm:opacity-0 group-hover:pointer-events-auto group-hover:scale-100 group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:scale-100 group-focus-within:opacity-100 hover:border-red-500/60 hover:bg-red-600 hover:text-white focus-visible:pointer-events-auto focus-visible:scale-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-red-400"
            >
              <X className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          )}
        </div>
      }
      subtitle={
        <div className="flex items-center justify-between gap-2 text-[11px] text-neutral-300">
          <span className="truncate">
            {entry.chapterLabel || "Chapter"} – p. {entry.page + 1}
          </span>
          <span className="shrink-0 text-neutral-400">
            {fmtRelativeTime(entry.updatedAt)}
          </span>
        </div>
      }
    />
  );
}

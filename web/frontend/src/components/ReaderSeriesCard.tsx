// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ReactNode } from "react";
import { SeriesCard } from "./SeriesCard";
import { fmtRelativeTime, fmtSeriesStatus } from "../lib/format";
import { buildSeriesPath } from "../lib/readerHost";
import type { SeriesSummary } from "../types/api";

export interface ReaderSeriesCardProps {
  series: SeriesSummary;
  subtitle?: ReactNode;
  className?: string;
}

export function ReaderSeriesCard({
  series,
  subtitle,
  className = "w-36 shrink-0 sm:w-40",
}: ReaderSeriesCardProps) {
  return (
    <SeriesCard
      to={buildSeriesPath(series.id)}
      coverUrl={series.coverUrl}
      title={series.title}
      className={className}
      subtitle={
        subtitle ?? (
          <div className="flex items-center justify-between gap-2 text-[11px] text-neutral-400">
            <span className="truncate">{fmtSeriesStatus(series.status)}</span>
            {series.latestAt > 0 && (
              <span className="shrink-0">{fmtRelativeTime(series.latestAt * 1000)}</span>
            )}
          </div>
        )
      }
    />
  );
}

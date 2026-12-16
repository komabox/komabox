// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { ChevronLeft, ChevronRight } from "lucide-react";

const CONTROL_CLASS =
  "inline-flex h-9 w-9 items-center justify-center rounded-lg border border-neutral-700 bg-neutral-800 p-0 text-neutral-200 transition-colors hover:border-neutral-500 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400 focus-visible:ring-offset-2 focus-visible:ring-offset-neutral-950 disabled:cursor-default disabled:opacity-35 disabled:hover:border-neutral-700 disabled:hover:text-neutral-200";

export function CarouselScrollButtons({
  label,
  canScrollLeft,
  canScrollRight,
  onScroll,
}: {
  label: string;
  canScrollLeft: boolean;
  canScrollRight: boolean;
  onScroll: (direction: -1 | 1) => void;
}) {
  return (
    <div className="flex shrink-0 items-center gap-1.5">
      <button
        type="button"
        onClick={() => onScroll(-1)}
        disabled={!canScrollLeft}
        aria-label={`Scroll ${label} left`}
        className={CONTROL_CLASS}
      >
        <ChevronLeft className="h-4 w-4" />
      </button>
      <button
        type="button"
        onClick={() => onScroll(1)}
        disabled={!canScrollRight}
        aria-label={`Scroll ${label} right`}
        className={CONTROL_CLASS}
      >
        <ChevronRight className="h-4 w-4" />
      </button>
    </div>
  );
}

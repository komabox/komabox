// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Info, X } from "lucide-react";

interface DiscoverHintBannerProps {
  queryTitle?: string;
  onDismiss: () => void;
}

export function DiscoverHintBanner({ queryTitle, onDismiss }: DiscoverHintBannerProps) {
  return (
    <div
      role="status"
      className="flex items-start justify-between gap-3 rounded-xl border border-indigo-500/30 bg-indigo-950/25 px-4 py-2.5 text-xs text-slate-300"
    >
      <div className="flex items-start gap-2.5">
        <Info className="mt-0.5 h-4 w-4 shrink-0 text-indigo-300" />
        <p className="leading-relaxed">
          Showing torrents already cached from recent browse results. Use{" "}
          <span className="font-semibold text-indigo-200">Discover</span> below to search{" "}
          the configured indexer
          {queryTitle ? (
            <>
              {" "}
              for <span className="font-medium text-slate-100">&ldquo;{queryTitle}&rdquo;</span>
            </>
          ) : null}{" "}
          (by <span className="text-slate-200">Seeders</span> or{" "}
          <span className="text-slate-200">Latest</span>) to find older or missing releases.
        </p>
      </div>
      <button
        type="button"
        onClick={onDismiss}
        aria-label="Dismiss discovery info"
        className="shrink-0 rounded-md p-1 text-slate-400 hover:bg-slate-800/80 hover:text-slate-200"
      >
        <X className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

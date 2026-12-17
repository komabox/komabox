// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Link } from "react-router-dom";
import { ArrowLeft, Files, Terminal } from "lucide-react";
import { useApp } from "../context/AppContext";
import { ReaderHost } from "../lib/useReaderHost";

export function ReaderPage() {
  const { token, accessToken, notify } = useApp();
  return (
    <ReaderHost
      mode="admin"
      apiToken={accessToken || token}
      onNotify={notify}
      renderChrome={(chrome) => (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-neutral-800 bg-neutral-900/90 px-3.5 py-2.5">
          <div className="flex items-center gap-2.5">
            <button
              type="button"
              onClick={chrome.goBack}
              className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              Back
            </button>
            <div>
              <h2 className="text-sm font-semibold text-neutral-100">
                {chrome.seriesTitle || "Stream Reader"}
              </h2>
              {chrome.chapterLabel && (
                <div className="truncate text-[11px] text-neutral-400">
                  {chrome.chapterLabel}
                </div>
              )}
              {chrome.uncached && (
                <div className="truncate text-[11px] text-neutral-400">
                  uncached: {chrome.uncached}
                </div>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {chrome.showAllAvailable && (
              <button
                type="button"
                onClick={chrome.toggleViewAll}
                aria-pressed={chrome.viewAll}
                title={
                  chrome.viewAll
                    ? "Showing all files in Files. Click to match the Files list."
                    : "Show all files in Files, including chapters and duplicates."
                }
                className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs ${
                  chrome.viewAll
                    ? "border-brand-500/50 bg-brand-500/20 text-brand-200 hover:bg-brand-500/30"
                    : "border-neutral-700 bg-neutral-800 text-neutral-200 hover:border-neutral-500"
                }`}
              >
                <Files className="h-3 w-3" />
                {chrome.viewAll ? "All files shown in Files" : "Show all files in Files"}
              </button>
            )}
            <Link
              to={`/admin/explorer?${new URLSearchParams({
                endpoint: "pages",
                releaseToken: chrome.decodedToken,
                uncached: chrome.uncached,
              }).toString()}`}
              title="Pages JSON"
              aria-label="Pages JSON"
              className="inline-flex items-center rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
            >
              <Terminal className="h-3 w-3" />
            </Link>
          </div>
        </div>
      )}
    />
  );
}

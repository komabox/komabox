// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { ExternalLink } from "lucide-react";
import { cleanDescription } from "../lib/format";
import type { SeriesDetail } from "../types/api";
import { FormattedDescription } from "./FormattedDescription";

interface SeriesDetailCardProps {
  detail: SeriesDetail | null;
  loading: boolean;
  showAdminBadges?: boolean;
}

export function SeriesDetailCard({
  detail,
  loading,
  showAdminBadges = false,
}: SeriesDetailCardProps) {
  const desc = cleanDescription(detail?.description);

  return (
    <section className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 sm:p-5">
      {loading ? (
        <div className="text-sm text-slate-400">Loading series metadata...</div>
      ) : !detail ? (
        <div className="text-sm text-red-300">Series metadata could not be loaded.</div>
      ) : (
        <div className="flex flex-col gap-5 sm:flex-row">
          <div className="w-36 shrink-0 self-center overflow-hidden rounded-lg border border-slate-800 bg-slate-950 aspect-[2/3] sm:self-start">
            {detail.coverUrl ? (
              <img src={detail.coverUrl} alt={detail.title} className="h-full w-full object-cover" />
            ) : (
              <div className="flex h-full items-center justify-center p-3 text-center text-xs text-slate-500">
                No Cover
              </div>
            )}
          </div>

          <div className="min-w-0 flex-1 space-y-3">
            <div className="min-w-0">
              <h2 className="text-xl font-bold text-slate-100 sm:text-2xl">{detail.title}</h2>
              {detail.altTitles && detail.altTitles.length > 0 && (
                <p className="mt-1 text-xs text-slate-400">{detail.altTitles.join(" / ")}</p>
              )}
            </div>

            <div className="flex flex-wrap gap-1.5">
              {detail.anilistId && detail.anilistId > 0 ? (
                <a
                  href={`https://anilist.co/manga/${detail.anilistId}`}
                  target="_blank"
                  rel="noreferrer"
                  title="Open on AniList"
                  className="inline-flex items-center gap-1 rounded-full bg-indigo-500/20 px-2.5 py-0.5 font-mono text-xs text-indigo-300 hover:bg-indigo-500/30"
                >
                  {detail.id}
                  <ExternalLink className="h-3 w-3" />
                </a>
              ) : (
                <span className="rounded-full bg-indigo-500/20 px-2.5 py-0.5 font-mono text-xs text-indigo-300">
                  {detail.id}
                </span>
              )}
              <span
                className={`rounded-full px-2.5 py-0.5 text-xs ${
                  detail.matched
                    ? "bg-emerald-500/20 text-emerald-300"
                    : "bg-amber-500/20 text-amber-300"
                }`}
              >
                {detail.matched ? "AniList Matched" : "Indexer Fallback"}
              </span>
              {showAdminBadges && detail.manualOverride && (
                <span className="rounded-full bg-sky-500/20 px-2.5 py-0.5 text-xs text-sky-300">
                  Manual Override
                </span>
              )}
              {detail.status && (
                <span className="rounded-full bg-slate-800 px-2.5 py-0.5 text-xs text-slate-300">
                  {detail.status}
                </span>
              )}
              {showAdminBadges && detail.normalizedKey && (
                <span className="rounded-full bg-slate-800 px-2.5 py-0.5 text-xs text-slate-400">
                  key: {detail.normalizedKey}
                </span>
              )}
            </div>

            {detail.genres && detail.genres.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {detail.genres.map((g) => (
                  <span
                    key={g}
                    className="rounded-md border border-slate-800 bg-slate-950 px-2 py-0.5 text-xs text-slate-300"
                  >
                    {g}
                  </span>
                ))}
              </div>
            )}

            {desc ? (
              <FormattedDescription text={desc} />
            ) : (
              <p className="text-xs text-slate-500">No description available.</p>
            )}
          </div>
        </div>
      )}
    </section>
  );
}

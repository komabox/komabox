// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Search } from "lucide-react";
import { useApp } from "../context/AppContext";
import { fmtSeriesStatus } from "../lib/format";
import { adminApi } from "../lib/transport";
import type { AniListResult } from "../types/api";

interface AniListMatchPickerProps {
  value: string;
  onChange: (value: string) => void;
  minId?: number;
  placeholder?: string;
  searchPlaceholder?: string;
  searchButtonLabel?: string;
}

export function AniListMatchPicker({
  value,
  onChange,
  minId = 1,
  placeholder = "AniList manga ID",
  searchPlaceholder = "Search manga title...",
  searchButtonLabel = "Search",
}: AniListMatchPickerProps) {
  const { notify } = useApp();
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<AniListResult[]>([]);
  const [searching, setSearching] = useState(false);

  const searchAniList = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!query.trim()) return;
    setSearching(true);
    try {
      const res = await adminApi.anilistSearch(query);
      setResults(res.results || []);
    } catch (err) {
      notify(err instanceof Error ? err.message : "AniList search failed", "error");
    } finally {
      setSearching(false);
    }
  };

  return (
    <div className="space-y-2">
      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
        <label className="block space-y-1 text-xs text-neutral-300">
          <span>AniList ID</span>
          <input
            type="number"
            min={minId}
            value={value}
            onChange={(e) => onChange(e.target.value)}
            placeholder={placeholder}
            className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
          />
        </label>
        <form onSubmit={searchAniList} className="flex items-end gap-2">
          <label className="block flex-1 space-y-1 text-xs text-neutral-300">
            <span>Search AniList</span>
            <div className="relative">
              <Search className="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-neutral-500" />
              <input
                type="text"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={searchPlaceholder}
                className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
            </div>
          </label>
          <button
            type="submit"
            disabled={searching}
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-2 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            {searching ? "Searching..." : searchButtonLabel}
          </button>
        </form>
      </div>

      {results.length > 0 && (
        <div className="max-h-48 space-y-1.5 overflow-y-auto rounded-lg border border-neutral-800 p-2">
          {results.map((m) => (
            <div key={m.anilistId} className="flex items-center gap-2 rounded-md bg-neutral-900/60 p-2">
              <img
                src={m.coverUrl}
                alt={m.title}
                className="h-12 w-8 shrink-0 rounded bg-neutral-900 object-cover"
              />
              <div className="min-w-0 flex-1">
                <div className="truncate text-xs font-medium text-neutral-100">{m.title}</div>
                <div className="text-[11px] text-neutral-400">
                  ID #{m.anilistId} • {fmtSeriesStatus(m.status)}
                </div>
              </div>
              <button
                type="button"
                onClick={() => onChange(String(m.anilistId))}
                className="rounded border border-neutral-700 bg-neutral-800 px-2 py-1 text-[11px] text-neutral-200 hover:border-brand-500"
              >
                Use ID
              </button>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

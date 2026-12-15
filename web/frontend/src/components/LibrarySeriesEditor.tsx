// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Search } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { fmtSeriesStatus } from "../lib/format";
import type { AniListResult } from "../types/api";

export interface LibrarySeriesEditorProps {
  normalizedTitles: string[];
  initialAniListId?: number;
  initialDisplayTitle?: string;
  initialCustomCoverUrl?: string;
  hasMapping?: boolean;
  onSaved: () => void;
  onReset: () => void;
  onCancel: () => void;
}

export function LibrarySeriesEditor({
  normalizedTitles,
  initialAniListId = 0,
  initialDisplayTitle = "",
  initialCustomCoverUrl = "",
  hasMapping = false,
  onSaved,
  onReset,
  onCancel,
}: LibrarySeriesEditorProps) {
  const { notify, confirm } = useApp();
  const [anilistId, setAnilistId] = useState(initialAniListId > 0 ? String(initialAniListId) : "");
  const [displayTitle, setDisplayTitle] = useState(initialDisplayTitle);
  const [customCover, setCustomCover] = useState(initialCustomCoverUrl);
  const [alQuery, setAlQuery] = useState("");
  const [alResults, setAlResults] = useState<AniListResult[]>([]);
  const [searchingAl, setSearchingAl] = useState(false);
  const [saving, setSaving] = useState(false);
  const [resetting, setResetting] = useState(false);

  const searchAniList = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!alQuery.trim()) return;
    setSearchingAl(true);
    try {
      const res = await apiJSON<{ results: AniListResult[] }>(
        `/admin/api/anilist/search?q=${encodeURIComponent(alQuery.trim())}`,
      );
      setAlResults(res.results || []);
    } catch (err) {
      notify(err instanceof Error ? err.message : "AniList search failed", "error");
    } finally {
      setSearchingAl(false);
    }
  };

  const save = async () => {
    setSaving(true);
    try {
      await apiJSON("/admin/api/library/series", {
        method: "PUT",
        body: JSON.stringify({
          normalizedTitles,
          anilistId: Number(anilistId || 0),
          displayTitle: displayTitle.trim(),
          customCoverUrl: customCover.trim(),
        }),
      });
      notify("Library match saved", "success");
      onSaved();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save match", "error");
    } finally {
      setSaving(false);
    }
  };

  const reset = async () => {
    const ok = await confirm({
      title: "Reset Match",
      message: `Reset mapping for "${normalizedTitles.join(", ")}" back to automatic matching?`,
      confirmLabel: "Reset",
      danger: true,
    });
    if (!ok) return;
    setResetting(true);
    try {
      await apiJSON("/admin/api/library/series/mapping", {
        method: "DELETE",
        body: JSON.stringify({ normalizedTitles }),
      });
      notify("Mapping reset", "success");
      onReset();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to reset mapping", "error");
    } finally {
      setResetting(false);
    }
  };

  const parsedId = Number(anilistId || 0);

  return (
    <div className="mt-3 space-y-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
      <div className="text-[11px] text-neutral-400">
        Key{normalizedTitles.length === 1 ? "" : "s"}:{" "}
        <span className="font-mono text-neutral-300">{normalizedTitles.join(", ")}</span>
      </div>

      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
        <label className="space-y-1 text-xs text-neutral-300">
          <span>AniList ID</span>
          <input
            type="number"
            min={0}
            value={anilistId}
            onChange={(e) => setAnilistId(e.target.value)}
            placeholder="0 for unmatched"
            className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
          />
        </label>
        <label className="space-y-1 text-xs text-neutral-300">
          <span>
            Display title{" "}
            <span className="text-neutral-500">(ignored when matched to AniList)</span>
          </span>
          <input
            type="text"
            value={displayTitle}
            onChange={(e) => setDisplayTitle(e.target.value)}
            placeholder="Optional fallback title"
            className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
          />
        </label>
      </div>

      <label className="block space-y-1 text-xs text-neutral-300">
        <span>Custom cover URL (optional)</span>
        <input
          type="url"
          value={customCover}
          onChange={(e) => setCustomCover(e.target.value)}
          placeholder="https://example.com/cover.jpg"
          className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
        />
      </label>

      <div className="space-y-2 border-t border-neutral-800 pt-3">
        <form onSubmit={searchAniList} className="flex gap-2">
          <div className="relative flex-1">
            <Search className="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-neutral-500" />
            <input
              type="text"
              value={alQuery}
              onChange={(e) => setAlQuery(e.target.value)}
              placeholder="Search AniList manga title..."
              className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
            />
          </div>
          <button
            type="submit"
            disabled={searchingAl}
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-2 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            {searchingAl ? "Searching..." : "Search AniList"}
          </button>
        </form>
        {alResults.length > 0 && (
          <div className="max-h-48 space-y-1.5 overflow-y-auto rounded-lg border border-neutral-800 p-2">
            {alResults.map((m) => (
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
                  onClick={() => setAnilistId(String(m.anilistId))}
                  className="rounded border border-neutral-700 bg-neutral-800 px-2 py-1 text-[11px] text-neutral-200 hover:border-brand-500"
                >
                  Use ID
                </button>
              </div>
            ))}
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            onClick={() => void save()}
            disabled={saving}
            className="rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-50"
          >
            {saving ? "Saving..." : "Save Match"}
          </button>
          <button
            type="button"
            onClick={onCancel}
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
          >
            Cancel
          </button>
        </div>
        <div className="flex items-center gap-2">
          {parsedId > 0 && (
            <span className="text-[11px] text-neutral-500">Matched title comes from AniList.</span>
          )}
          {hasMapping && (
            <button
              type="button"
              disabled={resetting}
              onClick={() => void reset()}
              className="rounded-lg border border-red-500/40 bg-red-500/15 px-3 py-1.5 text-xs text-red-300 hover:bg-red-500/25 disabled:opacity-50"
            >
              {resetting ? "Resetting..." : "Reset Mapping"}
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

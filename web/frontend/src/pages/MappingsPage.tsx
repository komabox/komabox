// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Search } from "lucide-react";
import { useApp } from "../context/AppContext";
import { fmtSeriesStatus } from "../lib/format";
import { apiJSON } from "../lib/api";
import type { AniListResult, MappingItem } from "../types/api";

export function MappingsPage() {
  const { notify, confirm } = useApp();
  const [searchParams] = useSearchParams();

  const [normTitle, setNormTitle] = useState(searchParams.get("norm") || "");
  const [anilistId, setAnilistId] = useState(searchParams.get("anilistId") || "");
  const [customCover, setCustomCover] = useState(searchParams.get("cover") || "");

  const [alQuery, setAlQuery] = useState("");
  const [alResults, setAlResults] = useState<AniListResult[]>([]);
  const [searchingAl, setSearchingAl] = useState(false);

  const [mappings, setMappings] = useState<MappingItem[]>([]);
  const [loading, setLoading] = useState(true);

  const loadMappings = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiJSON<{ mappings: MappingItem[] }>("/admin/api/mappings");
      setMappings(res.mappings || []);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to load mappings", "error");
    } finally {
      setLoading(false);
    }
  }, [notify]);

  useEffect(() => {
    void loadMappings();
  }, [loadMappings]);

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

  const saveMapping = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!normTitle.trim()) {
      notify("Normalized title is required", "error");
      return;
    }
    try {
      await apiJSON("/admin/api/mappings", {
        method: "PUT",
        body: JSON.stringify({
          normalizedTitle: normTitle.trim(),
          anilistId: Number(anilistId || 0),
          customCoverUrl: customCover.trim(),
        }),
      });
      notify("Mapping saved", "success");
      await loadMappings();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save mapping", "error");
    }
  };

  const resetMapping = async (normalizedTitle: string) => {
    const ok = await confirm({
      title: "Reset Mapping",
      message: `Reset mapping for "${normalizedTitle}" back to automatic matching?`,
      confirmLabel: "Reset",
      danger: true,
    });
    if (!ok) return;
    try {
      await apiJSON(`/admin/api/mappings/${encodeURIComponent(normalizedTitle)}`, {
        method: "DELETE",
      });
      notify("Mapping reset", "success");
      await loadMappings();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to reset mapping", "error");
    }
  };

  return (
    <div className="space-y-6">
      <div>
        <h2 className="text-xl font-bold text-slate-100">Catalog &amp; Mappings</h2>
        <p className="text-xs text-slate-400">
          Override automatic indexer-to-AniList matching and assign custom covers
        </p>
      </div>

      {/* Override + AniList Search */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 space-y-4">
        <h3 className="text-sm font-semibold text-slate-100">Search AniList &amp; Override Mapping</h3>
        <form onSubmit={saveMapping} className="grid grid-cols-1 gap-2.5 sm:grid-cols-4">
          <input
            type="text"
            value={normTitle}
            onChange={(e) => setNormTitle(e.target.value)}
            placeholder="Normalized indexer key (e.g. sample series)"
            className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-indigo-500"
          />
          <input
            type="number"
            value={anilistId}
            onChange={(e) => setAnilistId(e.target.value)}
            placeholder="AniList ID"
            className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-indigo-500"
          />
          <input
            type="text"
            value={customCover}
            onChange={(e) => setCustomCover(e.target.value)}
            placeholder="Optional custom cover URL"
            className="rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-sm text-slate-100 outline-none focus:border-indigo-500"
          />
          <button
            type="submit"
            className="rounded-lg bg-indigo-600 px-4 py-2 text-sm font-medium text-white hover:bg-indigo-500"
          >
            Save Override
          </button>
        </form>

        <form onSubmit={searchAniList} className="flex gap-2">
          <div className="relative flex-1">
            <Search className="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-slate-500" />
            <input
              type="text"
              value={alQuery}
              onChange={(e) => setAlQuery(e.target.value)}
              placeholder="Search AniList manga title..."
              className="w-full rounded-lg border border-slate-700 bg-slate-950 py-2 pl-9 pr-3 text-sm text-slate-100 outline-none focus:border-indigo-500"
            />
          </div>
          <button
            type="submit"
            disabled={searchingAl}
            className="rounded-lg border border-slate-700 bg-slate-800 px-4 py-2 text-sm text-slate-200 hover:border-slate-500"
          >
            {searchingAl ? "Searching..." : "Search AniList"}
          </button>
        </form>

        {alResults.length > 0 && (
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
            {alResults.map((m) => (
              <div
                key={m.anilistId}
                className="flex items-center gap-3 rounded-lg border border-slate-800 bg-slate-950/70 p-2.5"
              >
                <img
                  src={m.coverUrl}
                  alt={m.title}
                  className="h-16 w-11 shrink-0 rounded bg-slate-900 object-cover"
                />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-xs font-semibold text-slate-100">{m.title}</div>
                  <div className="text-[11px] text-slate-400">
                    ID #{m.anilistId} • {fmtSeriesStatus(m.status)}
                  </div>
                  <button
                    type="button"
                    onClick={() => setAnilistId(String(m.anilistId))}
                    className="mt-1.5 rounded border border-slate-700 bg-slate-800 px-2 py-0.5 text-[11px] text-slate-200 hover:border-indigo-500"
                  >
                    Use ID
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Saved Mappings */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4">
        <h3 className="mb-3 text-sm font-semibold text-slate-100">Series Mappings ({mappings.length})</h3>
        {loading ? (
          <div className="text-sm text-slate-400">Loading mappings...</div>
        ) : mappings.length === 0 ? (
          <div className="text-sm text-slate-400">No cached or manual series mappings yet.</div>
        ) : (
          <div className="space-y-2.5">
            {mappings.map((m) => (
              <div
                key={m.normalizedTitle}
                className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-800 bg-slate-950/70 p-3"
              >
                <div>
                  <div className="text-sm font-semibold text-slate-100">
                    {m.normalizedTitle} →{" "}
                    {m.anilistId
                      ? `AniList #${m.anilistId} (${m.matchedTitle || "Matched"})`
                      : "Unmatched Fallback"}
                  </div>
                  <div className="mt-1 flex gap-1.5">
                    <span
                      className={`rounded-full px-2 py-0.5 text-[11px] ${
                        m.manualOverride
                          ? "bg-indigo-500/20 text-indigo-300"
                          : "bg-slate-800 text-slate-300"
                      }`}
                    >
                      {m.manualOverride ? "manual override" : "auto"}
                    </span>
                    {m.customCoverUrl && (
                      <span className="rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-300">
                        custom cover
                      </span>
                    )}
                  </div>
                </div>

                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() => {
                      setNormTitle(m.normalizedTitle);
                      setAnilistId(m.anilistId ? String(m.anilistId) : "");
                      setCustomCover(m.customCoverUrl || "");
                    }}
                    className="rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
                  >
                    Edit
                  </button>
                  <button
                    type="button"
                    onClick={() => void resetMapping(m.normalizedTitle)}
                    className="rounded-md border border-red-500/40 bg-red-500/15 px-2.5 py-1 text-xs text-red-300 hover:bg-red-500/25"
                  >
                    Reset
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

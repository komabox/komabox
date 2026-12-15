// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Search } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { fmtSeriesStatus } from "../lib/format";
import type { AniListResult } from "../types/api";

export interface LibraryTorrentMatchEditorProps {
  infoHash: string;
  title: string;
  initialAniListId?: number;
  hasTorrentOverride?: boolean;
  onSaved: () => void;
  onReset: () => void;
  onCancel: () => void;
}

export function LibraryTorrentMatchEditor({
  infoHash,
  title,
  initialAniListId = 0,
  hasTorrentOverride = false,
  onSaved,
  onReset,
  onCancel,
}: LibraryTorrentMatchEditorProps) {
  const { notify, confirm } = useApp();
  const [anilistId, setAnilistId] = useState(initialAniListId > 0 ? String(initialAniListId) : "");
  const [alQuery, setAlQuery] = useState("");
  const [alResults, setAlResults] = useState<AniListResult[]>([]);
  const [searchingAl, setSearchingAl] = useState(false);
  const [saving, setSaving] = useState(false);
  const [unmatching, setUnmatching] = useState(false);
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

  const parsedId = Number(anilistId || 0);

  const save = async () => {
    setSaving(true);
    try {
      await apiJSON(`/admin/api/library/torrents/${encodeURIComponent(infoHash)}/match`, {
        method: "PUT",
        body: JSON.stringify({ anilistId: parsedId }),
      });
      notify("Torrent match saved", "success");
      onSaved();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save torrent match", "error");
    } finally {
      setSaving(false);
    }
  };

  const unmatch = async () => {
    const ok = await confirm({
      title: "Unmatch Torrent",
      message: `Mark "${title}" as unmatched? It will ignore the series mapping until reset.`,
      confirmLabel: "Unmatch",
      danger: true,
    });
    if (!ok) return;
    setUnmatching(true);
    try {
      await apiJSON(`/admin/api/library/torrents/${encodeURIComponent(infoHash)}/match`, {
        method: "PUT",
        body: JSON.stringify({ anilistId: 0 }),
      });
      notify("Torrent marked unmatched", "success");
      onSaved();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to unmatch torrent", "error");
    } finally {
      setUnmatching(false);
    }
  };

  const reset = async () => {
    const ok = await confirm({
      title: "Reset Torrent Match",
      message: `Reset the custom AniList match for "${title}" back to the series mapping?`,
      confirmLabel: "Reset",
      danger: true,
    });
    if (!ok) return;
    setResetting(true);
    try {
      await apiJSON(`/admin/api/library/torrents/${encodeURIComponent(infoHash)}/match`, {
        method: "DELETE",
      });
      notify("Torrent match reset", "success");
      onReset();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to reset torrent match", "error");
    } finally {
      setResetting(false);
    }
  };

  return (
    <div className="space-y-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3">
      <div className="text-xs text-neutral-400">
        Match only this torrent, overriding the series match.
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <label className="block space-y-1 text-xs text-neutral-300">
          <span>AniList ID</span>
          <input
            type="number"
            min={1}
            value={anilistId}
            onChange={(e) => setAnilistId(e.target.value)}
            placeholder="AniList manga ID"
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
                value={alQuery}
                onChange={(e) => setAlQuery(e.target.value)}
                placeholder="Search manga title..."
                className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
            </div>
          </label>
          <button
            type="submit"
            disabled={searchingAl}
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-2 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            {searchingAl ? "Searching..." : "Search"}
          </button>
        </form>
      </div>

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
                <div className="text-xs text-neutral-400">
                  ID #{m.anilistId} • {fmtSeriesStatus(m.status)}
                </div>
              </div>
              <button
                type="button"
                onClick={() => setAnilistId(String(m.anilistId))}
                className="rounded border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-200 hover:border-brand-500"
              >
                Use ID
              </button>
            </div>
          ))}
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          {initialAniListId > 0 && (
            <button
              type="button"
              disabled={unmatching || resetting}
              onClick={() => void unmatch()}
              className="rounded-lg border border-red-500/40 bg-red-500/15 px-3 py-1.5 text-xs text-red-300 hover:bg-red-500/25 disabled:opacity-50"
            >
              {unmatching ? "Unmatching..." : "Unmatch"}
            </button>
          )}
          {hasTorrentOverride && (
            <button
              type="button"
              disabled={resetting || unmatching}
              onClick={() => void reset()}
              className="rounded-lg border border-red-500/40 bg-red-500/15 px-3 py-1.5 text-xs text-red-300 hover:bg-red-500/25 disabled:opacity-50"
            >
              {resetting ? "Resetting..." : "Reset Torrent Match"}
            </button>
          )}
        </div>
        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            onClick={() => void save()}
            disabled={saving || parsedId <= 0}
            title={parsedId <= 0 ? "Enter an AniList ID or use Unmatch" : undefined}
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
      </div>
    </div>
  );
}

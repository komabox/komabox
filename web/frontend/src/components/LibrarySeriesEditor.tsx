// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { useApp } from "../context/AppContext";
import { adminApi } from "../lib/transport";
import { AniListMatchPicker } from "./AniListMatchPicker";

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
  const [saving, setSaving] = useState(false);
  const [resetting, setResetting] = useState(false);

  const save = async () => {
    setSaving(true);
    try {
      await adminApi.saveLibrarySeries({
        normalizedTitles,
        anilistId: Number(anilistId || 0),
        displayTitle: displayTitle.trim(),
        customCoverUrl: customCover.trim(),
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
      await adminApi.resetLibraryMapping(normalizedTitles);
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

      <div className="space-y-2.5">
        <label className="block space-y-1 text-xs text-neutral-300">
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

      <div className="border-t border-neutral-800 pt-3">
        <AniListMatchPicker
          value={anilistId}
          onChange={setAnilistId}
          minId={0}
          placeholder="0 for unmatched"
          searchPlaceholder="Search AniList manga title..."
          searchButtonLabel="Search AniList"
        />
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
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
        <div className="flex flex-wrap items-center gap-2">
          {parsedId > 0 && (
            <span className="text-[11px] text-neutral-500">Matched title comes from AniList.</span>
          )}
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
      </div>
    </div>
  );
}

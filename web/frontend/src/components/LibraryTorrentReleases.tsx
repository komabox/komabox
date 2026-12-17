// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { useApp } from "../context/AppContext";
import { adminApi } from "../lib/transport";
import type { ReleaseUnit } from "../types/api";

interface LibraryTorrentReleasesProps {
  infoHash: string;
  large?: boolean;
}

interface ReleaseUnitRowProps {
  infoHash: string;
  unit: ReleaseUnit;
  onSaved: () => void;
}

function ReleaseUnitRow({ infoHash, unit, onSaved }: ReleaseUnitRowProps) {
  const { notify } = useApp();
  const [volume, setVolume] = useState(unit.volume);
  const [chapter, setChapter] = useState(unit.chapter);
  const [busy, setBusy] = useState(false);

  const saveOverride = async (
    nextVolume: string | null,
    nextChapter: string | null,
    successMessage: string,
  ) => {
    setBusy(true);
    try {
      await adminApi.updateLibraryRelease(infoHash, {
        releaseKey: unit.releaseKey,
        volume: nextVolume,
        chapter: nextChapter,
      });
      notify(successMessage, "success");
      onSaved();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update release numbers", "error");
    } finally {
      setBusy(false);
    }
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const nextVolume = volume.trim();
    const nextChapter = chapter.trim();
    void saveOverride(
      nextVolume === unit.parsedVolume ? null : nextVolume,
      nextChapter === unit.parsedChapter ? null : nextChapter,
      "Release numbers updated",
    );
  };

  const hasOverride = unit.volumeOverrideSet || unit.chapterOverrideSet;
  const dirty = volume.trim() !== unit.volume || chapter.trim() !== unit.chapter;
  const effectiveParts = [
    unit.volume ? `Vol. ${unit.volume}` : "",
    unit.chapter ? `Ch. ${unit.chapter}` : "",
  ].filter(Boolean);

  return (
    <div className="flex flex-col gap-2 rounded-md border border-neutral-800 bg-neutral-900/60 p-2.5 sm:flex-row sm:items-center sm:justify-between">
      <div className="min-w-0 flex-1">
        <div className="break-words text-xs font-medium text-neutral-200">
          {unit.path || "(root folder)"}
        </div>
        <div className="mt-0.5 text-xs text-neutral-500">
          {unit.kind === "folder"
            ? `Folder · ${unit.pageCount || 0} ${unit.pageCount === 1 ? "page" : "pages"}`
            : "Archive"}
          {effectiveParts.length > 0 ? ` · Effective: ${effectiveParts.join(" ")}` : " · Unnumbered"}
        </div>
      </div>
      <form
        onSubmit={handleSubmit}
        className="flex flex-wrap items-center gap-1.5 sm:shrink-0 sm:justify-end"
      >
        <input
          type="text"
          inputMode="decimal"
          value={volume}
          onChange={(e) => setVolume(e.target.value)}
          placeholder="Volume"
          aria-label={`Volume for ${unit.path}`}
          className="w-20 rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1 text-xs text-neutral-100 outline-none placeholder:text-neutral-600 focus:border-brand-500"
        />
        <input
          type="text"
          inputMode="decimal"
          value={chapter}
          onChange={(e) => setChapter(e.target.value)}
          placeholder="Chapter"
          aria-label={`Chapter for ${unit.path}`}
          className="w-20 rounded-md border border-neutral-700 bg-neutral-950 px-2 py-1 text-xs text-neutral-100 outline-none placeholder:text-neutral-600 focus:border-brand-500"
        />
        <button
          type="submit"
          disabled={busy || !dirty}
          className="rounded-md border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
        >
          Save
        </button>
        {hasOverride && (
          <button
            type="button"
            disabled={busy}
            onClick={() => void saveOverride(null, null, "Release numbers reset")}
            className="rounded-md border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-400 hover:border-neutral-500 hover:text-neutral-200 disabled:opacity-40"
          >
            Reset
          </button>
        )}
      </form>
    </div>
  );
}

export function LibraryTorrentReleases({ infoHash, large: largeProp = false }: LibraryTorrentReleasesProps) {
  const { notify } = useApp();
  const [units, setUnits] = useState<ReleaseUnit[]>([]);
  const [large, setLarge] = useState(largeProp);
  const [loading, setLoading] = useState(!largeProp);

  const loadUnits = useCallback(
    async (silent = false) => {
      if (largeProp) return;
      if (!silent) setLoading(true);
      try {
        const res = await adminApi.listLibraryReleases(infoHash);
        setLarge(Boolean(res.large));
        setUnits(res.units || []);
      } catch (err) {
        notify(err instanceof Error ? err.message : "Failed to load release units", "error");
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [infoHash, largeProp, notify],
  );

  useEffect(() => {
    if (!largeProp) void loadUnits(false);
  }, [largeProp, loadUnits]);

  if (large) {
    return (
      <div className="text-xs text-amber-300">
        Large upload — hidden from user views; file list is not expanded.
      </div>
    );
  }

  if (loading) {
    return (
      <div className="flex items-center gap-1.5 text-xs text-neutral-400">
        <Loader2 className="h-3 w-3 animate-spin" />
        Loading release numbers...
      </div>
    );
  }

  if (units.length === 0) {
    return (
      <div className="text-xs text-neutral-500">
        No archive files or image folders found for this torrent.
      </div>
    );
  }

  return (
    <div className="grid gap-2">
      {units.map((unit) => (
        <ReleaseUnitRow
          key={`${unit.releaseKey}:${unit.volumeOverrideSet}:${unit.volumeOverride}:${unit.chapterOverrideSet}:${unit.chapterOverride}`}
          infoHash={infoHash}
          unit={unit}
          onSaved={() => void loadUnits(true)}
        />
      ))}
    </div>
  );
}

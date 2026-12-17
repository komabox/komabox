// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Link } from "react-router-dom";
import { Download, Minus, Pencil, Pin, PinOff, Plus, Search, Trash2 } from "lucide-react";
import { useApp } from "../context/AppContext";
import { CATEGORY_OPTIONS as SHARED_CATEGORY_OPTIONS } from "../lib/catalogLabels";
import { adminApi } from "../lib/transport";
import { buildSeriesPath } from "../lib/readerHost";
import {
  ANILIST_LOGO_URL,
  fmtBytes,
  fmtTorrentTransferState,
  isPartialTransfer,
  isQueueTransfer,
} from "../lib/format";
import type { LibrarySeries, LibraryTorrent } from "../types/api";
import { LibrarySeriesEditor } from "./LibrarySeriesEditor";
import { LibraryTorrentMatchEditor } from "./LibraryTorrentMatchEditor";
import { LibraryTorrentReleases } from "./LibraryTorrentReleases";
import { SeriesCover } from "./SeriesCover";

export interface LibrarySeriesCardProps {
  series: LibrarySeries;
  onChanged: () => void;
}

const CATEGORY_OPTIONS = [
  { value: "", label: "Uncategorized" },
  ...SHARED_CATEGORY_OPTIONS.filter((option) => option.value !== "3_0"),
];

export function LibrarySeriesCard({ series, onChanged }: LibrarySeriesCardProps) {
  const { notify, confirm, refreshOverview } = useApp();
  const [editing, setEditing] = useState(false);
  const [busyHash, setBusyHash] = useState<string | null>(null);
  const [expandedHash, setExpandedHash] = useState<string | null>(null);
  const [matchingHash, setMatchingHash] = useState<string | null>(null);

  const saveCategory = async (t: LibraryTorrent, category: string) => {
    setBusyHash(t.infoHash);
    try {
      await adminApi.updateTorrentCategory(t.infoHash, category);
      notify("Category updated", "success");
      onChanged();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update category", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const togglePin = async (t: LibraryTorrent) => {
    setBusyHash(t.infoHash);
    try {
      await adminApi.pinDownload(t.infoHash, !t.pinned);
      notify(!t.pinned ? "Pinned" : "Unpinned", "success");
      onChanged();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update pin", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const removeTorrent = async (t: LibraryTorrent) => {
    const ok = await confirm({
      title: "Remove Torrent",
      message: `Remove "${t.title || t.infoHash}" and delete its files from the torrent directory? This cannot be undone.`,
      confirmLabel: "Remove & Delete Files",
      danger: true,
    });
    if (!ok) return;
    setBusyHash(t.infoHash);
    try {
      await adminApi.removeDownload(t.infoHash, true);
      notify("Torrent removed", "success");
      onChanged();
      void refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to remove torrent", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const closeEditorAndReload = () => {
    setEditing(false);
    onChanged();
  };

  const closeMatchAndReload = () => {
    setMatchingHash(null);
    onChanged();
  };

  return (
    <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
      <div className="flex flex-col gap-4 sm:flex-row">
        <div className="w-24 shrink-0 self-center sm:self-start">
          <SeriesCover
            src={series.coverUrl}
            alt={series.title}
            className="rounded-lg border border-neutral-800"
          />
        </div>

        <div className="min-w-0 flex-1 space-y-2.5">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="min-w-0">
              <h3 className="break-words text-base font-semibold text-neutral-100">
                <Link
                  to={buildSeriesPath(series.id, {}, "admin")}
                  state={{ from: "/admin/library" }}
                  className="hover:text-brand-300 hover:underline"
                >
                  {series.title}
                </Link>
              </h3>
              {series.anilistTitle && series.anilistTitle !== series.title && (
                <div className="mt-0.5 text-xs text-neutral-400">{series.anilistTitle}</div>
              )}
              <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-neutral-500">
                <span className="font-mono">Key: {series.normalizedKey}</span>
                {series.normalizedKeys.length > 1 && (
                  <span className="font-mono">+{series.normalizedKeys.length - 1} keys</span>
                )}
                <span>
                  {series.torrentCount} {series.torrentCount === 1 ? "torrent" : "torrents"} ·{" "}
                  {fmtBytes(series.totalBytes)}
                </span>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {series.matched && series.anilistId ? (
                <a
                  href={`https://anilist.co/manga/${series.anilistId}`}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1 rounded-full border border-[#02A9FF]/30 bg-[#152232] px-2.5 py-0.5 text-[11px] text-sky-300 hover:border-[#02A9FF]/60"
                >
                  <img src={ANILIST_LOGO_URL} alt="AniList" className="h-3 w-3" />
                  #{series.anilistId}
                </a>
              ) : (
                <span className="rounded-full bg-amber-500/20 px-2.5 py-0.5 text-[11px] text-amber-300">
                  Indexer Fallback
                </span>
              )}
              {series.manualOverride && (
                <span className="rounded-full bg-sky-500/20 px-2.5 py-0.5 text-[11px] text-sky-300">
                  Manual Override
                </span>
              )}
              <button
                type="button"
                onClick={() => setEditing((v) => !v)}
                aria-expanded={editing}
                aria-label={editing ? "Close match editor" : "Edit match"}
                title={editing ? "Close match editor" : "Edit match"}
                className={`inline-flex items-center justify-center rounded p-1 hover:text-neutral-100 ${
                  editing ? "text-brand-300" : "text-neutral-400"
                }`}
              >
                <Pencil className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>

          {editing && (
            <LibrarySeriesEditor
              key={`${series.id}:${series.normalizedKeys.join(",")}:${series.anilistId || 0}`}
              normalizedTitles={series.normalizedKeys}
              initialAniListId={series.anilistId}
              initialDisplayTitle={series.displayTitle}
              initialCustomCoverUrl={series.customCoverUrl}
              hasMapping={series.hasMapping}
              onSaved={closeEditorAndReload}
              onReset={closeEditorAndReload}
              onCancel={() => setEditing(false)}
            />
          )}

          {series.torrents.length === 0 ? (
            <div className="rounded-lg border border-dashed border-neutral-800 px-3 py-2 text-xs text-neutral-500">
              No local torrents — mapping-only entry.
            </div>
          ) : (
            <div className="divide-y divide-neutral-800/80 overflow-hidden rounded-lg border border-neutral-800 bg-neutral-950/60">
              {series.torrents.map((t) => {
                const isBusy = busyHash === t.infoHash;
                const partial = !t.missing && isPartialTransfer(t.state, t.bytesDone, t.size);
                const inQueue = isQueueTransfer(t.state, t.bytesDone, t.size);
                const renderCategorySelect = () => (
                  <select
                    value={t.category || ""}
                    disabled={isBusy}
                    onChange={(e) => void saveCategory(t, e.target.value)}
                    aria-label={`Category for ${t.title}`}
                    className="rounded-md border border-neutral-700 bg-neutral-900 px-2 py-1 text-xs text-neutral-200 outline-none focus:border-brand-500 disabled:opacity-50"
                  >
                    {CATEGORY_OPTIONS.map((opt) => (
                      <option key={opt.value} value={opt.value} className="bg-neutral-900">
                        {opt.label}
                      </option>
                    ))}
                  </select>
                );
                return (
                  <div
                    key={t.infoHash}
                    onClick={() => {
                      const next = expandedHash === t.infoHash ? null : t.infoHash;
                      setExpandedHash(next);
                      if (!next) {
                        setMatchingHash((prev) => (prev === t.infoHash ? null : prev));
                      }
                    }}
                    className="cursor-pointer px-3 py-2.5"
                  >
                    <div className="relative flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                      <div className="min-w-0 flex-1 pr-8 sm:pr-0">
                        <div className="break-words text-xs font-medium text-neutral-100">
                          {t.title}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[11px] text-neutral-400">
                          {t.external && (
                            <span className="rounded-full bg-brand-500/20 px-1.5 py-0.5 text-brand-300">
                              Adopted
                            </span>
                          )}
                          {t.pinned && (
                            <span className="rounded-full bg-emerald-500/20 px-1.5 py-0.5 text-emerald-300">
                              Pinned
                            </span>
                          )}
                          {t.hasTorrentOverride && (
                            <span className="rounded-full bg-sky-500/20 px-1.5 py-0.5 text-sky-300">
                              Custom Match
                            </span>
                          )}
                          {t.large && (
                            <span className="rounded-full bg-amber-500/20 px-1.5 py-0.5 text-amber-300">
                              Large upload · Hidden from users
                            </span>
                          )}
                          <span
                            className={`rounded-full px-1.5 py-0.5 ${
                              t.missing
                                ? "bg-red-500/20 text-red-300"
                                : partial
                                  ? "bg-amber-500/20 text-amber-300"
                                  : "bg-neutral-800 text-neutral-300"
                            }`}
                          >
                            {fmtTorrentTransferState(t.state, t.missing, t.bytesDone, t.size)}
                          </span>
                          <span>
                            {partial
                              ? `${fmtBytes(t.bytesDone)} / ${fmtBytes(t.size)}`
                              : fmtBytes(t.size)}
                          </span>
                        </div>
                      </div>

                      <div
                        onClick={(e) => e.stopPropagation()}
                        className="absolute right-0 bottom-0 flex items-center gap-1.5 sm:static sm:shrink-0"
                      >
                        <div className="hidden sm:block">{renderCategorySelect()}</div>
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedHash((prev) => (prev === t.infoHash ? null : t.infoHash))
                          }
                          aria-expanded={expandedHash === t.infoHash}
                          aria-label={
                            expandedHash === t.infoHash ? "Hide releases" : "Show releases"
                          }
                          title={expandedHash === t.infoHash ? "Hide releases" : "Show releases"}
                          className="inline-flex cursor-pointer items-center justify-center rounded p-1 text-neutral-400 hover:text-neutral-100"
                        >
                          {expandedHash === t.infoHash ? (
                            <Minus className="h-3.5 w-3.5" />
                          ) : (
                            <Plus className="h-3.5 w-3.5" />
                          )}
                        </button>
                      </div>
                    </div>

                    {(expandedHash === t.infoHash || matchingHash === t.infoHash) && (
                      <div
                        onClick={(e) => e.stopPropagation()}
                        className="mt-2.5 flex flex-wrap items-center justify-between gap-2 border-t border-neutral-800/80 pt-2.5"
                      >
                        <label className="flex w-full items-center gap-2 text-[11px] text-neutral-400 sm:hidden">
                          Category
                          {renderCategorySelect()}
                        </label>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {inQueue && (
                            <Link
                              to={`/admin/downloads?hash=${encodeURIComponent(t.infoHash)}`}
                              aria-label={`Manage ${t.title} in downloads`}
                              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-200 hover:border-neutral-500"
                            >
                              <Download className="h-3 w-3" /> Manage
                            </Link>
                          )}
                          <button
                            type="button"
                            onClick={() =>
                              setMatchingHash((prev) => (prev === t.infoHash ? null : t.infoHash))
                            }
                            aria-expanded={matchingHash === t.infoHash}
                            aria-pressed={matchingHash === t.infoHash}
                            className={`inline-flex items-center gap-1 rounded-md border px-2 py-1 text-xs ${
                              matchingHash === t.infoHash
                                ? "border-brand-500 bg-brand-500/20 text-brand-200"
                                : "border-neutral-700 bg-neutral-800 text-neutral-200 hover:border-neutral-500"
                            }`}
                          >
                            <Search className="h-3 w-3" /> Match
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => void togglePin(t)}
                            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
                          >
                            {t.pinned ? (
                              <>
                                <PinOff className="h-3 w-3" /> Unpin
                              </>
                            ) : (
                              <>
                                <Pin className="h-3 w-3" /> Pin
                              </>
                            )}
                          </button>
                        </div>
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => void removeTorrent(t)}
                          className="inline-flex items-center gap-1 rounded-md border border-red-500/40 bg-red-500/15 px-2 py-1 text-xs text-red-300 hover:bg-red-500/25 disabled:opacity-50"
                        >
                          <Trash2 className="h-3 w-3" /> Delete
                        </button>
                      </div>
                    )}

                    {matchingHash === t.infoHash && (
                      <div
                        onClick={(e) => e.stopPropagation()}
                        className="mt-2.5 border-t border-neutral-800/80 pt-2.5"
                      >
                        <LibraryTorrentMatchEditor
                          key={`${t.infoHash}:${t.anilistId || 0}`}
                          infoHash={t.infoHash}
                          title={t.title}
                          initialAniListId={t.anilistId}
                          hasTorrentOverride={t.hasTorrentOverride}
                          onSaved={closeMatchAndReload}
                          onReset={closeMatchAndReload}
                          onCancel={() => setMatchingHash(null)}
                        />
                      </div>
                    )}

                    {expandedHash === t.infoHash && (
                      <div
                        onClick={(e) => e.stopPropagation()}
                        className="mt-2.5 border-t border-neutral-800/80 pt-2.5"
                      >
                        <LibraryTorrentReleases infoHash={t.infoHash} large={t.large} />
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Link } from "react-router-dom";
import {
  ChevronDown,
  ChevronRight,
  Pause,
  Pin,
  PinOff,
  Play,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtBytes, fmtDate, fmtProviderName, fmtRate, fmtTransferState } from "../lib/format";
import type { DebridTorrent, DownloadsResponse, P2PDownload } from "../types/api";

type PollSetting = "auto" | "2000" | "5000" | "10000" | "off";

function effectiveTransfer(t: P2PDownload) {
  const isSelective =
    (t.selectedTotalBytes || 0) > 0 &&
    (t.totalBytes || 0) > 0 &&
    (t.selectedTotalBytes || 0) < (t.totalBytes || 0);
  if (isSelective) {
    return {
      isSelective: true,
      progress: t.selectedProgress ?? 0,
      bytesDone: t.selectedBytesDone ?? 0,
      totalBytes: t.selectedTotalBytes ?? 0,
    };
  }
  return {
    isSelective: false,
    progress: t.progress || 0,
    bytesDone: t.bytesDone || 0,
    totalBytes: t.totalBytes || 0,
  };
}

export function DownloadsPage() {
  const { notify, confirm, refreshOverview } = useApp();
  useDocumentTitle("Downloads & Queue", "Komabox Admin");
  const [data, setData] = useState<DownloadsResponse>({ p2p: [], debrid: [] });
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [lastUpdated, setLastUpdated] = useState<Date | null>(null);
  const [pollSetting, setPollSetting] = useState<PollSetting>("auto");
  const [expandedHashes, setExpandedHashes] = useState<Record<string, boolean>>({});
  const [draftFiles, setDraftFiles] = useState<Record<string, number[]>>({});
  const [busyHash, setBusyHash] = useState<string | null>(null);
  const [busyDebridKey, setBusyDebridKey] = useState<string | null>(null);

  const fetchDownloads = useCallback(
    async (silent: boolean, forceRefresh = false) => {
      if (!silent) setRefreshing(true);
      try {
        const endpoint = forceRefresh ? "/admin/api/downloads?refresh=true" : "/admin/api/downloads";
        const res = await apiJSON<DownloadsResponse>(endpoint);
        setData({
          p2p: res.p2p || [],
          debrid: res.debrid || [],
          debridError: res.debridError,
        });
        setLastUpdated(new Date());
      } catch (err) {
        if (!silent) {
          notify(err instanceof Error ? err.message : "Failed to load downloads", "error");
        }
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [notify],
  );

  const p2pList = data.p2p || [];
  const debridList = data.debrid || [];

  const hasActiveTransfer = useMemo(() => {
    const p2pActive = p2pList.some(
      (t) =>
        t.state === "downloading" ||
        (t.state !== "paused" &&
          (effectiveTransfer(t).progress < 1 || t.downloadRateBps > 0 || t.uploadRateBps > 0)),
    );
    const debActive = debridList.some((d) => !d.ready && d.progress < 1);
    return p2pActive || debActive;
  }, [p2pList, debridList]);

  const effectiveIntervalMs = useMemo(() => {
    if (pollSetting === "off") return 0;
    if (pollSetting === "auto") return hasActiveTransfer ? 2000 : 15000;
    return Number(pollSetting);
  }, [pollSetting, hasActiveTransfer]);

  useEffect(() => {
    void fetchDownloads(false);
  }, [fetchDownloads]);

  useEffect(() => {
    if (effectiveIntervalMs <= 0) return;

    let timer: number | undefined;
    let cancelled = false;

    const schedule = () => {
      timer = window.setTimeout(async () => {
        if (cancelled) return;
        if (document.visibilityState === "visible") {
          await fetchDownloads(true);
        }
        if (!cancelled) schedule();
      }, effectiveIntervalMs);
    };
    schedule();

    const onVisibility = () => {
      if (document.visibilityState === "visible") {
        void fetchDownloads(true);
      }
    };
    document.addEventListener("visibilitychange", onVisibility);

    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [effectiveIntervalMs, fetchDownloads]);

  const totals = useMemo(() => {
    let downBps = 0;
    let upBps = 0;
    let activeCount = 0;
    for (const t of p2pList) {
      downBps += t.downloadRateBps || 0;
      upBps += t.uploadRateBps || 0;
      if (t.state === "downloading") activeCount++;
    }
    return { downBps, upBps, activeCount };
  }, [p2pList]);

  const togglePauseResume = async (t: P2PDownload) => {
    const action = t.state === "paused" ? "resume" : "pause";
    setBusyHash(t.infoHash);
    try {
      await apiJSON(`/admin/api/downloads/${t.infoHash}/${action}`, { method: "POST" });
      notify(action === "pause" ? "Torrent paused" : "Torrent resumed", "success");
      await fetchDownloads(true);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update torrent", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const togglePin = async (t: P2PDownload) => {
    setBusyHash(t.infoHash);
    try {
      await apiJSON(`/admin/api/downloads/${t.infoHash}/pin`, {
        method: "POST",
        body: JSON.stringify({ pinned: !t.pinned }),
      });
      notify(!t.pinned ? "Pinned" : "Unpinned", "success");
      await fetchDownloads(true);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update pin", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const redownload = async (t: P2PDownload) => {
    setBusyHash(t.infoHash);
    try {
      await apiJSON(`/admin/api/downloads/${t.infoHash}/resume`, { method: "POST" });
      notify("Re-download started", "success");
      await fetchDownloads(true);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to start re-download", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const removeTorrent = async (t: P2PDownload) => {
    const ok = await confirm({
      title: "Remove Torrent",
      message: `Remove "${t.name || t.infoHash}" and delete its files from the torrent directory? This cannot be undone.`,
      confirmLabel: "Remove & Delete Files",
      danger: true,
    });
    if (!ok) return;

    setBusyHash(t.infoHash);
    try {
      await apiJSON(`/admin/api/downloads/${t.infoHash}?deleteFiles=true`, {
        method: "DELETE",
      });
      notify("Torrent removed", "success");
      await Promise.all([fetchDownloads(true), refreshOverview()]);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to remove torrent", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const applyFileSelection = async (t: P2PDownload) => {
    const selected = draftFiles[t.infoHash] ?? t.selectedFiles ?? [];
    setBusyHash(t.infoHash);
    try {
      await apiJSON(`/admin/api/downloads/${t.infoHash}/files`, {
        method: "PUT",
        body: JSON.stringify({ selectedFiles: selected }),
      });
      setDraftFiles((prev) => {
        const copy = { ...prev };
        delete copy[t.infoHash];
        return copy;
      });
      notify("Updated file priorities", "success");
      await fetchDownloads(true);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update files", "error");
    } finally {
      setBusyHash(null);
    }
  };

  const toggleFileCheckbox = (t: P2PDownload, fileIndex: number) => {
    const current = draftFiles[t.infoHash] ?? t.selectedFiles ?? [];
    const next = current.includes(fileIndex)
      ? current.filter((i) => i !== fileIndex)
      : [...current, fileIndex].sort((a, b) => a - b);
    setDraftFiles((prev) => ({ ...prev, [t.infoHash]: next }));
  };

  const removeDebridTorrent = async (d: DebridTorrent) => {
    const provider = d.provider || "";
    const ok = await confirm({
      title: "Remove from Debrid?",
      message: `Remove "${d.name || d.hash || d.id}" from your ${fmtProviderName(provider) || "Debrid"} account? Local files already saved on this server will not be deleted.`,
      confirmLabel: "Remove",
      danger: true,
    });
    if (!ok) return;

    const key = `${provider}-${d.hash || d.id}`;
    setBusyDebridKey(key);
    try {
      const qs = d.hash ? `?hash=${encodeURIComponent(d.hash)}` : "";
      await apiJSON(
        `/admin/api/downloads/debrid/${encodeURIComponent(provider || "default")}/${encodeURIComponent(d.id)}${qs}`,
        { method: "DELETE" },
      );
      notify("Removed torrent from Debrid account", "success");
      await fetchDownloads(true, true);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to remove Debrid torrent", "error");
    } finally {
      setBusyDebridKey(null);
    }
  };

  return (
    <div className="space-y-6">
      {/* Header & Live Refresh Controls */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Downloads &amp; Queue</h2>
          <p className="text-xs text-neutral-400">
            Live P2P BitTorrent and Debrid transfer monitor
            {lastUpdated ? ` • Updated ${lastUpdated.toLocaleTimeString()}` : ""}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="inline-flex items-center gap-2 rounded-lg border border-neutral-800 bg-neutral-900 px-3 py-1.5 text-xs text-neutral-300">
            <span
              className={`h-2 w-2 rounded-full ${
                effectiveIntervalMs === 0
                  ? "bg-neutral-500"
                  : hasActiveTransfer
                    ? "animate-pulse bg-emerald-400"
                    : "bg-brand-400"
              }`}
            />
            <span>Auto-refresh:</span>
            <select
              value={pollSetting}
              onChange={(e) => setPollSetting(e.target.value as PollSetting)}
              className="bg-transparent text-xs font-medium text-neutral-100 outline-none"
            >
              <option value="auto" className="bg-neutral-900">
                Smart ({hasActiveTransfer ? "2s" : "15s"})
              </option>
              <option value="2000" className="bg-neutral-900">
                Every 2s
              </option>
              <option value="5000" className="bg-neutral-900">
                Every 5s
              </option>
              <option value="10000" className="bg-neutral-900">
                Every 10s
              </option>
              <option value="off" className="bg-neutral-900">
                Paused
              </option>
            </select>
          </div>
          <button
            type="button"
            onClick={() => void fetchDownloads(false, true)}
            disabled={refreshing}
            className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-60"
          >
            <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
            Refresh
          </button>
        </div>
      </div>

      {/* Live Metrics Summary */}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-3.5">
          <div className="text-[11px] uppercase tracking-wider text-neutral-400">Local Library</div>
          <div className="mt-1 text-lg font-semibold text-neutral-100">
            {p2pList.length}{" "}
            <span className="text-xs font-normal text-neutral-400">({totals.activeCount} downloading)</span>
          </div>
        </div>
        <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-3.5">
          <div className="text-[11px] uppercase tracking-wider text-neutral-400">Download Speed</div>
          <div className="mt-1 text-lg font-semibold text-sky-300">↓ {fmtRate(totals.downBps)}</div>
        </div>
        <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-3.5">
          <div className="text-[11px] uppercase tracking-wider text-neutral-400">Upload Speed</div>
          <div className="mt-1 text-lg font-semibold text-emerald-300">↑ {fmtRate(totals.upBps)}</div>
        </div>
        <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-3.5">
          <div className="text-[11px] uppercase tracking-wider text-neutral-400">Debrid Cloud</div>
          <div className="mt-1 text-lg font-semibold text-neutral-100">{debridList.length}</div>
        </div>
      </div>

      {/* Local Transfers & Library */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <div className="mb-3 flex items-center justify-between">
          <h3 className="text-sm font-semibold text-neutral-100">Local Transfers &amp; Library</h3>
          <span className="text-xs text-neutral-400">{p2pList.length} tracked</span>
        </div>

        {loading ? (
          <div className="text-sm text-neutral-400">Loading transfers...</div>
        ) : p2pList.length === 0 ? (
          <div className="rounded-lg border border-dashed border-neutral-800 p-6 text-center text-sm text-neutral-400">
            No active or local downloads. Download a release or stream an uncached item to start a transfer.
          </div>
        ) : (
          <div className="space-y-3">
            {p2pList.map((t) => {
              const eff = effectiveTransfer(t);
              const pct = Math.min(100, Math.round(eff.progress * 100));
              const ratio = t.bytesDone > 0 ? (t.bytesUploaded / t.bytesDone).toFixed(2) : "0.00";
              const isExpanded = Boolean(expandedHashes[t.infoHash]);
              const selectedSet = draftFiles[t.infoHash] ?? t.selectedFiles ?? [];
              const hasDraft = draftFiles[t.infoHash] !== undefined;
              const isBusy = busyHash === t.infoHash;

              return (
                <div
                  key={t.infoHash}
                  className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3.5"
                >
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <div className="break-words text-sm font-semibold text-neutral-100">
                        {t.seriesId ? (
                          <Link
                            to={`/admin/series/${encodeURIComponent(t.seriesId)}`}
                            state={{ from: "/admin/downloads" }}
                            className="hover:text-brand-300 hover:underline"
                          >
                            {t.name || t.infoHash}
                          </Link>
                        ) : (
                          t.name || t.infoHash
                        )}
                      </div>
                      <div className="mt-1.5 flex flex-wrap gap-1.5">
                        {t.source === "debrid" ? (
                          <span className="rounded-full bg-violet-500/20 px-2 py-0.5 text-[11px] text-violet-300">
                            Debrid{t.provider ? ` · ${fmtProviderName(t.provider)}` : ""}
                          </span>
                        ) : (
                          !t.external && (
                            <span className="rounded-full bg-sky-500/15 px-2 py-0.5 text-[11px] text-sky-300">
                              P2P
                            </span>
                          )
                        )}
                        {t.external && (
                          <span className="rounded-full bg-brand-500/20 px-2 py-0.5 text-[11px] text-brand-300">
                            Adopted
                          </span>
                        )}
                        {t.pinned && (
                          <span className="rounded-full bg-emerald-500/20 px-2 py-0.5 text-[11px] text-emerald-300">
                            Pinned
                          </span>
                        )}
                        <span
                          className={`rounded-full px-2 py-0.5 text-[11px] ${
                            t.missing
                              ? "bg-red-500/20 text-red-300"
                              : "bg-neutral-800 text-neutral-300"
                          }`}
                        >
                          {fmtTransferState(t.missing ? "missing" : t.state)}
                        </span>
                      </div>
                    </div>

                    <div className="flex flex-wrap gap-1.5 sm:shrink-0 sm:justify-end">
                      {t.missing && (
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => void redownload(t)}
                          className="inline-flex items-center gap-1 rounded-md border border-sky-500/40 bg-sky-500/15 px-2.5 py-1 text-xs text-sky-300 hover:bg-sky-500/25 disabled:opacity-50"
                        >
                          <RefreshCw className="h-3 w-3" /> Re-download
                        </button>
                      )}

                      <button
                        type="button"
                        disabled={isBusy}
                        onClick={() => void togglePauseResume(t)}
                        className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
                      >
                        {t.state === "paused" ? (
                          <>
                            <Play className="h-3 w-3" /> Resume
                          </>
                        ) : (
                          <>
                            <Pause className="h-3 w-3" /> Pause
                          </>
                        )}
                      </button>

                      <button
                        type="button"
                        disabled={isBusy}
                        onClick={() => void togglePin(t)}
                        className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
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

                      <button
                        type="button"
                        disabled={isBusy}
                        onClick={() => void removeTorrent(t)}
                        className="inline-flex items-center gap-1 rounded-md border border-red-500/40 bg-red-500/15 px-2.5 py-1 text-xs text-red-300 hover:bg-red-500/25 disabled:opacity-50"
                      >
                        <Trash2 className="h-3 w-3" /> Remove
                      </button>
                    </div>
                  </div>

                  {/* Progress bar */}
                  <div className="my-2.5 h-2 w-full overflow-hidden rounded-full bg-neutral-800">
                    <div
                      className={`h-full transition-all duration-300 ${
                        t.state === "paused"
                          ? "bg-neutral-500"
                          : pct >= 100
                            ? "bg-emerald-500"
                            : "bg-brand-500"
                      }`}
                      style={{ width: `${pct}%` }}
                    />
                  </div>

                  <div className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-neutral-400">
                    <span className="font-medium text-neutral-200">{pct}%</span>
                    <span>
                      {fmtBytes(eff.bytesDone)}
                      {eff.totalBytes > 0 ? ` / ${fmtBytes(eff.totalBytes)}` : ""}
                      {eff.isSelective ? ` selected (${fmtBytes(t.totalBytes)} total)` : ""}
                    </span>
                    <span className="text-sky-300">↓ {fmtRate(t.downloadRateBps)}</span>
                    {t.source !== "debrid" && (
                      <>
                        <span className="text-emerald-300">↑ {fmtRate(t.uploadRateBps)}</span>
                        <span>Ratio {ratio}</span>
                        <span>
                          Peers {t.peers} (Seeds {t.seeders})
                        </span>
                      </>
                    )}
                  </div>

                  {t.files && t.files.length > 1 && (
                    <div className="mt-2.5 border-t border-neutral-800 pt-2">
                      <button
                        type="button"
                        onClick={() =>
                          setExpandedHashes((prev) => ({
                            ...prev,
                            [t.infoHash]: !isExpanded,
                          }))
                        }
                        className="inline-flex items-center gap-1 text-xs text-neutral-400 hover:text-neutral-200"
                      >
                        {isExpanded ? (
                          <ChevronDown className="h-3.5 w-3.5" />
                        ) : (
                          <ChevronRight className="h-3.5 w-3.5" />
                        )}
                        Files ({t.files.length})
                      </button>

                      {isExpanded && (
                        <div className="mt-2 space-y-1.5 pl-2">
                          <div className="max-h-56 space-y-1 overflow-y-auto pr-1">
                            {t.files.map((f) => (
                              <label
                                key={f.fileIndex}
                                className="flex cursor-pointer items-center gap-2 text-xs text-neutral-300 hover:text-white"
                              >
                                <input
                                  type="checkbox"
                                  checked={selectedSet.includes(f.fileIndex)}
                                  onChange={() => toggleFileCheckbox(t, f.fileIndex)}
                                  className="rounded border-neutral-600 bg-neutral-900 text-brand-500"
                                />
                                <span className="truncate">{f.path}</span>
                                <span className="shrink-0 text-neutral-500">
                                  ({fmtBytes(f.size)}
                                  {f.modTime ? ` · ${fmtDate(f.modTime)}` : ""})
                                </span>
                              </label>
                            ))}
                          </div>
                          <div className="mt-2 flex flex-wrap items-center gap-2">
                            <button
                              type="button"
                              disabled={isBusy || !hasDraft}
                              onClick={() => void applyFileSelection(t)}
                              className="rounded-md border border-brand-500/40 bg-brand-500/20 px-2.5 py-1 text-xs font-medium text-brand-200 hover:bg-brand-500/30 disabled:opacity-40"
                            >
                              Apply File Selection
                            </button>
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() =>
                                setDraftFiles((prev) => ({
                                  ...prev,
                                  [t.infoHash]: (t.files || []).map((f) => f.fileIndex),
                                }))
                              }
                              className="rounded-md border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-300 hover:border-neutral-500 disabled:opacity-40"
                            >
                              Select All
                            </button>
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() =>
                                setDraftFiles((prev) => ({
                                  ...prev,
                                  [t.infoHash]: [],
                                }))
                              }
                              className="rounded-md border border-neutral-700 bg-neutral-800 px-2 py-1 text-xs text-neutral-300 hover:border-neutral-500 disabled:opacity-40"
                            >
                              Select None
                            </button>
                          </div>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Debrid Cloud Queue */}
      <section className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <div className="mb-3 flex items-center justify-between">
          <h3 className="text-sm font-semibold text-neutral-100">Debrid Cloud Queue</h3>
          <span className="text-xs text-neutral-400">
            {data.debridError ? data.debridError : `${debridList.length} torrents`}
          </span>
        </div>

        {debridList.length === 0 ? (
          <div className="text-sm text-neutral-400">
            {data.debridError ? data.debridError : "No Debrid transfers."}
          </div>
        ) : (
          <div className="space-y-2.5">
            {debridList.map((d) => {
              const pct = Math.min(100, Math.round((d.progress || 0) * 100));
              const debKey = `${d.provider || "debrid"}-${d.hash || d.id}`;
              const isDebBusy = busyDebridKey === `${d.provider || ""}-${d.hash || d.id}`;
              return (
                <div
                  key={debKey}
                  className="rounded-lg border border-neutral-800 bg-neutral-950/70 p-3"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      {d.provider && (
                        <span className="rounded bg-brand-500/15 px-1.5 py-0.5 text-[11px] font-medium text-brand-300">
                          {fmtProviderName(d.provider)}
                        </span>
                      )}
                      <span className="text-sm font-medium text-neutral-100">
                        {d.seriesId ? (
                          <Link
                            to={`/admin/series/${encodeURIComponent(d.seriesId)}`}
                            state={{ from: "/admin/downloads" }}
                            className="hover:text-brand-300 hover:underline"
                          >
                            {d.name || d.hash}
                          </Link>
                        ) : (
                          d.name || d.hash
                        )}
                      </span>
                    </div>
                    <div className="flex items-center gap-2">
                      <span
                        className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                          d.ready
                            ? "bg-emerald-500/20 text-emerald-300"
                            : "bg-sky-500/20 text-sky-300"
                        }`}
                      >
                        {fmtTransferState(d.state)} ({pct}%)
                      </span>
                      {d.id && (
                        <button
                          type="button"
                          disabled={isDebBusy}
                          onClick={() => void removeDebridTorrent(d)}
                          className="inline-flex items-center gap-1 rounded-md border border-red-500/40 bg-red-500/15 px-2 py-1 text-xs text-red-300 hover:bg-red-500/25 disabled:opacity-50"
                        >
                          <Trash2 className="h-3 w-3" /> Remove
                        </button>
                      )}
                    </div>
                  </div>
                  <div className="mt-1 text-xs text-neutral-400">
                    {fmtBytes(d.size)} • {(d.files || []).length} files
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );
}

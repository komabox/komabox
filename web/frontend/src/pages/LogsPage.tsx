// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ChevronDown,
  ChevronRight,
  Copy,
  Download,
  Filter,
  Pause,
  Play,
  RefreshCw,
  Search,
  Trash2,
  WrapText,
  X,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiFetch, apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { copyToClipboard } from "../lib/clipboard";
import { fmtBytes } from "../lib/format";
import type { LogEntry, LogStatusConfig, LogsQueryResult } from "../types/api";

const FILTER_LEVELS = ["fatal", "error", "warn", "info", "debug", "trace"] as const;
const RUNTIME_LEVELS = ["trace", "debug", "info", "warn", "error", "fatal", "silent"] as const;

const TIME_WINDOWS = [
  { value: "", label: "All time" },
  { value: "5m", label: "Last 5m" },
  { value: "15m", label: "Last 15m" },
  { value: "1h", label: "Last 1h" },
  { value: "6h", label: "Last 6h" },
  { value: "24h", label: "Last 24h" },
] as const;

const MAX_RENDERED_ENTRIES = 1500;

function levelBadgeClasses(level: string): string {
  switch (level.toLowerCase()) {
    case "fatal":
      return "border-rose-500/40 bg-rose-500/20 text-rose-200";
    case "error":
      return "border-red-500/40 bg-red-500/15 text-red-300";
    case "warn":
      return "border-amber-500/40 bg-amber-500/15 text-amber-300";
    case "info":
      return "border-emerald-500/35 bg-emerald-500/15 text-emerald-300";
    case "debug":
      return "border-sky-500/35 bg-sky-500/15 text-sky-300";
    default:
      return "border-neutral-600/60 bg-neutral-800/80 text-neutral-400";
  }
}

function levelRowBorder(level: string): string {
  switch (level.toLowerCase()) {
    case "fatal":
    case "error":
      return "border-l-red-500/70 bg-red-950/15";
    case "warn":
      return "border-l-amber-500/60 bg-amber-950/10";
    default:
      return "border-l-transparent";
  }
}

function formatLogTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const hh = String(d.getHours()).padStart(2, "0");
  const mm = String(d.getMinutes()).padStart(2, "0");
  const ss = String(d.getSeconds()).padStart(2, "0");
  const ms = String(d.getMilliseconds()).padStart(3, "0");
  return `${hh}:${mm}:${ss}.${ms}`;
}

function formatAttrVal(v: unknown): string {
  if (v === null || v === undefined) return "null";
  if (typeof v === "string") return v;
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}

function formatEntryPlainLine(e: LogEntry): string {
  const parts = [
    e.time,
    "|",
    e.level.toUpperCase().padEnd(5, " "),
    "|",
    `[${e.module || "app"}]`,
  ];
  if (e.requestId) {
    parts.push(`[req=${e.requestId}]`);
  }
  if (e.msg) {
    parts.push(e.msg);
  }
  if (e.attrs) {
    for (const [k, v] of Object.entries(e.attrs).sort(([a], [b]) => a.localeCompare(b))) {
      const s = formatAttrVal(v);
      parts.push(`${k}=${/\s/.test(s) ? JSON.stringify(s) : s}`);
    }
  }
  return parts.join(" ");
}

function isErrorAttrKey(key: string): boolean {
  const lower = key.toLowerCase();
  return lower === "err" || lower === "error" || lower.endsWith("err");
}

function buildFilterParams(opts: {
  levels: string[];
  module: string;
  search: string;
  requestId: string;
  since: string;
  order: "desc" | "asc";
  limit?: number;
  beforeId?: number;
  afterId?: number;
}): URLSearchParams {
  const params = new URLSearchParams();
  if (opts.levels.length > 0) params.set("levels", opts.levels.join(","));
  if (opts.module) params.set("module", opts.module);
  if (opts.search.trim()) params.set("q", opts.search.trim());
  if (opts.requestId.trim()) params.set("requestId", opts.requestId.trim());
  if (opts.since) params.set("since", opts.since);
  params.set("order", opts.order);
  if (opts.limit) params.set("limit", String(opts.limit));
  if (opts.beforeId) params.set("beforeId", String(opts.beforeId));
  if (opts.afterId) params.set("afterId", String(opts.afterId));
  return params;
}

export function LogsPage() {
  const { notify } = useApp();
  useDocumentTitle("Logs", "Komabox Admin");

  const [entries, setEntries] = useState<LogEntry[]>([]);
  const [enabled, setEnabled] = useState(true);
  const [config, setConfig] = useState<LogStatusConfig | null>(null);
  const [modules, setModules] = useState<string[]>([]);
  const [counts, setCounts] = useState<Record<string, number>>({});
  const [totalMatched, setTotalMatched] = useState(0);
  const [totalBuffered, setTotalBuffered] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [nextBeforeId, setNextBeforeId] = useState<number | undefined>(undefined);

  const [selectedLevels, setSelectedLevels] = useState<string[]>([]);
  const [selectedModule, setSelectedModule] = useState("");
  const [searchInput, setSearchInput] = useState("");
  const [debouncedSearch, setDebouncedSearch] = useState("");
  const [requestIdFilter, setRequestIdFilter] = useState("");
  const [sinceWindow, setSinceWindow] = useState("");
  const [order, setOrder] = useState<"desc" | "asc">("desc");
  const [wrapLines, setWrapLines] = useState(true);

  const [live, setLive] = useState(true);
  const [streamConnected, setStreamConnected] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [updatingLevel, setUpdatingLevel] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Record<number, boolean>>({});
  const [refreshTick, setRefreshTick] = useState(0);

  const lastSeenIdRef = useRef<number>(0);
  const seenIdsRef = useRef<Set<number>>(new Set());
  const bufferMaxEntriesRef = useRef<number>(0);

  // Debounce free-text search to avoid refetching on every keystroke.
  useEffect(() => {
    const id = window.setTimeout(() => {
      setDebouncedSearch(searchInput);
    }, 220);
    return () => window.clearTimeout(id);
  }, [searchInput]);

  // Reset confirmClear automatically after a short timeout.
  useEffect(() => {
    if (!confirmClear) return;
    const id = window.setTimeout(() => setConfirmClear(false), 4500);
    return () => window.clearTimeout(id);
  }, [confirmClear]);

  // Fetch matching logs first, then (if live) start SSE streaming from the exact latest ID.
  // Keeping fetch + stream in one effect prevents filter-change race conditions and duplicate counts.
  useEffect(() => {
    let cancelled = false;
    let reconnectTimer: number | undefined;
    let streamController: AbortController | null = null;
    const fetchController = new AbortController();

    const connectStream = async () => {
      if (cancelled) return;
      streamController = new AbortController();
      const params = buildFilterParams({
        levels: selectedLevels,
        module: selectedModule,
        search: debouncedSearch,
        requestId: requestIdFilter,
        since: sinceWindow,
        order,
        afterId: lastSeenIdRef.current > 0 ? lastSeenIdRef.current : undefined,
      });

      try {
        const resp = await apiFetch(`/admin/api/logs/stream?${params.toString()}`, {
          headers: { Accept: "text/event-stream" },
          signal: streamController.signal,
        });
        if (!resp.ok || !resp.body) {
          setStreamConnected(false);
          if (resp.status === 409) {
            setEnabled(false);
            return;
          }
          if (!cancelled) {
            reconnectTimer = window.setTimeout(() => void connectStream(), 3000);
          }
          return;
        }

        setStreamConnected(true);
        const reader = resp.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";

        while (!cancelled) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });

          const blocks = buffer.split("\n\n");
          buffer = blocks.pop() ?? "";

          const incoming: LogEntry[] = [];
          for (const block of blocks) {
            const lines = block.split("\n");
            let eventType = "message";
            const dataLines: string[] = [];
            for (const rawLine of lines) {
              const line = rawLine.replace(/\r$/, "");
              if (!line || line.startsWith(":")) continue;
              if (line.startsWith("event:")) {
                eventType = line.slice(6).trim();
              } else if (line.startsWith("data:")) {
                dataLines.push(line.slice(5).trimStart());
              }
            }
            if (eventType === "log" && dataLines.length > 0) {
              try {
                const parsed = JSON.parse(dataLines.join("\n")) as LogEntry;
                if (parsed && typeof parsed.id === "number") {
                  incoming.push(parsed);
                }
              } catch {
                // Ignore malformed SSE event payload.
              }
            }
          }

          if (incoming.length > 0 && !cancelled) {
            const fresh: LogEntry[] = [];
            for (const e of incoming) {
              if (!seenIdsRef.current.has(e.id)) {
                seenIdsRef.current.add(e.id);
                fresh.push(e);
              }
              if (e.id > lastSeenIdRef.current) {
                lastSeenIdRef.current = e.id;
              }
            }
            if (fresh.length === 0) continue;

            setEntries((prev) => {
              const merged =
                order === "desc"
                  ? [...[...fresh].reverse(), ...prev]
                  : [...prev, ...fresh];
              if (merged.length > MAX_RENDERED_ENTRIES) {
                return order === "desc"
                  ? merged.slice(0, MAX_RENDERED_ENTRIES)
                  : merged.slice(merged.length - MAX_RENDERED_ENTRIES);
              }
              return merged;
            });
            setCounts((prev) => {
              const next = { ...prev };
              for (const e of fresh) {
                next[e.level] = (next[e.level] || 0) + 1;
              }
              return next;
            });
            setModules((prev) => {
              const set = new Set(prev);
              let changed = false;
              for (const e of fresh) {
                if (e.module && !set.has(e.module)) {
                  set.add(e.module);
                  changed = true;
                }
              }
              return changed ? Array.from(set).sort() : prev;
            });
            setTotalMatched((prev) => prev + fresh.length);
            setTotalBuffered((prev) =>
              bufferMaxEntriesRef.current > 0
                ? Math.min(bufferMaxEntriesRef.current, prev + fresh.length)
                : prev + fresh.length,
            );
          }
        }
      } catch {
        // Stream aborted or disconnected.
      } finally {
        setStreamConnected(false);
        if (!cancelled) {
          reconnectTimer = window.setTimeout(() => void connectStream(), 2500);
        }
      }
    };

    const run = async () => {
      setLoading(true);
      setStreamConnected(false);
      try {
        const params = buildFilterParams({
          levels: selectedLevels,
          module: selectedModule,
          search: debouncedSearch,
          requestId: requestIdFilter,
          since: sinceWindow,
          order,
          limit: 250,
        });
        const res = await apiJSON<LogsQueryResult>(`/admin/api/logs?${params.toString()}`, {
          signal: fetchController.signal,
        });
        if (cancelled) return;

        const list = res.entries || [];
        const seen = new Set<number>();
        let maxId = 0;
        for (const e of list) {
          seen.add(e.id);
          if (e.id > maxId) maxId = e.id;
        }
        seenIdsRef.current = seen;
        lastSeenIdRef.current = maxId;
        bufferMaxEntriesRef.current = res.config?.bufferMaxEntries || 0;

        setEnabled(res.enabled);
        setEntries(list);
        setConfig(res.config || null);
        setModules(res.modules || []);
        setCounts(res.counts || {});
        setTotalMatched(res.totalMatched || 0);
        setTotalBuffered(res.totalBuffered || 0);
        setHasMore(Boolean(res.hasMore));
        setNextBeforeId(res.nextBeforeId);
        setLoading(false);

        if (live && res.enabled && !cancelled) {
          void connectStream();
        }
      } catch (err) {
        if (cancelled) return;
        setLoading(false);
        notify(err instanceof Error ? err.message : "Failed to load logs", "error");
      }
    };

    void run();

    return () => {
      cancelled = true;
      fetchController.abort();
      if (reconnectTimer) window.clearTimeout(reconnectTimer);
      streamController?.abort();
    };
  }, [
    live,
    selectedLevels,
    selectedModule,
    debouncedSearch,
    requestIdFilter,
    sinceWindow,
    order,
    refreshTick,
    notify,
  ]);

  const triggerRefresh = useCallback(() => {
    setRefreshTick((t) => t + 1);
  }, []);

  const loadOlder = async () => {
    if (!nextBeforeId || loadingMore) return;
    setLoadingMore(true);
    try {
      const params = buildFilterParams({
        levels: selectedLevels,
        module: selectedModule,
        search: debouncedSearch,
        requestId: requestIdFilter,
        since: sinceWindow,
        order: "desc",
        limit: 250,
        beforeId: nextBeforeId,
      });
      const res = await apiJSON<LogsQueryResult>(`/admin/api/logs?${params.toString()}`);
      const extra = (res.entries || []).filter((x) => !seenIdsRef.current.has(x.id));
      for (const e of extra) {
        seenIdsRef.current.add(e.id);
      }
      setEntries((prev) => [...prev, ...extra]);
      setHasMore(Boolean(res.hasMore));
      setNextBeforeId(res.nextBeforeId);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to load older logs", "error");
    } finally {
      setLoadingMore(false);
    }
  };

  const handleRuntimeLevelChange = async (newLevel: string) => {
    setUpdatingLevel(true);
    try {
      await apiJSON("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify({ logLevel: newLevel }),
      });
      setConfig((prev) => (prev ? { ...prev, level: newLevel } : prev));
      notify(`Log level set to ${newLevel}`, "success");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update log level", "error");
    } finally {
      setUpdatingLevel(false);
    }
  };

  const handleExport = async (format: "text" | "jsonl") => {
    try {
      const params = buildFilterParams({
        levels: selectedLevels,
        module: selectedModule,
        search: debouncedSearch,
        requestId: requestIdFilter,
        since: sinceWindow,
        order: "asc",
        limit: 2000,
      });
      params.set("format", format);
      const resp = await apiFetch(`/admin/api/logs/export?${params.toString()}`);
      if (!resp.ok) {
        throw new Error(`Export failed (${resp.status})`);
      }
      const blob = await resp.blob();
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      const stamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
      a.href = url;
      a.download = `komabox-logs-${stamp}.${format === "jsonl" ? "jsonl" : "log"}`;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      notify(`Exported logs (${format.toUpperCase()})`, "success");
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to export logs", "error");
    }
  };

  const handleClear = async () => {
    if (!confirmClear) {
      setConfirmClear(true);
      return;
    }
    setClearing(true);
    try {
      await apiJSON("/admin/api/logs", { method: "DELETE" });
      setConfirmClear(false);
      setExpandedIds({});
      notify("Log buffer and rolling files cleared", "success");
      triggerRefresh();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to clear logs", "error");
    } finally {
      setClearing(false);
    }
  };

  const toggleLevel = (lv: string) => {
    setSelectedLevels((prev) =>
      prev.includes(lv) ? prev.filter((x) => x !== lv) : [...prev, lv],
    );
  };

  const toggleRow = (id: number) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const hasActiveFilters = Boolean(
    selectedLevels.length > 0 ||
      selectedModule ||
      searchInput.trim() ||
      requestIdFilter.trim() ||
      sinceWindow,
  );

  const clearAllFilters = () => {
    setSelectedLevels([]);
    setSelectedModule("");
    setSearchInput("");
    setDebouncedSearch("");
    setRequestIdFilter("");
    setSinceWindow("");
  };

  const availableModules = useMemo(() => {
    const set = new Set(modules);
    if (selectedModule) set.add(selectedModule);
    return Array.from(set).sort();
  }, [modules, selectedModule]);

  return (
    <div className="space-y-4">
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div className="flex items-center gap-2.5">
            <h2 className="text-xl font-bold text-neutral-100">Logs</h2>
            {enabled ? (
              <span
                className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-[11px] font-medium ${
                  live && streamConnected
                    ? "border-emerald-500/35 bg-emerald-500/15 text-emerald-300"
                    : live
                      ? "border-amber-500/35 bg-amber-500/15 text-amber-300"
                      : "border-neutral-700 bg-neutral-800/80 text-neutral-400"
                }`}
              >
                <span
                  className={`h-1.5 w-1.5 rounded-full ${
                    live && streamConnected
                      ? "animate-pulse bg-emerald-400"
                      : live
                        ? "bg-amber-400"
                        : "bg-neutral-500"
                  }`}
                />
                {live ? (streamConnected ? "Live" : "Connecting") : "Paused"}
              </span>
            ) : (
              <span className="inline-flex items-center gap-1.5 rounded-full border border-neutral-700 bg-neutral-800 px-2.5 py-0.5 text-[11px] text-neutral-400">
                Disabled
              </span>
            )}
          </div>
          <p className="text-xs text-neutral-400">
            Structured module logs, request tracing, and rolling log inspection
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {/* Runtime log level selector */}
          <label className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-900 px-2.5 py-1.5 text-xs text-neutral-400">
            <span>Level</span>
            <select
              value={config?.level || "info"}
              disabled={updatingLevel}
              onChange={(e) => void handleRuntimeLevelChange(e.target.value)}
              className="bg-transparent font-medium text-neutral-100 outline-none"
            >
              {RUNTIME_LEVELS.map((lv) => (
                <option key={lv} value={lv} className="bg-neutral-900 text-neutral-100">
                  {lv.toUpperCase()}
                </option>
              ))}
            </select>
          </label>

          {enabled && (
            <>
              <button
                type="button"
                onClick={() => setLive((v) => !v)}
                className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                  live
                    ? "border-brand-500/40 bg-brand-500/15 text-brand-200 hover:bg-brand-500/25"
                    : "border-neutral-700 bg-neutral-800 text-neutral-200 hover:border-neutral-500"
                }`}
              >
                {live ? <Pause className="h-3.5 w-3.5" /> : <Play className="h-3.5 w-3.5" />}
                {live ? "Pause" : "Resume"}
              </button>

              <button
                type="button"
                onClick={triggerRefresh}
                disabled={loading}
                className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-60"
              >
                <RefreshCw className={`h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`} />
                Refresh
              </button>

              <button
                type="button"
                onClick={() => void handleExport("text")}
                className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                title="Download filtered logs as plain text (.log)"
              >
                <Download className="h-3.5 w-3.5" />
                .log
              </button>

              <button
                type="button"
                onClick={() => void handleExport("jsonl")}
                className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                title="Download filtered logs as structured JSON Lines (.jsonl)"
              >
                <Download className="h-3.5 w-3.5" />
                .jsonl
              </button>

              <button
                type="button"
                onClick={() => void handleClear()}
                disabled={clearing}
                className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                  confirmClear
                    ? "border-red-500/60 bg-red-600/25 text-red-200 hover:bg-red-600/35"
                    : "border-neutral-700 bg-neutral-800 text-neutral-300 hover:border-red-500/50 hover:text-red-300"
                }`}
              >
                <Trash2 className="h-3.5 w-3.5" />
                {clearing ? "Clearing..." : confirmClear ? "Confirm Clear" : "Clear"}
              </button>
            </>
          )}
        </div>
      </div>

      {/* Disabled notice */}
      {!enabled && (
        <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-4 text-xs text-amber-200">
          <p className="font-semibold">Dashboard Log Viewer is disabled</p>
          <p className="mt-1 text-amber-200/80">
            <code className="rounded bg-black/30 px-1 py-0.5">KOMABOX_LOG_VIEWER_MAX_MB</code> is
            currently set to <code className="rounded bg-black/30 px-1 py-0.5">0</code>. Standard
            console logs (<code className="rounded bg-black/30 px-1 py-0.5">docker logs</code>)
            remain active. Set a positive value (default{" "}
            <code className="rounded bg-black/30 px-1 py-0.5">20</code>) and restart to enable
            in-dashboard structured log viewing.
          </p>
        </div>
      )}

      {enabled && (
        <>
          {/* Summary & Quick Level Filter Bar */}
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-neutral-800 bg-neutral-900/80 px-3.5 py-2.5">
            <div className="flex flex-wrap items-center gap-1.5">
              {FILTER_LEVELS.map((lv) => {
                const active = selectedLevels.includes(lv);
                const count = counts[lv] || 0;
                return (
                  <button
                    key={lv}
                    type="button"
                    onClick={() => toggleLevel(lv)}
                    className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-[11px] font-medium uppercase tracking-wide transition-colors ${
                      active
                        ? levelBadgeClasses(lv)
                        : "border-neutral-800 bg-neutral-950/70 text-neutral-400 hover:border-neutral-700 hover:text-neutral-200"
                    }`}
                  >
                    <span>{lv}</span>
                    <span className="rounded bg-black/30 px-1.5 py-0.2 font-mono text-[10px]">
                      {count}
                    </span>
                  </button>
                );
              })}
            </div>

            <div className="flex flex-wrap items-center gap-3 text-[11px] text-neutral-400">
              <span>
                Showing <strong className="text-neutral-200">{entries.length}</strong> of{" "}
                <strong className="text-neutral-200">{totalMatched}</strong> matched (
                {totalBuffered} buffered)
              </span>
              {config && (
                <>
                  <span className="text-neutral-700">|</span>
                  <span>
                    Disk{" "}
                    <strong className="text-neutral-200">{fmtBytes(config.diskBytes)}</strong> /{" "}
                    {config.viewerMaxMb} MiB
                  </span>
                </>
              )}
            </div>
          </div>

          {/* Filter Controls */}
          <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-3 space-y-2.5">
            <div className="grid grid-cols-1 gap-2.5 md:grid-cols-12">
              <div className="relative md:col-span-5">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-500" />
                <input
                  type="text"
                  value={searchInput}
                  onChange={(e) => setSearchInput(e.target.value)}
                  placeholder="Filter by message, title, infoHash, path, error..."
                  className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-1.5 pl-8 pr-8 text-xs text-neutral-100 placeholder-neutral-500 outline-none focus:border-brand-500"
                />
                {searchInput && (
                  <button
                    type="button"
                    onClick={() => setSearchInput("")}
                    className="absolute right-2 top-1/2 -translate-y-1/2 text-neutral-500 hover:text-neutral-200"
                    aria-label="Clear search"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>

              <div className="md:col-span-3">
                <select
                  value={selectedModule}
                  onChange={(e) => setSelectedModule(e.target.value)}
                  className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-2.5 py-1.5 text-xs text-neutral-100 outline-none focus:border-brand-500"
                >
                  <option value="">All modules ({availableModules.length})</option>
                  {availableModules.map((mod) => (
                    <option key={mod} value={mod}>
                      [{mod}]
                    </option>
                  ))}
                </select>
              </div>

              <div className="md:col-span-2">
                <select
                  value={sinceWindow}
                  onChange={(e) => setSinceWindow(e.target.value)}
                  className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-2.5 py-1.5 text-xs text-neutral-100 outline-none focus:border-brand-500"
                >
                  {TIME_WINDOWS.map((w) => (
                    <option key={w.value} value={w.value}>
                      {w.label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="flex items-center gap-1.5 md:col-span-2">
                <button
                  type="button"
                  onClick={() => setOrder((o) => (o === "desc" ? "asc" : "desc"))}
                  className="flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-2 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                  title="Toggle chronological order"
                >
                  {order === "desc" ? "Newest" : "Oldest"}
                </button>
                <button
                  type="button"
                  onClick={() => setWrapLines((w) => !w)}
                  className={`inline-flex items-center justify-center rounded-lg border px-2 py-1.5 text-xs transition-colors ${
                    wrapLines
                      ? "border-brand-500/40 bg-brand-500/15 text-brand-200"
                      : "border-neutral-700 bg-neutral-950 text-neutral-400 hover:text-neutral-200"
                  }`}
                  title="Toggle line wrapping"
                  aria-label="Toggle line wrapping"
                >
                  <WrapText className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>

            {(requestIdFilter || hasActiveFilters) && (
              <div className="flex flex-wrap items-center gap-2 pt-0.5 text-[11px]">
                <span className="inline-flex items-center gap-1 text-neutral-500">
                  <Filter className="h-3 w-3" /> Active filters:
                </span>
                {requestIdFilter && (
                  <span className="inline-flex items-center gap-1 rounded-md border border-indigo-500/40 bg-indigo-500/15 px-2 py-0.5 font-mono text-indigo-200">
                    req={requestIdFilter}
                    <button
                      type="button"
                      onClick={() => setRequestIdFilter("")}
                      className="text-indigo-300 hover:text-white"
                      aria-label="Clear request filter"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                )}
                {selectedModule && (
                  <span className="inline-flex items-center gap-1 rounded-md border border-purple-500/40 bg-purple-500/15 px-2 py-0.5 font-mono text-purple-200">
                    module={selectedModule}
                    <button
                      type="button"
                      onClick={() => setSelectedModule("")}
                      className="text-purple-300 hover:text-white"
                      aria-label="Clear module filter"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                )}
                {hasActiveFilters && (
                  <button
                    type="button"
                    onClick={clearAllFilters}
                    className="ml-auto text-neutral-400 underline-offset-2 hover:text-neutral-200 hover:underline"
                  >
                    Reset all filters
                  </button>
                )}
              </div>
            )}
          </div>

          {/* Log Stream Table */}
          <div className="overflow-hidden rounded-xl border border-neutral-800 bg-neutral-950/90">
            {loading && entries.length === 0 ? (
              <div className="p-8 text-center text-xs text-neutral-500">Loading logs...</div>
            ) : entries.length === 0 ? (
              <div className="p-8 text-center text-xs text-neutral-500">
                No log entries match the current filters.
              </div>
            ) : (
              <div className="divide-y divide-neutral-800/70 font-mono text-xs">
                {entries.map((entry) => {
                  const isExpanded = Boolean(expandedIds[entry.id]);
                  const attrEntries = entry.attrs
                    ? Object.entries(entry.attrs).sort(([a], [b]) => a.localeCompare(b))
                    : [];
                  const showWrapped = wrapLines || isExpanded;
                  return (
                    <div
                      key={entry.id}
                      className={`border-l-2 transition-colors ${levelRowBorder(entry.level)}`}
                    >
                      <div
                        role="button"
                        tabIndex={0}
                        onClick={() => toggleRow(entry.id)}
                        onKeyDown={(ev) => {
                          if (ev.key === "Enter" || ev.key === " ") {
                            ev.preventDefault();
                            toggleRow(entry.id);
                          }
                        }}
                        className="flex cursor-pointer flex-wrap items-start gap-x-2 gap-y-1 px-3 py-1.5 hover:bg-neutral-900/75 sm:flex-nowrap"
                      >
                        <span className="mt-0.5 shrink-0 text-neutral-600">
                          {isExpanded ? (
                            <ChevronDown className="h-3.5 w-3.5" />
                          ) : (
                            <ChevronRight className="h-3.5 w-3.5" />
                          )}
                        </span>

                        <span
                          className="shrink-0 leading-5 text-[11px] text-neutral-500"
                          title={entry.time}
                        >
                          {formatLogTime(entry.time)}
                        </span>

                        <span
                          className={`mt-0.5 w-12 shrink-0 rounded border px-1 py-0.2 text-center text-[10px] font-semibold uppercase ${levelBadgeClasses(
                            entry.level,
                          )}`}
                        >
                          {entry.level}
                        </span>

                        <button
                          type="button"
                          onClick={(ev) => {
                            ev.stopPropagation();
                            setSelectedModule(entry.module);
                          }}
                          className="mt-0.5 shrink-0 rounded bg-neutral-800/90 px-1.5 py-0.2 text-[11px] text-purple-300 hover:bg-purple-500/20"
                          title={`Filter by module "${entry.module}"`}
                        >
                          {entry.module}
                        </button>

                        {entry.requestId && (
                          <button
                            type="button"
                            onClick={(ev) => {
                              ev.stopPropagation();
                              setRequestIdFilter(entry.requestId || "");
                            }}
                            className="mt-0.5 shrink-0 rounded bg-indigo-500/15 px-1.5 py-0.2 text-[10px] text-indigo-300 hover:bg-indigo-500/30"
                            title={`Trace request ${entry.requestId}`}
                          >
                            {entry.requestId}
                          </button>
                        )}

                        <div
                          className={`w-full min-w-0 pl-5 leading-5 sm:w-auto sm:flex-1 sm:pl-0 ${
                            showWrapped ? "whitespace-normal break-words" : "truncate"
                          }`}
                        >
                          <span className="text-neutral-100">{entry.msg}</span>
                          {attrEntries.length > 0 && (
                            <span className="text-[11px]">
                              {attrEntries.map(([k, v]) => {
                                const errKey = isErrorAttrKey(k);
                                return (
                                  <span key={k}>
                                    {"  "}
                                    <span className={errKey ? "text-red-400" : "text-neutral-500"}>
                                      {k}=
                                    </span>
                                    <span
                                      className={
                                        errKey
                                          ? "text-red-300"
                                          : k === "status"
                                            ? Number(v) >= 500
                                              ? "text-red-300"
                                              : Number(v) >= 400
                                                ? "text-amber-300"
                                                : "text-emerald-300"
                                            : "text-neutral-300"
                                      }
                                    >
                                      {formatAttrVal(v)}
                                    </span>
                                  </span>
                                );
                              })}
                            </span>
                          )}
                        </div>
                      </div>

                      {isExpanded && (
                        <div className="border-t border-neutral-800/70 bg-neutral-900/60 px-4 py-3 space-y-2.5 sm:px-9">
                          <div className="flex flex-wrap items-center justify-between gap-2 font-sans text-[11px]">
                            <div className="flex flex-wrap items-center gap-2 text-neutral-400">
                              <span>
                                ID: <strong className="font-mono text-neutral-200">#{entry.id}</strong>
                              </span>
                              <span>
                                Time: <strong className="font-mono text-neutral-200">{entry.time}</strong>
                              </span>
                              {entry.requestId && (
                                <button
                                  type="button"
                                  onClick={() => setRequestIdFilter(entry.requestId || "")}
                                  className="rounded border border-indigo-500/35 bg-indigo-500/15 px-2 py-0.5 text-indigo-200 hover:bg-indigo-500/25"
                                >
                                  Trace req={entry.requestId}
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => setSelectedModule(entry.module)}
                                className="rounded border border-purple-500/35 bg-purple-500/15 px-2 py-0.5 text-purple-200 hover:bg-purple-500/25"
                              >
                                Filter [{entry.module}]
                              </button>
                            </div>
                            <div className="flex items-center gap-1.5">
                              <button
                                type="button"
                                onClick={async () => {
                                  const ok = await copyToClipboard(formatEntryPlainLine(entry));
                                  notify(ok ? "Copied log line" : "Failed to copy to clipboard", ok ? "success" : "error");
                                }}
                                className="inline-flex items-center gap-1 rounded border border-neutral-700 bg-neutral-800 px-2 py-0.5 text-neutral-200 hover:border-neutral-500"
                              >
                                <Copy className="h-3 w-3" /> Copy Line
                              </button>
                              <button
                                type="button"
                                onClick={async () => {
                                  const ok = await copyToClipboard(JSON.stringify(entry, null, 2));
                                  notify(
                                    ok ? "Copied JSON entry" : "Failed to copy to clipboard",
                                    ok ? "success" : "error",
                                  );
                                }}
                                className="inline-flex items-center gap-1 rounded border border-neutral-700 bg-neutral-800 px-2 py-0.5 text-neutral-200 hover:border-neutral-500"
                              >
                                <Copy className="h-3 w-3" /> Copy JSON
                              </button>
                            </div>
                          </div>

                          {attrEntries.length > 0 ? (
                            <div className="grid grid-cols-1 gap-1.5 rounded-lg border border-neutral-800 bg-neutral-950/80 p-2.5 sm:grid-cols-2">
                              {attrEntries
                                .sort(([a], [b]) => a.localeCompare(b))
                                .map(([k, v]) => (
                                  <div key={k} className="min-w-0 text-[11px]">
                                    <span className="text-neutral-500">{k}: </span>
                                    <span
                                      className={`break-all ${
                                        isErrorAttrKey(k) ? "text-red-300" : "text-neutral-200"
                                      }`}
                                    >
                                      {formatAttrVal(v)}
                                    </span>
                                  </div>
                                ))}
                            </div>
                          ) : (
                            <div className="text-[11px] text-neutral-500">No structured attributes</div>
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            {hasMore && order === "desc" && nextBeforeId && (
              <div className="border-t border-neutral-800 bg-neutral-900/60 p-2.5 text-center">
                <button
                  type="button"
                  onClick={() => void loadOlder()}
                  disabled={loadingMore}
                  className="rounded-lg border border-neutral-700 bg-neutral-800 px-4 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-60"
                >
                  {loadingMore ? "Loading older logs..." : "Load older logs"}
                </button>
              </div>
            )}
          </div>
        </>
      )}
    </div>
  );
}

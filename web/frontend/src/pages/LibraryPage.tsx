// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { AlertTriangle, ChevronLeft, ChevronRight, Loader2, RefreshCw, Search } from "lucide-react";
import { LibrarySeriesCard } from "../components/LibrarySeriesCard";
import { LibrarySeriesEditor } from "../components/LibrarySeriesEditor";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import type { LibraryResponse, LibrarySeries } from "../types/api";

type LibraryScope = "local" | "all";
type LibraryFilter = "all" | "unmatched" | "manual" | "uncategorized";

interface StandaloneEditorTarget {
  normalizedTitles: string[];
  initialAniListId?: number;
  initialDisplayTitle?: string;
  initialCustomCoverUrl?: string;
  hasMapping?: boolean;
}

const EMPTY_RESPONSE: LibraryResponse = {
  items: [],
  total: 0,
  page: 1,
  limit: 50,
  hasNextPage: false,
  uncategorizedCount: 0,
};

export function LibraryPage() {
  useDocumentTitle("Library", "Komabox Admin");
  const { notify, refreshOverview } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();

  const [scope, setScope] = useState<LibraryScope>("local");
  const [queryInput, setQueryInput] = useState("");
  const [activeQuery, setActiveQuery] = useState("");
  const [filter, setFilter] = useState<LibraryFilter>("all");
  const [page, setPage] = useState(1);
  const [data, setData] = useState<LibraryResponse>(EMPTY_RESPONSE);
  const [loading, setLoading] = useState(true);
  const [loadSucceeded, setLoadSucceeded] = useState(false);
  const [scanning, setScanning] = useState(false);
  const [standaloneTarget, setStandaloneTarget] = useState<StandaloneEditorTarget | null>(null);
  const handledPrefillRef = useRef("");

  const prefillNorm = searchParams.get("norm") || "";
  const prefillAniListId = Number(searchParams.get("anilistId") || 0) || 0;
  const prefillCover = searchParams.get("cover") || "";
  const prefillSig = `${prefillNorm}|${prefillAniListId}|${prefillCover}`;

  const loadLibrary = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const qs = new URLSearchParams({
          scope,
          filter,
          page: String(page),
          limit: "50",
        });
        if (activeQuery) qs.set("q", activeQuery);
        const res = await apiJSON<LibraryResponse>(`/admin/api/library?${qs.toString()}`);
        setData({
          items: res.items || [],
          total: res.total || 0,
          page: res.page || page,
          limit: res.limit || 50,
          hasNextPage: Boolean(res.hasNextPage),
          uncategorizedCount: res.uncategorizedCount || 0,
        });
        setLoadSucceeded(true);
      } catch (err) {
        if (!silent) {
          setLoadSucceeded(false);
          notify(err instanceof Error ? err.message : "Failed to load library", "error");
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [scope, activeQuery, filter, page, notify],
  );

  useEffect(() => {
    void loadLibrary(false);
  }, [loadLibrary]);

  useEffect(() => {
    if (loading || !loadSucceeded) return;
    if (!prefillNorm && !prefillAniListId) return;
    if (handledPrefillRef.current === prefillSig) return;
    handledPrefillRef.current = prefillSig;

    let cancelled = false;
    const fromSeries = (match: LibrarySeries): StandaloneEditorTarget => ({
      normalizedTitles: match.normalizedKeys,
      initialAniListId: match.anilistId,
      initialDisplayTitle: match.displayTitle,
      initialCustomCoverUrl: match.customCoverUrl,
      hasMapping: match.hasMapping,
    });
    const fallback: StandaloneEditorTarget = {
      normalizedTitles: prefillNorm ? [prefillNorm] : [],
      initialAniListId: prefillAniListId || undefined,
      initialCustomCoverUrl: prefillCover || undefined,
      hasMapping: Boolean(prefillNorm),
    };

    if (prefillAniListId > 0) {
      const localMatch = data.items.find((s) => s.anilistId === prefillAniListId);
      if (localMatch) {
        setStandaloneTarget(fromSeries(localMatch));
        return () => {
          cancelled = true;
        };
      }
      const qs = new URLSearchParams({
        scope: "all",
        filter: "all",
        page: "1",
        limit: "200",
        q: String(prefillAniListId),
      });
      void apiJSON<LibraryResponse>(`/admin/api/library?${qs.toString()}`)
        .then((res) => {
          if (cancelled) return;
          const match = (res.items || []).find((s) => s.anilistId === prefillAniListId);
          setStandaloneTarget(match ? fromSeries(match) : fallback);
        })
        .catch(() => {
          if (!cancelled) setStandaloneTarget(fallback);
        });
      return () => {
        cancelled = true;
      };
    }

    setStandaloneTarget(fallback);
    return () => {
      cancelled = true;
    };
  }, [loading, loadSucceeded, data, prefillSig, prefillNorm, prefillAniListId, prefillCover]);

  const clearPrefill = () => {
    setStandaloneTarget(null);
    handledPrefillRef.current = "";
    if (searchParams.has("norm") || searchParams.has("anilistId") || searchParams.has("cover")) {
      const next = new URLSearchParams(searchParams);
      next.delete("norm");
      next.delete("anilistId");
      next.delete("cover");
      setSearchParams(next, { replace: true });
    }
  };

  const applySearch = (e: React.FormEvent) => {
    e.preventDefault();
    setPage(1);
    setActiveQuery(queryInput.trim());
  };

  const rescanStorage = async () => {
    setScanning(true);
    try {
      const res = await apiJSON<{
        scannedTorrents: number;
        adoptedEntries: number;
        prunedEntries: number;
      }>("/admin/api/storage/scan", { method: "POST" });
      notify(
        `Scanned ${res.scannedTorrents} .torrent files, adopted ${res.adoptedEntries}, pruned ${res.prunedEntries}`,
        "success",
      );
      await Promise.all([refreshOverview(), loadLibrary(true)]);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Scan failed", "error");
    } finally {
      setScanning(false);
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Library</h2>
          <p className="text-xs text-neutral-400">
            Organize local series, AniList matches, torrent categories, and release numbering
          </p>
        </div>
        <button
          type="button"
          disabled={scanning}
          onClick={() => void rescanStorage()}
          className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${scanning ? "animate-spin" : ""}`} />
          Rescan &amp; Adopt
        </button>
      </div>

      <section className="space-y-3 rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div
            className="inline-flex items-center overflow-hidden rounded-md border border-neutral-700 bg-neutral-950 text-xs"
            role="group"
            aria-label="Library scope"
          >
            <button
              type="button"
              onClick={() => {
                setScope("local");
                setPage(1);
              }}
              className={`px-3 py-1.5 transition-colors ${
                scope === "local"
                  ? "bg-brand-600/80 font-medium text-white"
                  : "text-neutral-300 hover:bg-neutral-800/70 hover:text-neutral-100"
              }`}
            >
              Library
            </button>
            <button
              type="button"
              onClick={() => {
                setScope("all");
                setPage(1);
              }}
              className={`border-l border-neutral-700 px-3 py-1.5 transition-colors ${
                scope === "all"
                  ? "bg-brand-600/80 font-medium text-white"
                  : "text-neutral-300 hover:bg-neutral-800/70 hover:text-neutral-100"
              }`}
            >
              All mappings
            </button>
          </div>
          <span className="text-xs text-neutral-400">{data.total} series</span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <form onSubmit={applySearch} className="flex min-w-[220px] flex-1 items-center gap-1.5">
            <div className="relative flex-1">
              <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-neutral-500" />
              <input
                type="text"
                value={queryInput}
                onChange={(e) => setQueryInput(e.target.value)}
                placeholder="Search title, key, AniList ID, torrent..."
                className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-1.5 pl-8 pr-2.5 text-xs text-neutral-100 outline-none focus:border-brand-500"
              />
            </div>
            <button
              type="submit"
              className="rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
            >
              Search
            </button>
            {activeQuery && (
              <button
                type="button"
                onClick={() => {
                  setQueryInput("");
                  setActiveQuery("");
                  setPage(1);
                }}
                className="rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-400 hover:text-neutral-200"
              >
                Clear
              </button>
            )}
          </form>
          <select
            value={filter}
            onChange={(e) => {
              setFilter(e.target.value as LibraryFilter);
              setPage(1);
            }}
            aria-label="Filter library"
            className="rounded-lg border border-neutral-700 bg-neutral-950 px-2.5 py-1.5 text-xs text-neutral-200 outline-none focus:border-brand-500"
          >
            <option value="all">All</option>
            <option value="unmatched">Unmatched</option>
            <option value="manual">Manual Overrides</option>
            <option value="uncategorized">Uncategorized</option>
          </select>
        </div>
      </section>

      {data.uncategorizedCount > 0 && (
        <div className="flex flex-wrap items-start justify-between gap-3 rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-200">
          <div className="flex items-start gap-2">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-300" />
            <div>
              <div className="font-medium">Uncategorized items are hidden</div>
              <div className="mt-0.5 text-amber-200/80">
                {data.uncategorizedCount}{" "}
                {data.uncategorizedCount === 1 ? "item is" : "items are"} uncategorized. Assign a
                category to make {data.uncategorizedCount === 1 ? "it" : "them"} visible.
              </div>
            </div>
          </div>
          {(scope !== "local" || filter !== "uncategorized") && (
            <button
              type="button"
              onClick={() => {
                setScope("local");
                setFilter("uncategorized");
                setPage(1);
              }}
              className="rounded-md border border-amber-500/50 bg-amber-500/15 px-2.5 py-1 text-xs font-medium text-amber-100 hover:bg-amber-500/25"
            >
              Show uncategorized
            </button>
          )}
        </div>
      )}

      {standaloneTarget && (
        <section className="rounded-xl border border-brand-500/30 bg-neutral-900/80 p-4">
          <h3 className="text-sm font-semibold text-neutral-100">Edit Mapping</h3>
          <LibrarySeriesEditor
            key={`standalone:${standaloneTarget.normalizedTitles.join(",")}:${standaloneTarget.initialAniListId || 0}`}
            normalizedTitles={standaloneTarget.normalizedTitles}
            initialAniListId={standaloneTarget.initialAniListId}
            initialDisplayTitle={standaloneTarget.initialDisplayTitle}
            initialCustomCoverUrl={standaloneTarget.initialCustomCoverUrl}
            hasMapping={standaloneTarget.hasMapping}
            onSaved={() => {
              clearPrefill();
              void loadLibrary(true);
            }}
            onReset={() => {
              clearPrefill();
              void loadLibrary(true);
            }}
            onCancel={clearPrefill}
          />
        </section>
      )}

      {loading ? (
        <div className="flex items-center justify-center gap-2 rounded-xl border border-neutral-800 bg-neutral-900/80 p-6 text-center text-sm text-neutral-400">
          <Loader2 className="h-4 w-4 shrink-0 animate-spin" />
          <span>Loading library...</span>
        </div>
      ) : data.items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-neutral-800 bg-neutral-900/80 p-8 text-center text-sm text-neutral-400">
          {scope === "all"
            ? "No mappings match the current filters."
            : "No local series match the current filters. Use Rescan & Adopt to add folders or archives from the torrent directory."}
        </div>
      ) : (
        <div className="space-y-3">
          {data.items.map((series) => (
            <LibrarySeriesCard
              key={series.id}
              series={series}
              onChanged={() => void loadLibrary(true)}
            />
          ))}
        </div>
      )}

      {(page > 1 || data.hasNextPage) && (
        <div className="flex items-center justify-between border-t border-neutral-800 pt-3 text-xs text-neutral-400">
          <span>Page {page}</span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              disabled={page <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              Prev
            </button>
            <button
              type="button"
              disabled={!data.hasNextPage}
              onClick={() => setPage((p) => p + 1)}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
            >
              Next
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}
    </div>
  );
}

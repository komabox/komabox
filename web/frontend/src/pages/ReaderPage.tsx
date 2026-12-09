// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import {
  ArrowLeft,
  ChevronLeft,
  ChevronRight,
  Copy,
  Maximize2,
  Minimize2,
  RefreshCw,
  Terminal,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { fmtProviderName, fmtRate, fmtTransferState, streamPageUrl } from "../lib/format";
import type { PagesResult } from "../types/api";

type ReaderMode = "single" | "strip";
type ReaderFit = "width" | "height" | "original";

export function ReaderPage() {
  const { releaseToken = "" } = useParams();
  const decodedToken = decodeURIComponent(releaseToken);
  const location = useLocation();
  const navigate = useNavigate();
  const { token, notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();
  const navState = location.state as { backTo?: string; browseFrom?: string } | null;

  const uncached = searchParams.get("uncached") || "";
  const seriesParam = searchParams.get("series") || "";
  const pageIndex = Math.max(0, Number(searchParams.get("page") || "0") || 0);
  const mode = (searchParams.get("mode") as ReaderMode) || "single";
  const fit = (searchParams.get("fit") as ReaderFit) || "width";
  const [resolvedSeriesId, setResolvedSeriesId] = useState("");

  const [result, setResult] = useState<PagesResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [autoPoll, setAutoPoll] = useState(true);
  const [reloadTick, setReloadTick] = useState(0);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [renderedSrc, setRenderedSrc] = useState<string>("");
  const [renderedAlt, setRenderedAlt] = useState<string>("");
  const [pageLoading, setPageLoading] = useState(false);

  const stageRef = useRef<HTMLDivElement>(null);
  const wasPlaceholderRef = useRef(false);
  const prevPageIndexRef = useRef<number>(pageIndex);

  const pagesEndpoint = useMemo(() => {
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    const s = qs.toString();
    return `/api/v1/stream/${encodeURIComponent(decodedToken)}/pages${s ? `?${s}` : ""}`;
  }, [decodedToken, uncached]);

  const updateParam = useCallback(
    (patch: Record<string, string>) => {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          for (const [k, v] of Object.entries(patch)) {
            if (v) next.set(k, v);
            else next.delete(k);
          }
          return next;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const fetchPages = useCallback(
    async (silent: boolean) => {
      if (!silent) {
        setLoading(true);
        setError(null);
      }
      try {
        const res = await apiJSON<PagesResult>(pagesEndpoint);
        if (wasPlaceholderRef.current && res.ready) {
          notify("Archive ready — loaded manga pages", "success");
          updateParam({ page: "0" });
        }
        wasPlaceholderRef.current = res.isPlaceholder;
        setResult(res);
        setReloadTick((n) => n + 1);
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Failed to load stream";
        setError(msg);
        if (!silent) notify(msg, "error");
      } finally {
        setLoading(false);
      }
    },
    [pagesEndpoint, notify, updateParam],
  );

  useEffect(() => {
    wasPlaceholderRef.current = false;
    void fetchPages(false);
  }, [fetchPages]);

  useEffect(() => {
    if (navState?.backTo || seriesParam || !decodedToken) return;
    let cancelled = false;
    apiJSON<{ seriesId?: string }>(`/api/v1/release/${encodeURIComponent(decodedToken)}/series`)
      .then((res) => {
        if (!cancelled && res.seriesId) {
          setResolvedSeriesId(res.seriesId);
        }
      })
      .catch(() => {
        // Fall back to /browse if parent series cannot be resolved.
      });
    return () => {
      cancelled = true;
    };
  }, [navState?.backTo, seriesParam, decodedToken]);

  // Automatic polling while download / placeholder is active.
  useEffect(() => {
    if (!result?.isPlaceholder || !autoPoll) return;
    const id = window.setTimeout(() => {
      if (document.visibilityState === "visible") {
        void fetchPages(true);
      }
    }, 2500);
    return () => window.clearTimeout(id);
  }, [result, autoPoll, fetchPages]);

  const pages = result?.pages || [];
  const safePageIndex = pages.length > 0 ? Math.min(pageIndex, pages.length - 1) : 0;
  const activeToken = result?.releaseToken || decodedToken;
  const currentPage = pages[safePageIndex];

  const targetSingleSrc = useMemo(() => {
    if (!currentPage) return "";
    return streamPageUrl(activeToken, currentPage.index, {
      uncached,
      token: token || undefined,
      cacheBust: result?.isPlaceholder || reloadTick ? reloadTick : undefined,
    });
  }, [activeToken, currentPage, uncached, token, result?.isPlaceholder, reloadTick]);

  // Double-buffer single-page image transitions so the page height and scrollbar never collapse while loading the next page.
  useEffect(() => {
    if (mode !== "single" || !targetSingleSrc || !currentPage) return;
    if (renderedSrc === targetSingleSrc) return;

    let cancelled = false;
    const isPageTurn = prevPageIndexRef.current !== safePageIndex;
    setPageLoading(true);

    const img = new Image();
    img.onload = () => {
      if (cancelled) return;
      setRenderedSrc(targetSingleSrc);
      setRenderedAlt(currentPage.name);
      setPageLoading(false);
      if (isPageTurn) {
        prevPageIndexRef.current = safePageIndex;
        window.scrollTo({ top: 0, behavior: "smooth" });
      }
    };
    img.onerror = () => {
      if (cancelled) return;
      setRenderedSrc(targetSingleSrc);
      setRenderedAlt(currentPage.name);
      setPageLoading(false);
      prevPageIndexRef.current = safePageIndex;
    };
    img.src = targetSingleSrc;

    return () => {
      cancelled = true;
    };
  }, [mode, targetSingleSrc, currentPage, renderedSrc, safePageIndex]);

  // Preload next page when ready in single-page mode.
  useEffect(() => {
    if (!result?.ready || mode !== "single" || safePageIndex + 1 >= pages.length) return;
    const img = new Image();
    img.src = streamPageUrl(activeToken, safePageIndex + 1, {
      uncached,
      token: token || undefined,
    });
  }, [result?.ready, mode, safePageIndex, pages.length, activeToken, uncached, token]);

  const stepPage = useCallback(
    (delta: number) => {
      if (pages.length === 0) return;
      const next = Math.max(0, Math.min(pages.length - 1, safePageIndex + delta));
      if (next !== safePageIndex) {
        updateParam({ page: String(next) });
      }
    },
    [pages.length, safePageIndex, updateParam],
  );

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName || "";
      if (tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA") return;
      if (e.key === "ArrowLeft") stepPage(-1);
      if (e.key === "ArrowRight") stepPage(1);
      if (e.key.toLowerCase() === "f" && stageRef.current) {
        if (!document.fullscreenElement) {
          void stageRef.current.requestFullscreen();
        } else {
          void document.exitFullscreen();
        }
      }
    };
    const onFsChange = () => setIsFullscreen(Boolean(document.fullscreenElement));
    window.addEventListener("keydown", onKeyDown);
    document.addEventListener("fullscreenchange", onFsChange);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("fullscreenchange", onFsChange);
    };
  }, [stepPage]);

  const toggleFullscreen = () => {
    if (!stageRef.current) return;
    if (!document.fullscreenElement) {
      void stageRef.current.requestFullscreen();
    } else {
      void document.exitFullscreen();
    }
  };

  const fitClass =
    fit === "height"
      ? "max-h-[82vh] w-auto"
      : fit === "original"
        ? "max-w-none"
        : "w-full max-w-[920px] h-auto";

  const pct = Math.min(100, Math.round((result?.progress || 0) * 100));

  const goBack = () => {
    if (navState?.backTo) {
      navigate(navState.backTo, navState.browseFrom ? { state: { from: navState.browseFrom } } : undefined);
      return;
    }
    const targetSeries = seriesParam || resolvedSeriesId;
    if (targetSeries) {
      const qs = uncached ? `?uncached=${encodeURIComponent(uncached)}` : "";
      navigate(`/series/${encodeURIComponent(targetSeries)}${qs}`);
      return;
    }
    navigate("/browse");
  };

  return (
    <div ref={stageRef} className="space-y-3 rounded-xl bg-slate-950 p-1">
      {/* Top Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-800 bg-slate-900/90 px-3.5 py-2.5">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            onClick={goBack}
            className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs text-slate-200 hover:border-slate-500"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            Back
          </button>
          <div>
            <h2 className="text-sm font-semibold text-slate-100">Stream Reader</h2>
            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-slate-400">
              {result && (
                <>
                  <span
                    className={`rounded-full px-2 py-0.5 font-medium ${
                      result.ready
                        ? "bg-emerald-500/20 text-emerald-300"
                        : "bg-amber-500/20 text-amber-300"
                    }`}
                  >
                    {result.ready ? "Ready" : "Placeholder Active"}
                  </span>
                  {result.provider && (
                    <span className="rounded-full bg-indigo-500/20 px-2 py-0.5 text-indigo-300">
                      {fmtProviderName(result.provider)}
                    </span>
                  )}
                  {result.state && <span>{fmtTransferState(result.state)}</span>}
                  <span>• {result.pageCount} pages</span>
                </>
              )}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={async () => {
              await navigator.clipboard.writeText(decodedToken);
              notify("Copied releaseToken", "success");
            }}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
          >
            <Copy className="h-3 w-3" /> Token
          </button>
          <Link
            to={`/explorer?${new URLSearchParams({
              endpoint: "pages",
              releaseToken: decodedToken,
              uncached,
            }).toString()}`}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
          >
            <Terminal className="h-3 w-3" /> JSON
          </Link>
          <button
            type="button"
            onClick={toggleFullscreen}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
            title="Toggle Fullscreen (F)"
          >
            {isFullscreen ? <Minimize2 className="h-3.5 w-3.5" /> : <Maximize2 className="h-3.5 w-3.5" />}
          </button>
        </div>
      </div>

      {/* Placeholder / Live Transfer Banner */}
      {result?.isPlaceholder && (
        <div className="rounded-xl border border-amber-500/40 bg-amber-950/30 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="space-y-1">
              <div className="text-sm font-semibold text-amber-200">
                Transfer in progress — live PNG placeholder active
              </div>
              <div className="text-xs text-amber-200/80">
                Provider: {fmtProviderName(result.provider) || "-"} • State: {fmtTransferState(result.state || "buffering")} • {pct}% •{" "}
                {fmtRate(result.speedBps)} • Peers {result.peers || 0} (Seeds {result.seeders || 0})
              </div>
            </div>
            <div className="flex items-center gap-3">
              <label className="flex cursor-pointer items-center gap-1.5 text-xs text-slate-200">
                <input
                  type="checkbox"
                  checked={autoPoll}
                  onChange={(e) => setAutoPoll(e.target.checked)}
                  className="rounded border-slate-600 bg-slate-900"
                />
                Auto-poll (2.5s)
              </label>
              <button
                type="button"
                onClick={() => void fetchPages(true)}
                className="inline-flex items-center gap-1 rounded-md bg-amber-500/20 px-3 py-1.5 text-xs font-medium text-amber-200 ring-1 ring-amber-500/40 hover:bg-amber-500/30"
              >
                <RefreshCw className="h-3 w-3" /> Check Now
              </button>
            </div>
          </div>
          <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-slate-900">
            <div className="h-full bg-amber-400 transition-all" style={{ width: `${pct}%` }} />
          </div>
        </div>
      )}

      {/* Reader Controls */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-800 bg-slate-900/80 p-2.5">
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            disabled={safePageIndex <= 0}
            onClick={() => stepPage(-1)}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500 disabled:opacity-40"
          >
            <ChevronLeft className="h-3.5 w-3.5" /> Prev
          </button>
          <select
            value={safePageIndex}
            onChange={(e) => updateParam({ page: e.target.value })}
            className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
          >
            {pages.map((p) => (
              <option key={p.index} value={p.index}>
                {p.index + 1} / {pages.length} — {p.name}
              </option>
            ))}
          </select>
          <button
            type="button"
            disabled={safePageIndex >= pages.length - 1}
            onClick={() => stepPage(1)}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500 disabled:opacity-40"
          >
            Next <ChevronRight className="h-3.5 w-3.5" />
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <select
            value={mode}
            onChange={(e) => updateParam({ mode: e.target.value })}
            className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
          >
            <option value="single">Mode: Single Page</option>
            <option value="strip">Mode: Vertical Strip</option>
          </select>
          <select
            value={fit}
            onChange={(e) => updateParam({ fit: e.target.value })}
            className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
          >
            <option value="width">Fit: Width</option>
            <option value="height">Fit: Height</option>
            <option value="original">Fit: Original</option>
          </select>
          <button
            type="button"
            onClick={() => setReloadTick((n) => n + 1)}
            className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
          >
            <RefreshCw className={`h-3 w-3 ${pageLoading ? "animate-spin" : ""}`} /> Reload Image
          </button>
        </div>
      </div>

      {/* Viewport */}
      <div className="flex min-h-[420px] flex-col items-center justify-center overflow-auto rounded-xl border border-slate-800 bg-black/70 p-3">
        {loading ? (
          <div className="text-sm text-slate-400">Resolving stream (up to 6s grace window)...</div>
        ) : error ? (
          <div className="text-sm text-red-300">Stream error: {error}</div>
        ) : pages.length === 0 ? (
          <div className="text-sm text-slate-400">No readable pages found in archive.</div>
        ) : mode === "strip" && !result?.isPlaceholder ? (
          <div className="flex w-full flex-col items-center gap-3">
            {pages.map((p) => (
              <img
                key={p.index}
                src={streamPageUrl(activeToken, p.index, {
                  uncached,
                  token: token || undefined,
                  cacheBust: reloadTick || undefined,
                })}
                alt={p.name}
                loading="lazy"
                className={`${fitClass} rounded bg-slate-900`}
              />
            ))}
          </div>
        ) : currentPage ? (
          <div className="relative flex w-full justify-center">
            <button
              type="button"
              onClick={() => stepPage(-1)}
              aria-label="Previous page"
              className="absolute inset-y-0 left-0 w-1/3 cursor-pointer"
            />
            {renderedSrc ? (
              <img
                src={renderedSrc}
                alt={renderedAlt || currentPage.name}
                className={`${fitClass} rounded bg-slate-900 transition-opacity duration-150 ${
                  pageLoading ? "opacity-75" : "opacity-100"
                }`}
              />
            ) : (
              <div className="py-24 text-sm text-slate-400">Loading page...</div>
            )}
            <button
              type="button"
              onClick={() => stepPage(1)}
              aria-label="Next page"
              className="absolute inset-y-0 right-0 w-1/3 cursor-pointer"
            />
          </div>
        ) : null}
      </div>
    </div>
  );
}

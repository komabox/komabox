// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { type CSSProperties, useCallback, useEffect, useMemo, useRef, useState } from "react";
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
import { apiFetch, apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, invalidateApiCache, peekCachedJSON } from "../lib/api";
import { copyToClipboard } from "../lib/clipboard";
import { fmtProviderName, fmtRate, fmtTransferState, streamPageUrl } from "../lib/format";
import type { PageInfo, PagesResult } from "../types/api";

type ReaderMode = "single" | "strip";
type ReaderFit = "width" | "height" | "original";

const STRIP_LOAD_MARGIN = "2500px 0px";
const STRIP_UNLOAD_MARGIN = "6000px 0px";

function StripPage({
  page,
  src,
  fit,
  fitClass,
}: {
  page: PageInfo;
  src: string;
  fit: ReaderFit;
  fitClass: string;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [shouldLoad, setShouldLoad] = useState(false);
  const [blobSrc, setBlobSrc] = useState<string>("");
  const [loaded, setLoaded] = useState(false);
  const [errored, setErrored] = useState(false);
  const [retryTick, setRetryTick] = useState(0);
  const [naturalSize, setNaturalSize] = useState<{ width: number; height: number } | null>(null);

  useEffect(() => {
    setShouldLoad(false);
    setBlobSrc("");
    setLoaded(false);
    setErrored(false);
    setNaturalSize(null);
  }, [src]);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    if (typeof IntersectionObserver === "undefined") {
      setShouldLoad(true);
      return;
    }

    if (!shouldLoad) {
      const loadObserver = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            setShouldLoad(true);
            loadObserver.disconnect();
          }
        },
        { rootMargin: STRIP_LOAD_MARGIN },
      );
      loadObserver.observe(el);
      return () => loadObserver.disconnect();
    }

    const unloadObserver = new IntersectionObserver(
      (entries) => {
        if (entries.every((entry) => !entry.isIntersecting)) {
          setShouldLoad(false);
          setLoaded(false);
          unloadObserver.disconnect();
        }
      },
      { rootMargin: STRIP_UNLOAD_MARGIN },
    );
    unloadObserver.observe(el);
    return () => unloadObserver.disconnect();
  }, [shouldLoad, src]);

  const effectiveSrc =
    retryTick > 0 ? `${src}${src.includes("?") ? "&" : "?"}retry=${retryTick}` : src;

  useEffect(() => {
    if (!shouldLoad) {
      setBlobSrc("");
      return;
    }
    const controller = new AbortController();
    let createdUrl = "";
    let cancelled = false;
    setErrored(false);

    void apiFetch(effectiveSrc, { signal: controller.signal })
      .then(async (resp) => {
        if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
        const blob = await resp.blob();
        if (cancelled) return;
        createdUrl = URL.createObjectURL(blob);
        setBlobSrc(createdUrl);
      })
      .catch((err) => {
        if (cancelled || (err instanceof DOMException && err.name === "AbortError")) return;
        setErrored(true);
      });

    return () => {
      cancelled = true;
      controller.abort();
      if (createdUrl) {
        URL.revokeObjectURL(createdUrl);
      }
    };
  }, [shouldLoad, effectiveSrc]);

  let placeholderSizeClass = "w-full max-w-[920px] aspect-[2/3]";
  let placeholderStyle: CSSProperties | undefined;

  if (naturalSize) {
    const ratio = `${naturalSize.width} / ${naturalSize.height}`;
    if (fit === "height") {
      placeholderSizeClass = "max-w-full";
      placeholderStyle = {
        height: `min(82vh, ${naturalSize.height}px)`,
        aspectRatio: ratio,
      };
    } else if (fit === "original") {
      placeholderSizeClass = "max-w-none";
      placeholderStyle = {
        width: `${naturalSize.width}px`,
        height: `${naturalSize.height}px`,
      };
    } else {
      placeholderSizeClass = "w-full max-w-[920px]";
      placeholderStyle = { aspectRatio: ratio };
    }
  } else if (fit === "height") {
    placeholderSizeClass = "h-[82vh] aspect-[2/3] max-w-full";
  }

  return (
    <div
      ref={containerRef}
      style={loaded ? undefined : placeholderStyle}
      className={
        loaded
          ? "flex w-full justify-center"
          : `relative flex items-center justify-center bg-neutral-900/80 ring-1 ring-neutral-800/60 ${placeholderSizeClass}`
      }
    >
      {shouldLoad && blobSrc && !errored && (
        <img
          src={blobSrc}
          alt={page.name}
          decoding="async"
          onLoad={(e) => {
            const { naturalWidth, naturalHeight } = e.currentTarget;
            if (naturalWidth > 0 && naturalHeight > 0) {
              setNaturalSize({ width: naturalWidth, height: naturalHeight });
            }
            setLoaded(true);
          }}
          onError={() => setErrored(true)}
          className={
            loaded
              ? `${fitClass} bg-neutral-900`
              : "absolute inset-0 h-full w-full object-contain opacity-0"
          }
        />
      )}
      {!loaded && !errored && (
        <div className="select-none text-xs text-neutral-500">
          {shouldLoad ? `Loading page ${page.index + 1}...` : `Page ${page.index + 1}`}
        </div>
      )}
      {errored && (
        <div className="flex flex-col items-center gap-2 text-xs text-red-300">
          <span>Failed to load page {page.index + 1}</span>
          <button
            type="button"
            onClick={() => {
              setErrored(false);
              setLoaded(false);
              setRetryTick((n) => n + 1);
            }}
            className="rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-neutral-200 hover:border-neutral-500"
          >
            Retry
          </button>
        </div>
      )}
    </div>
  );
}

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
  const blobCacheRef = useRef<Map<string, Promise<string>>>(new Map());
  const blobUrlsRef = useRef<Map<string, string>>(new Map());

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

  const updateParamRef = useRef(updateParam);
  updateParamRef.current = updateParam;
  const notifyRef = useRef(notify);
  notifyRef.current = notify;

  const fetchPages = useCallback(
    async (silent: boolean) => {
      const cached = !silent ? peekCachedJSON<PagesResult>(pagesEndpoint) : undefined;
      if (cached) {
        setResult(cached);
        setLoading(false);
        setError(null);
      } else if (!silent) {
        setLoading(true);
        setError(null);
      }
      try {
        const res = await apiJSON<PagesResult>(pagesEndpoint, {
          cacheTtlMs: silent ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
          bypassCache: silent,
        });
        if (res.isPlaceholder) {
          invalidateApiCache(pagesEndpoint);
        }
        const wasPlaceholder = wasPlaceholderRef.current;
        if (wasPlaceholder && res.ready) {
          notifyRef.current("Archive ready — loaded manga pages", "success");
          updateParamRef.current({ page: "0" });
        }
        wasPlaceholderRef.current = res.isPlaceholder;
        setResult(res);
        if (res.isPlaceholder || wasPlaceholder) {
          setReloadTick((n) => n + 1);
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Failed to load stream";
        if (!cached) {
          setError(msg);
          if (!silent) notifyRef.current(msg, "error");
        }
      } finally {
        setLoading(false);
      }
    },
    [pagesEndpoint],
  );

  useEffect(() => {
    wasPlaceholderRef.current = false;
    void fetchPages(false);
  }, [fetchPages]);

  useEffect(() => {
    if (navState?.backTo || seriesParam || !decodedToken) return;
    let cancelled = false;
    apiJSON<{ seriesId?: string }>(`/api/v1/release/${encodeURIComponent(decodedToken)}/series`, {
      cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS,
    })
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

  const pageCacheBust = result?.isPlaceholder || reloadTick ? reloadTick : undefined;

  const clearBlobCache = useCallback(() => {
    for (const blobUrl of blobUrlsRef.current.values()) {
      URL.revokeObjectURL(blobUrl);
    }
    blobUrlsRef.current.clear();
    blobCacheRef.current.clear();
  }, []);

  // Clear in-memory single-page blob cache when stream identity or cache-bust changes, and on unmount.
  useEffect(() => {
    clearBlobCache();
    return clearBlobCache;
  }, [activeToken, uncached, token, pageCacheBust, clearBlobCache]);

  const getOrLoadBlobUrl = useCallback((url: string): Promise<string> => {
    const cache = blobCacheRef.current;
    const existing = cache.get(url);
    if (existing) {
      // Refresh insertion order for simple LRU eviction.
      cache.delete(url);
      cache.set(url, existing);
      return existing;
    }

    const promise = apiFetch(url).then(async (resp) => {
      if (!resp.ok) {
        throw new Error(`HTTP ${resp.status}`);
      }
      const blob = await resp.blob();
      const blobUrl = URL.createObjectURL(blob);
      if (cache.get(url) !== promise) {
        // Evicted or cleared while in flight.
        URL.revokeObjectURL(blobUrl);
        return blobUrl;
      }
      blobUrlsRef.current.set(url, blobUrl);
      return blobUrl;
    });

    promise.catch(() => {
      if (cache.get(url) === promise) {
        cache.delete(url);
      }
    });

    cache.set(url, promise);

    const maxCachedImages = 24;
    while (cache.size > maxCachedImages) {
      const oldestKey = cache.keys().next().value;
      if (!oldestKey) break;
      cache.delete(oldestKey);
      const oldBlob = blobUrlsRef.current.get(oldestKey);
      if (oldBlob) {
        URL.revokeObjectURL(oldBlob);
        blobUrlsRef.current.delete(oldestKey);
      }
    }

    return promise;
  }, []);

  const targetSingleSrc = useMemo(() => {
    if (!currentPage) return "";
    return streamPageUrl(activeToken, currentPage.index, {
      uncached,
      cacheBust: pageCacheBust,
    });
  }, [activeToken, currentPage, uncached, pageCacheBust]);

  // Double-buffer single-page image transitions using authenticated Blob URLs (never putting tokens in <img src>).
  useEffect(() => {
    if (mode !== "single" || !targetSingleSrc || !currentPage) return;

    const isPageTurn = prevPageIndexRef.current !== safePageIndex;
    const commitPage = (blobUrl: string) => {
      setRenderedSrc(blobUrl);
      setRenderedAlt(currentPage.name);
      setPageLoading(false);
      if (isPageTurn) {
        prevPageIndexRef.current = safePageIndex;
        window.scrollTo({ top: 0, behavior: "smooth" });
      }
    };

    const cachedBlob = blobUrlsRef.current.get(targetSingleSrc);
    if (cachedBlob) {
      if (renderedSrc !== cachedBlob) {
        commitPage(cachedBlob);
      }
      return;
    }

    let cancelled = false;
    setPageLoading(true);

    void getOrLoadBlobUrl(targetSingleSrc)
      .then((blobUrl) => {
        if (cancelled) return;
        commitPage(blobUrl);
      })
      .catch(() => {
        if (cancelled) return;
        setPageLoading(false);
        prevPageIndexRef.current = safePageIndex;
      });

    return () => {
      cancelled = true;
    };
  }, [mode, targetSingleSrc, currentPage, renderedSrc, safePageIndex, getOrLoadBlobUrl]);

  // Preload 3 pages ahead and 1 page behind when ready in single-page mode.
  useEffect(() => {
    if (!result?.ready || mode !== "single" || pages.length === 0) return;
    const offsets = [1, 2, 3, -1];
    for (const offset of offsets) {
      const idx = safePageIndex + offset;
      if (idx < 0 || idx >= pages.length) continue;
      const url = streamPageUrl(activeToken, pages[idx].index, {
        uncached,
        cacheBust: pageCacheBust,
      });
      void getOrLoadBlobUrl(url).catch(() => {
        // Ignore preload failures; active page fetch handles retries/errors.
      });
    }
  }, [result?.ready, mode, safePageIndex, pages, activeToken, uncached, pageCacheBust, getOrLoadBlobUrl]);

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
      navigate(`/admin/series/${encodeURIComponent(targetSeries)}${qs}`);
      return;
    }
    navigate("/admin/browse");
  };

  return (
    <div ref={stageRef} className="space-y-3 rounded-xl bg-neutral-950 p-1">
      {/* Top Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-neutral-800 bg-neutral-900/90 px-3.5 py-2.5">
        <div className="flex items-center gap-2.5">
          <button
            type="button"
            onClick={goBack}
            className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <ArrowLeft className="h-3.5 w-3.5" />
            Back
          </button>
          <div>
            <h2 className="text-sm font-semibold text-neutral-100">Stream Reader</h2>
            <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-neutral-400">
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
                    <span className="rounded-full bg-brand-500/20 px-2 py-0.5 text-brand-300">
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
              const ok = await copyToClipboard(decodedToken);
              notify(ok ? "Copied releaseToken" : "Failed to copy to clipboard", ok ? "success" : "error");
            }}
            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <Copy className="h-3 w-3" /> Token
          </button>
          <Link
            to={`/admin/explorer?${new URLSearchParams({
              endpoint: "pages",
              releaseToken: decodedToken,
              uncached,
            }).toString()}`}
            title="Pages JSON"
            aria-label="Pages JSON"
            className="inline-flex items-center rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <Terminal className="h-3 w-3" />
          </Link>
          <button
            type="button"
            onClick={toggleFullscreen}
            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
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
              <label className="flex cursor-pointer items-center gap-1.5 text-xs text-neutral-200">
                <input
                  type="checkbox"
                  checked={autoPoll}
                  onChange={(e) => setAutoPoll(e.target.checked)}
                  className="rounded border-neutral-600 bg-neutral-900"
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
          <div className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-neutral-900">
            <div className="h-full bg-amber-400 transition-all" style={{ width: `${pct}%` }} />
          </div>
        </div>
      )}

      {/* Reader Controls */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-neutral-800 bg-neutral-900/80 p-2.5">
        <div className="flex items-center gap-1.5">
          <button
            type="button"
            disabled={safePageIndex <= 0}
            onClick={() => stepPage(-1)}
            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
          >
            <ChevronLeft className="h-3.5 w-3.5" /> Prev
          </button>
          <select
            value={safePageIndex}
            onChange={(e) => updateParam({ page: e.target.value })}
            className="rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs text-neutral-200 outline-none"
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
            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
          >
            Next <ChevronRight className="h-3.5 w-3.5" />
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <select
            value={mode}
            onChange={(e) => updateParam({ mode: e.target.value })}
            className="rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs text-neutral-200 outline-none"
          >
            <option value="single">Mode: Single Page</option>
            <option value="strip">Mode: Vertical Strip</option>
          </select>
          <select
            value={fit}
            onChange={(e) => updateParam({ fit: e.target.value })}
            className="rounded-md border border-neutral-700 bg-neutral-950 px-2.5 py-1 text-xs text-neutral-200 outline-none"
          >
            <option value="width">Fit: Width</option>
            <option value="height">Fit: Height</option>
            <option value="original">Fit: Original</option>
          </select>
          <button
            type="button"
            onClick={() => setReloadTick((n) => n + 1)}
            className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
          >
            <RefreshCw className={`h-3 w-3 ${pageLoading ? "animate-spin" : ""}`} /> Reload Image
          </button>
        </div>
      </div>

      {/* Viewport */}
      <div className="flex min-h-[420px] flex-col items-center justify-center overflow-auto rounded-xl border border-neutral-800 bg-black/70 p-3">
        {loading ? (
          <div className="text-sm text-neutral-400">Resolving stream (up to 6s grace window)...</div>
        ) : error ? (
          <div className="text-sm text-red-300">Stream error: {error}</div>
        ) : pages.length === 0 ? (
          <div className="text-sm text-neutral-400">No readable pages found in archive.</div>
        ) : mode === "strip" && !result?.isPlaceholder ? (
          <div className="flex w-full flex-col items-center">
            {pages.map((p) => (
              <StripPage
                key={p.index}
                page={p}
                src={streamPageUrl(activeToken, p.index, {
                  uncached,
                  cacheBust: reloadTick || undefined,
                })}
                fit={fit}
                fitClass={fitClass}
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
                className={`${fitClass} rounded bg-neutral-900 transition-opacity duration-150 ${
                  pageLoading ? "opacity-75" : "opacity-100"
                }`}
              />
            ) : (
              <div className="py-24 text-sm text-neutral-400">Loading page...</div>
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

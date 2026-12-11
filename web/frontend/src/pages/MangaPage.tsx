// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { KeyRound, RefreshCw, Shield } from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import { SeriesTorrentsCard, useSeriesViewMode } from "../components/SeriesTorrentsCard";
import { groupReleasesByTorrent, type TorrentSortBy } from "../components/TorrentGroupsList";
import { ApiError, apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, fetchHealthz, getStoredAccessToken, peekCachedJSON, setStoredAccessToken } from "../lib/api";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

async function fetchPublicAPI<T>(path: string, token: string, bypassCache = false): Promise<T> {
  return apiJSON<T>(path, {
    headers: token ? { Authorization: `Bearer ${token}` } : undefined,
    skipAuthPrompt: true,
    cacheTtlMs: bypassCache ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
    bypassCache,
  });
}

function extractUrlToken(searchParams: URLSearchParams): string {
  const hash = window.location.hash.replace(/^#/, "");
  if (hash) {
    const hashParams = new URLSearchParams(hash);
    const hashTok = hashParams.get("token")?.trim();
    if (hashTok) return hashTok;
  }
  return searchParams.get("token")?.trim() || "";
}

function scrubTokenFromAddressBar(): void {
  const url = new URL(window.location.href);
  let changed = false;
  if (url.searchParams.has("token")) {
    url.searchParams.delete("token");
    changed = true;
  }
  if (url.hash) {
    const hashParams = new URLSearchParams(url.hash.replace(/^#/, ""));
    if (hashParams.has("token")) {
      hashParams.delete("token");
      const nextHash = hashParams.toString();
      url.hash = nextHash ? `#${nextHash}` : "";
      changed = true;
    }
  }
  if (changed) {
    window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash);
  }
}

export function MangaPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const navState = location.state as { token?: string } | null;

  const [initialUrlToken] = useState<string>(() => navState?.token?.trim() || extractUrlToken(searchParams));
  const highlightedRelease = searchParams.get("release")?.trim() || "";
  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";

  useEffect(() => {
    scrubTokenFromAddressBar();
  }, []);

  const [manualToken, setManualToken] = useState("");
  const [tokenDraft, setTokenDraft] = useState("");
  const activeToken = manualToken || initialUrlToken || getStoredAccessToken();

  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);
  const [authNeeded, setAuthNeeded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const [seriesAdminMode, setSeriesAdminMode] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    void fetchHealthz().then((h) => {
      if (cancelled || !h) return;
      const mode = h.seriesAdminMode || "show";
      if (mode === "admin" && decodedId) {
        navigate(`/admin/series/${encodeURIComponent(decodedId)}`, { replace: true });
        return;
      }
      setSeriesAdminMode(mode);
    });
    return () => {
      cancelled = true;
    };
  }, [decodedId, navigate]);

  const [sortBy, setSortBy] = useState<TorrentSortBy>("published");
  const { viewMode, setViewMode, showAllFiles, setShowAllFiles } = useSeriesViewMode();

  const releasesEndpoint = useMemo(() => {
    const qs = new URLSearchParams();
    if (viewMode === "torrents") {
      qs.set("view", "web");
    } else if (showAllFiles) {
      qs.set("view", "all");
    }
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const s = qs.toString();
    return `/api/v1/manga/${encodeURIComponent(decodedId)}/releases${s ? `?${s}` : ""}`;
  }, [decodedId, viewMode, showAllFiles, uncached, category]);

  const detailEndpoint = useMemo(
    () => `/api/v1/manga/${encodeURIComponent(decodedId)}`,
    [decodedId],
  );

  useEffect(() => {
    let cancelled = false;
    const bypass = reloadNonce > 0;
    const cached = !bypass ? peekCachedJSON<SeriesDetail>(detailEndpoint, DEFAULT_PAGE_CACHE_TTL_MS, activeToken || undefined) : undefined;
    if (cached) {
      setDetail(cached);
      setLoadingDetail(false);
    } else {
      setLoadingDetail(true);
    }
    setError(null);

    fetchPublicAPI<SeriesDetail>(detailEndpoint, activeToken, bypass)
      .then((res) => {
        if (cancelled) return;
        setDetail(res);
        setAuthNeeded(false);
      })
      .catch((err) => {
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 401) {
          setAuthNeeded(true);
        } else if (!cached) {
          setError(err instanceof Error ? err.message : "Failed to load manga details.");
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingDetail(false);
      });

    return () => {
      cancelled = true;
    };
  }, [detailEndpoint, activeToken, reloadNonce]);

  const fetchReleases = useCallback(
    async (silent: boolean) => {
      const bypass = silent || reloadNonce > 0;
      const cached = !bypass ? peekCachedJSON<ReleasesResponse>(releasesEndpoint, DEFAULT_PAGE_CACHE_TTL_MS, activeToken || undefined) : undefined;
      if (cached) {
        setReleases(cached.releases || []);
        setLoadingReleases(false);
      } else if (!silent) {
        setLoadingReleases(true);
      }
      try {
        const res = await fetchPublicAPI<ReleasesResponse>(releasesEndpoint, activeToken, bypass);
        setReleases(res.releases || []);
        setAuthNeeded(false);
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          setAuthNeeded(true);
        } else if (!silent && !cached) {
          setError(err instanceof Error ? err.message : "Failed to load releases.");
        }
      } finally {
        if (!silent) setLoadingReleases(false);
      }
    },
    [releasesEndpoint, activeToken, reloadNonce],
  );

  useEffect(() => {
    void fetchReleases(false);
  }, [fetchReleases, reloadNonce]);

  useEffect(() => {
    document.title = detail?.title ? `${detail.title} · Komabox` : "Komabox";
    return () => {
      document.title = "Komabox";
    };
  }, [detail?.title]);

  const hasDownloading = useMemo(
    () => releases.some((r) => r.availability === "downloading"),
    [releases],
  );

  useEffect(() => {
    if (!hasDownloading) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void fetchReleases(true);
      }
    }, 3000);
    return () => window.clearInterval(id);
  }, [hasDownloading, fetchReleases]);

  const torrentGroups = useMemo(
    () => groupReleasesByTorrent(releases, { highlightedRelease, sortBy }),
    [releases, highlightedRelease, sortBy],
  );

  const updateFilter = (key: string, value: string) => {
    const next = new URLSearchParams(searchParams);
    if (value) next.set(key, value);
    else next.delete(key);
    setSearchParams(next);
  };

  return (
    <div className="min-h-screen bg-neutral-950 text-neutral-100">
      <header className="border-b border-neutral-800/80 bg-neutral-900/70 backdrop-blur">
        <div className="mx-auto flex max-w-5xl items-center justify-between gap-3 px-4 py-3">
          <div className="flex items-center gap-2.5">
            <img src="/favicon.svg" alt="Komabox" className="h-7 w-7 shrink-0" />
            <div>
              <div className="text-sm font-semibold text-neutral-100">Komabox</div>
              <div className="text-[11px] text-neutral-400">Series &amp; Torrent Details</div>
            </div>
          </div>
          {seriesAdminMode === "show" && decodedId && (
            <Link
              to={`/admin/series/${encodeURIComponent(decodedId)}`}
              className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800/80 px-3 py-1.5 text-xs font-medium text-neutral-200 transition hover:border-brand-500/60 hover:bg-neutral-800 hover:text-white"
            >
              <Shield className="h-3.5 w-3.5 text-brand-400" />
              Admin View
            </Link>
          )}
        </div>
      </header>

      <main className="mx-auto max-w-5xl space-y-5 px-4 py-6">
        {authNeeded && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const trimmed = tokenDraft.trim();
              setStoredAccessToken(trimmed);
              setManualToken(trimmed);
            }}
            className="rounded-xl border border-amber-500/40 bg-amber-950/20 p-4 space-y-3"
          >
            <div className="flex items-center gap-2 text-sm font-semibold text-amber-200">
              <KeyRound className="h-4 w-4" />
              Access Token Required
            </div>
            <p className="text-xs text-amber-200/80">
              This Komabox server requires an access token. Enter your token to load manga and torrent details.
            </p>
            <div className="flex flex-wrap gap-2">
              <input
                type="password"
                value={tokenDraft}
                onChange={(e) => setTokenDraft(e.target.value)}
                placeholder="Enter KOMABOX_ACCESS_TOKEN"
                className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-1.5 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
              <button
                type="submit"
                className="rounded-lg bg-brand-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
              >
                Unlock
              </button>
            </div>
          </form>
        )}

        {error && !authNeeded ? (
          <div className="rounded-xl border border-red-500/30 bg-red-950/30 p-5 text-sm text-red-200">
            <p>{error}</p>
            <button
              type="button"
              onClick={() => setReloadNonce((n) => n + 1)}
              className="mt-3 inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-100 hover:bg-red-900/50"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              Retry
            </button>
          </div>
        ) : !authNeeded ? (
          <>
            <SeriesDetailCard detail={detail} loading={loadingDetail} />

            <SeriesTorrentsCard
              groups={torrentGroups}
              releases={releases}
              releaseCount={releases.length}
              loading={loadingReleases}
              hasDownloading={hasDownloading}
              viewMode={viewMode}
              onViewModeChange={setViewMode}
              showAllFiles={showAllFiles}
              onShowAllFilesChange={setShowAllFiles}
              sortBy={sortBy}
              onSortChange={setSortBy}
              uncached={uncached}
              onUncachedChange={(value) => updateFilter("uncached", value)}
              category={category}
              onCategoryChange={(value) => updateFilter("category", value)}
              onReload={() => void fetchReleases(false)}
              highlightedRelease={highlightedRelease}
              emptyMessage="No releases match the current filter/policy."
            />
          </>
        ) : null}
      </main>
    </div>
  );
}

export function MangaReleaseRedirectPage() {
  const { releaseToken = "" } = useParams();
  const decodedToken = decodeURIComponent(releaseToken);
  const [searchParams] = useSearchParams();
  const navigate = useNavigate();

  const [initialUrlToken] = useState<string>(() => extractUrlToken(searchParams));
  const [manualToken, setManualToken] = useState("");
  const [tokenDraft, setTokenDraft] = useState("");
  const activeToken = manualToken || initialUrlToken || getStoredAccessToken();
  const [authNeeded, setAuthNeeded] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    scrubTokenFromAddressBar();
  }, []);

  useEffect(() => {
    let cancelled = false;
    setError(null);

    fetchPublicAPI<{ seriesId: string }>(
      `/api/v1/release/${encodeURIComponent(decodedToken)}/series`,
      activeToken,
    )
      .then((res) => {
        if (cancelled) return;
        const qs = new URLSearchParams();
        qs.set("release", decodedToken);
        navigate(`/manga/${encodeURIComponent(res.seriesId)}?${qs.toString()}`, {
          replace: true,
          state: activeToken ? { token: activeToken } : undefined,
        });
      })
      .catch((err) => {
        if (cancelled) return;
        if (err instanceof ApiError && err.status === 401) {
          setAuthNeeded(true);
        } else {
          setError(err instanceof Error ? err.message : "Could not resolve release.");
        }
      });

    return () => {
      cancelled = true;
    };
  }, [decodedToken, activeToken, navigate]);

  return (
    <div className="flex min-h-screen items-center justify-center bg-neutral-950 p-4 text-neutral-100">
      <div className="w-full max-w-md rounded-xl border border-neutral-800 bg-neutral-900/80 p-5 space-y-3">
        {authNeeded ? (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              const trimmed = tokenDraft.trim();
              setStoredAccessToken(trimmed);
              setManualToken(trimmed);
            }}
            className="space-y-3"
          >
            <div className="flex items-center gap-2 text-sm font-semibold text-amber-200">
              <KeyRound className="h-4 w-4" />
              Access Token Required
            </div>
            <p className="text-xs text-neutral-400">
              Enter your Komabox access token to locate this chapter&apos;s series.
            </p>
            <div className="flex gap-2">
              <input
                type="password"
                value={tokenDraft}
                onChange={(e) => setTokenDraft(e.target.value)}
                placeholder="Enter KOMABOX_ACCESS_TOKEN"
                className="min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-1.5 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
              <button
                type="submit"
                className="rounded-lg bg-brand-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
              >
                Unlock
              </button>
            </div>
          </form>
        ) : error ? (
          <div className="text-sm text-red-300">{error}</div>
        ) : (
          <div className="text-sm text-neutral-400">Redirecting to manga torrent details...</div>
        )}
      </div>
    </div>
  );
}

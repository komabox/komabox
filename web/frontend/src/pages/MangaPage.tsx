import { useCallback, useEffect, useMemo, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ExternalLink, HardDrive, KeyRound, RefreshCw } from "lucide-react";
import { SeriesDetailCard } from "../components/SeriesDetailCard";
import {
  groupReleasesByTorrent,
  TorrentGroupsList,
  TorrentSortSelect,
  type TorrentGroup,
  type TorrentSortBy,
} from "../components/TorrentGroupsList";
import { ApiError, getStoredToken } from "../lib/api";
import type { HealthzResponse, ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

async function fetchPublicAPI<T>(path: string, token: string): Promise<T> {
  const headers = new Headers();
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  const resp = await fetch(path, { headers });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    const msg = typeof data?.error === "string" ? data.error : `Request failed (${resp.status})`;
    throw new ApiError(msg, resp.status);
  }
  return data as T;
}

export function MangaPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const [searchParams] = useSearchParams();

  const urlToken = searchParams.get("token")?.trim() || "";
  const highlightedRelease = searchParams.get("release")?.trim() || "";

  const [manualToken, setManualToken] = useState("");
  const [tokenDraft, setTokenDraft] = useState("");
  const activeToken = manualToken || urlToken || getStoredToken();

  const [nyaaBaseUrl, setNyaaBaseUrl] = useState("https://nyaa.si");
  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [authNeeded, setAuthNeeded] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [categoryFilter, setCategoryFilter] = useState("");
  const [availabilityFilter, setAvailabilityFilter] = useState("");
  const [sortBy, setSortBy] = useState<TorrentSortBy>("published");

  useEffect(() => {
    fetch("/healthz")
      .then((r) => (r.ok ? r.json() : null))
      .then((h: HealthzResponse | null) => {
        if (h?.nyaaUrl) {
          setNyaaBaseUrl(h.nyaaUrl.replace(/\/+$/, ""));
        }
      })
      .catch(() => {
        // Default to https://nyaa.si when /healthz is unreachable.
      });
  }, []);

  const loadSeries = useCallback(
    async (silent: boolean) => {
      if (!silent) {
        setLoading(true);
      } else {
        setRefreshing(true);
      }
      setError(null);

      try {
        const encId = encodeURIComponent(decodedId);
        const [seriesRes, relRes] = await Promise.all([
          fetchPublicAPI<SeriesDetail>(`/api/v1/manga/${encId}`, activeToken),
          fetchPublicAPI<ReleasesResponse>(`/api/v1/manga/${encId}/releases?uncached=p2p`, activeToken),
        ]);
        setDetail(seriesRes);
        setReleases(relRes.releases || []);
        setAuthNeeded(false);
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          setAuthNeeded(true);
          setError("API token required to view this series.");
        } else {
          setError(err instanceof Error ? err.message : "Failed to load manga details.");
        }
      } finally {
        setLoading(false);
        setRefreshing(false);
      }
    },
    [decodedId, activeToken],
  );

  useEffect(() => {
    void loadSeries(false);
  }, [loadSeries]);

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
        void loadSeries(true);
      }
    }, 3000);
    return () => window.clearInterval(id);
  }, [hasDownloading, loadSeries]);

  const torrentGroups = useMemo(
    () => groupReleasesByTorrent(releases, { highlightedRelease, sortBy }),
    [releases, highlightedRelease, sortBy],
  );

  const filteredGroups = useMemo(() => {
    return torrentGroups
      .filter((g) => !categoryFilter || g.category === categoryFilter)
      .map((g) => {
        if (!availabilityFilter) return g;
        const matchingItems = g.items.filter((item) => item.availability === availabilityFilter);
        if (matchingItems.length === 0 && g.availability !== availabilityFilter) {
          return null;
        }
        return {
          ...g,
          items: matchingItems.length > 0 ? matchingItems : g.items,
        };
      })
      .filter((g): g is TorrentGroup => g !== null);
  }, [torrentGroups, categoryFilter, availabilityFilter]);

  return (
    <div className="min-h-screen bg-slate-950 text-slate-100">
      <header className="border-b border-slate-800/80 bg-slate-900/70 backdrop-blur">
        <div className="mx-auto flex max-w-5xl items-center justify-between gap-3 px-4 py-3">
          <div className="flex items-center gap-2.5">
            <span className="inline-flex h-7 w-7 items-center justify-center rounded-lg bg-indigo-600 text-xs font-bold text-white">
              K
            </span>
            <div>
              <div className="text-sm font-semibold text-slate-100">Komabox</div>
              <div className="text-[11px] text-slate-400">Series &amp; Torrent Details</div>
            </div>
          </div>
          {detail && (
            <button
              type="button"
              onClick={() => void loadSeries(true)}
              disabled={refreshing}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500 disabled:opacity-60"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? "animate-spin" : ""}`} />
              Refresh
            </button>
          )}
        </div>
      </header>

      <main className="mx-auto max-w-5xl space-y-6 px-4 py-6">
        {authNeeded && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setManualToken(tokenDraft.trim());
            }}
            className="rounded-xl border border-amber-500/40 bg-amber-950/20 p-4 space-y-3"
          >
            <div className="flex items-center gap-2 text-sm font-semibold text-amber-200">
              <KeyRound className="h-4 w-4" />
              API Token Required
            </div>
            <p className="text-xs text-amber-200/80">
              This Komabox server requires an API token. Enter your token to load manga and torrent details.
            </p>
            <div className="flex flex-wrap gap-2">
              <input
                type="password"
                value={tokenDraft}
                onChange={(e) => setTokenDraft(e.target.value)}
                placeholder="Enter KOMABOX_API_TOKEN"
                className="min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100 outline-none focus:border-indigo-500"
              />
              <button
                type="submit"
                className="rounded-lg bg-indigo-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-indigo-500"
              >
                Unlock
              </button>
            </div>
          </form>
        )}

        {error && !authNeeded ? (
          <div className="rounded-xl border border-red-500/30 bg-red-950/30 p-5 text-sm text-red-200">
            {error}
          </div>
        ) : !authNeeded ? (
          <>
            <SeriesDetailCard
              detail={detail}
              loading={loading}
              extraBadges={
                <span className="rounded-full bg-slate-800 px-2.5 py-0.5 text-xs text-slate-300">
                  {torrentGroups.length} {torrentGroups.length === 1 ? "torrent" : "torrents"}
                </span>
              }
              headerAction={
                detail?.anilistId && detail.anilistId > 0 ? (
                  <a
                    href={`https://anilist.co/manga/${detail.anilistId}`}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1.5 rounded-lg border border-indigo-500/40 bg-indigo-500/15 px-3 py-1.5 text-xs font-medium text-indigo-200 hover:bg-indigo-500/25"
                  >
                    <ExternalLink className="h-3.5 w-3.5" />
                    AniList
                  </a>
                ) : null
              }
            />

            {detail && (
              <section className="rounded-xl border border-slate-800 bg-slate-900/80 p-4 sm:p-5 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex items-center gap-2">
                    <HardDrive className="h-4 w-4 text-indigo-400" />
                    <h2 className="text-sm font-semibold text-slate-100">
                      Related Torrents ({filteredGroups.length})
                    </h2>
                    {hasDownloading && (
                      <span className="inline-flex items-center gap-1 rounded-full bg-sky-500/15 px-2 py-0.5 text-[11px] text-sky-300">
                        <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-sky-400" />
                        Live progress
                      </span>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <TorrentSortSelect value={sortBy} onChange={setSortBy} />

                    <select
                      value={categoryFilter}
                      onChange={(e) => setCategoryFilter(e.target.value)}
                      aria-label="Filter by category"
                      className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
                    >
                      <option value="">Category: All</option>
                      <option value="3_1">English</option>
                      <option value="3_0">All Literature</option>
                      <option value="3_2">Non-English</option>
                      <option value="3_3">Raw</option>
                    </select>

                    <select
                      value={availabilityFilter}
                      onChange={(e) => setAvailabilityFilter(e.target.value)}
                      aria-label="Filter by availability"
                      className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
                    >
                      <option value="">Availability: All</option>
                      <option value="local">Local</option>
                      <option value="debrid_cached">Debrid Cached</option>
                      <option value="downloading">Downloading</option>
                      <option value="p2p_seeded">P2P Seeded</option>
                      <option value="uncached">Uncached</option>
                    </select>
                  </div>
                </div>

                <TorrentGroupsList
                  groups={filteredGroups}
                  highlightedRelease={highlightedRelease}
                  nyaaBaseUrl={nyaaBaseUrl}
                  showTorrentActions
                  emptyMessage="No torrents match the selected filters."
                />
              </section>
            )}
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

  const urlToken = searchParams.get("token")?.trim() || "";
  const [manualToken, setManualToken] = useState("");
  const [tokenDraft, setTokenDraft] = useState("");
  const activeToken = manualToken || urlToken || getStoredToken();
  const [authNeeded, setAuthNeeded] = useState(false);
  const [error, setError] = useState<string | null>(null);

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
        if (activeToken) qs.set("token", activeToken);
        navigate(`/manga/${encodeURIComponent(res.seriesId)}?${qs.toString()}`, { replace: true });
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
    <div className="flex min-h-screen items-center justify-center bg-slate-950 p-4 text-slate-100">
      <div className="w-full max-w-md rounded-xl border border-slate-800 bg-slate-900/80 p-5 space-y-3">
        {authNeeded ? (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setManualToken(tokenDraft.trim());
            }}
            className="space-y-3"
          >
            <div className="flex items-center gap-2 text-sm font-semibold text-amber-200">
              <KeyRound className="h-4 w-4" />
              API Token Required
            </div>
            <p className="text-xs text-slate-400">
              Enter your Komabox API token to locate this chapter&apos;s series.
            </p>
            <div className="flex gap-2">
              <input
                type="password"
                value={tokenDraft}
                onChange={(e) => setTokenDraft(e.target.value)}
                placeholder="Enter KOMABOX_API_TOKEN"
                className="min-w-0 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm text-slate-100 outline-none focus:border-indigo-500"
              />
              <button
                type="submit"
                className="rounded-lg bg-indigo-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-indigo-500"
              >
                Unlock
              </button>
            </div>
          </form>
        ) : error ? (
          <div className="text-sm text-red-300">{error}</div>
        ) : (
          <div className="text-sm text-slate-400">Redirecting to manga torrent details...</div>
        )}
      </div>
    </div>
  );
}

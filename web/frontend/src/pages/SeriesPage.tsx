import { useCallback, useEffect, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { ArrowLeft, BookOpen, Link2, RefreshCw, Terminal } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import {
  availabilityBadgeTone,
  cleanDescription,
  fmtBytes,
  fmtCategory,
  fmtDate,
} from "../lib/format";
import type { ReleaseItem, ReleasesResponse, SeriesDetail } from "../types/api";

export function SeriesPage() {
  const { seriesId = "" } = useParams();
  const decodedId = decodeURIComponent(seriesId);
  const navigate = useNavigate();
  const { overview, notify } = useApp();
  const [searchParams, setSearchParams] = useSearchParams();

  const uncached = searchParams.get("uncached") || "";
  const category = searchParams.get("category") || "";

  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);

  const releasesEndpoint = useMemo(() => {
    const qs = new URLSearchParams();
    if (uncached) qs.set("uncached", uncached);
    if (category) qs.set("category", category);
    const s = qs.toString();
    return `/api/v1/manga/${encodeURIComponent(decodedId)}/releases${s ? `?${s}` : ""}`;
  }, [decodedId, uncached, category]);

  useEffect(() => {
    let cancelled = false;
    setLoadingDetail(true);
    apiJSON<SeriesDetail>(`/api/v1/manga/${encodeURIComponent(decodedId)}`)
      .then((res) => {
        if (!cancelled) setDetail(res);
      })
      .catch((err) => {
        if (!cancelled) {
          notify(err instanceof Error ? err.message : "Failed to load series", "error");
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingDetail(false);
      });
    return () => {
      cancelled = true;
    };
  }, [decodedId, notify]);

  const fetchReleases = useCallback(
    async (silent: boolean) => {
      if (!silent) setLoadingReleases(true);
      try {
        const res = await apiJSON<ReleasesResponse>(releasesEndpoint);
        setReleases(res.releases || []);
      } catch (err) {
        if (!silent) {
          notify(err instanceof Error ? err.message : "Failed to load releases", "error");
        }
      } finally {
        setLoadingReleases(false);
      }
    },
    [releasesEndpoint, notify],
  );

  useEffect(() => {
    void fetchReleases(false);
  }, [fetchReleases]);

  // Auto-refresh releases when any release is actively downloading.
  const hasDownloading = useMemo(
    () => releases.some((r) => r.availability === "downloading"),
    [releases],
  );

  const torrentGroups = useMemo(() => {
    const groups: Array<{
      infoHash: string;
      nyaaId: number;
      torrentTitle: string;
      category: string;
      seeders: number;
      leechers: number;
      completed: number;
      publishedAt: number;
      totalSize: number;
      storageTier: string;
      releases: ReleaseItem[];
    }> = [];
    const byHash = new Map<string, number>();
    for (const r of releases) {
      const key = r.infoHash || r.releaseToken;
      let idx = byHash.get(key);
      if (idx === undefined) {
        idx = groups.length;
        byHash.set(key, idx);
        groups.push({
          infoHash: r.infoHash,
          nyaaId: r.nyaaId,
          torrentTitle: r.torrentTitle || r.title,
          category: r.category,
          seeders: r.seeders,
          leechers: r.leechers,
          completed: r.completed,
          publishedAt: r.publishedAt,
          totalSize: 0,
          storageTier: r.storageTier || "",
          releases: [],
        });
      }
      const g = groups[idx];
      g.totalSize += r.size || 0;
      if (!g.storageTier && r.storageTier) g.storageTier = r.storageTier;
      g.releases.push(r);
    }
    return groups;
  }, [releases]);

  useEffect(() => {
    if (!hasDownloading) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void fetchReleases(true);
      }
    }, 3000);
    return () => window.clearInterval(id);
  }, [hasDownloading, fetchReleases]);

  const updateFilter = (key: string, val: string) => {
    const next = new URLSearchParams(searchParams);
    if (val) next.set(key, val);
    else next.delete(key);
    setSearchParams(next);
  };

  const desc = cleanDescription(detail?.description);

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          onClick={() => navigate(-1)}
          className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
        >
          <ArrowLeft className="h-3.5 w-3.5" />
          Back
        </button>

        {overview && (
          <div className="flex flex-wrap gap-2">
            {detail && (
              <Link
                to={`/mappings?${new URLSearchParams({
                  norm: detail.normalizedKey || "",
                  anilistId: detail.anilistId ? String(detail.anilistId) : "",
                  cover: detail.coverUrl || "",
                }).toString()}`}
                className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
              >
                <Link2 className="h-3.5 w-3.5" />
                Override Mapping
              </Link>
            )}
            <Link
              to={`/explorer?${new URLSearchParams({ endpoint: "manga", seriesId: decodedId }).toString()}`}
              className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
            >
              <Terminal className="h-3.5 w-3.5" />
              Series JSON
            </Link>
          </div>
        )}
      </div>

      {/* Series Detail Card */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4">
        {loadingDetail ? (
          <div className="text-sm text-slate-400">Loading series metadata...</div>
        ) : !detail ? (
          <div className="text-sm text-red-300">Series metadata could not be loaded.</div>
        ) : (
          <div className="flex flex-col gap-5 sm:flex-row">
            <div className="w-36 shrink-0 overflow-hidden rounded-lg border border-slate-800 bg-slate-950 aspect-[2/3]">
              {detail.coverUrl ? (
                <img src={detail.coverUrl} alt={detail.title} className="h-full w-full object-cover" />
              ) : (
                <div className="flex h-full items-center justify-center p-3 text-center text-xs text-slate-500">
                  No Cover
                </div>
              )}
            </div>

            <div className="min-w-0 flex-1 space-y-2.5">
              <h2 className="text-xl font-bold text-slate-100">{detail.title}</h2>
              {detail.altTitles && detail.altTitles.length > 0 && (
                <p className="text-xs text-slate-400">Alt: {detail.altTitles.join(" / ")}</p>
              )}

              <div className="flex flex-wrap gap-1.5">
                <span className="rounded-full bg-indigo-500/20 px-2.5 py-0.5 text-xs text-indigo-300">
                  {detail.id}
                </span>
                <span
                  className={`rounded-full px-2.5 py-0.5 text-xs ${
                    detail.matched
                      ? "bg-emerald-500/20 text-emerald-300"
                      : "bg-amber-500/20 text-amber-300"
                  }`}
                >
                  {detail.matched ? "AniList Matched" : "Nyaa Fallback"}
                </span>
                {detail.manualOverride && (
                  <span className="rounded-full bg-sky-500/20 px-2.5 py-0.5 text-xs text-sky-300">
                    Manual Override
                  </span>
                )}
                {detail.status && (
                  <span className="rounded-full bg-slate-800 px-2.5 py-0.5 text-xs text-slate-300">
                    {detail.status}
                  </span>
                )}
                {detail.normalizedKey && (
                  <span className="rounded-full bg-slate-800 px-2.5 py-0.5 text-xs text-slate-400">
                    key: {detail.normalizedKey}
                  </span>
                )}
              </div>

              {detail.genres && detail.genres.length > 0 && (
                <div className="flex flex-wrap gap-1.5">
                  {detail.genres.map((g) => (
                    <span
                      key={g}
                      className="rounded-md border border-slate-800 bg-slate-950 px-2 py-0.5 text-xs text-slate-300"
                    >
                      {g}
                    </span>
                  ))}
                </div>
              )}

              {desc ? (
                <p className="max-h-44 overflow-y-auto whitespace-pre-line text-sm leading-relaxed text-slate-300">
                  {desc}
                </p>
              ) : (
                <p className="text-xs text-slate-500">No description available.</p>
              )}
            </div>
          </div>
        )}
      </div>

      {/* Related Torrents & Releases Card */}
      <div className="rounded-xl border border-slate-800 bg-slate-900/80 p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <h3 className="text-sm font-semibold text-slate-100">
              Related Torrents ({torrentGroups.length}) · Releases ({releases.length})
            </h3>
            {hasDownloading && (
              <span className="inline-flex items-center gap-1 rounded-full bg-sky-500/15 px-2 py-0.5 text-[11px] text-sky-300">
                <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-sky-400" />
                Live progress
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <select
              value={uncached}
              onChange={(e) => updateFilter("uncached", e.target.value)}
              className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
            >
              <option value="">Policy: Server Default</option>
              <option value="p2p">Policy: P2P Fallback</option>
              <option value="debrid">Policy: Debrid-Only</option>
              <option value="hide">Policy: Hide Uncached</option>
            </select>
            <select
              value={category}
              onChange={(e) => updateFilter("category", e.target.value)}
              className="rounded-md border border-slate-700 bg-slate-950 px-2.5 py-1 text-xs text-slate-200 outline-none"
            >
              <option value="">Category: All</option>
              <option value="3_1">English</option>
              <option value="3_0">All Literature</option>
              <option value="3_2">Non-English</option>
              <option value="3_3">Raw</option>
            </select>
            <button
              type="button"
              onClick={() => void fetchReleases(false)}
              className="inline-flex items-center gap-1 rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
            >
              <RefreshCw className={`h-3 w-3 ${loadingReleases ? "animate-spin" : ""}`} />
              Reload
            </button>
            {overview && (
              <Link
                to={`/explorer?${new URLSearchParams({
                  endpoint: "releases",
                  seriesId: decodedId,
                  uncached,
                  category,
                }).toString()}`}
                className="rounded-md border border-slate-700 bg-slate-800 px-2.5 py-1 text-xs text-slate-200 hover:border-slate-500"
              >
                JSON
              </Link>
            )}
          </div>
        </div>

        {loadingReleases && releases.length === 0 ? (
          <div className="text-sm text-slate-400">Expanding releases...</div>
        ) : torrentGroups.length === 0 ? (
          <div className="rounded-lg border border-dashed border-slate-800 p-6 text-center text-sm text-slate-400">
            No releases match the current filter/policy.
          </div>
        ) : (
          <div className={`space-y-4 transition-opacity ${loadingReleases ? "pointer-events-none opacity-60" : ""}`}>
            {torrentGroups.map((tg) => (
              <div
                key={tg.infoHash || tg.torrentTitle}
                className="rounded-lg border border-slate-800 bg-slate-950/70 p-3.5 space-y-3"
              >
                <div className="border-b border-slate-800/80 pb-2.5">
                  <div className="break-words text-sm font-semibold text-slate-100">
                    {tg.torrentTitle}
                  </div>
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-[11px] text-slate-400">
                    {tg.infoHash && (
                      <span className="rounded bg-slate-900 px-1.5 py-0.5 font-mono text-slate-300">
                        hash: {tg.infoHash}
                      </span>
                    )}
                    {tg.nyaaId > 0 && (
                      <span className="rounded bg-slate-900 px-1.5 py-0.5 text-slate-300">
                        Nyaa #{tg.nyaaId}
                      </span>
                    )}
                    {tg.category && (
                      <span className="rounded-full bg-slate-800 px-2 py-0.5 text-slate-300">
                        {fmtCategory(tg.category)}
                      </span>
                    )}
                    {tg.storageTier && (
                      <span
                        className={`rounded-full px-2 py-0.5 ${
                          tg.storageTier === "permanent"
                            ? "bg-emerald-500/20 text-emerald-300"
                            : "bg-amber-500/20 text-amber-300"
                        }`}
                      >
                        {tg.storageTier}
                      </span>
                    )}
                  </div>
                  <div className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1 text-xs text-slate-400">
                    <span>{tg.releases.length} {tg.releases.length === 1 ? "file" : "files"}</span>
                    <span>{fmtBytes(tg.totalSize)}</span>
                    <span className="text-emerald-300">Seeds {tg.seeders}</span>
                    <span className="text-sky-300">Leech {tg.leechers}</span>
                    <span>Done {tg.completed}</span>
                    <span>{fmtDate(tg.publishedAt)}</span>
                  </div>
                </div>

                <div className="space-y-2">
                  {tg.releases.map((r) => {
                    const pct =
                      r.downloadProgress && r.downloadProgress > 0
                        ? Math.round(r.downloadProgress * 100)
                        : null;
                    const hasVol = Boolean(r.volume) || r.volumeNumber > 0;
                    const hasCh = Boolean(r.chapter) || r.chapterNumber >= 0;
                    const readerQS = uncached ? `?uncached=${encodeURIComponent(uncached)}` : "";

                    return (
                      <div
                        key={r.releaseToken}
                        className="rounded-md border border-slate-800/80 bg-slate-900/60 p-2.5"
                      >
                        <div className="flex flex-wrap items-start justify-between gap-2.5">
                          <div className="min-w-0 flex-1">
                            <div className="break-words text-sm font-medium text-slate-100">
                              {r.title}
                            </div>
                            <div className="mt-1 flex flex-wrap gap-1.5">
                              <span
                                className={`rounded-full border px-2 py-0.5 text-[11px] font-medium ${availabilityBadgeTone(r.availability)}`}
                              >
                                {r.availability}
                                {pct !== null ? ` (${pct}%)` : ""}
                              </span>
                              {r.edition && (
                                <span className="rounded-full bg-purple-500/20 px-2 py-0.5 text-[11px] text-purple-300">
                                  {r.edition}
                                </span>
                              )}
                              {r.group && (
                                <span className="rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-300">
                                  {r.group}
                                </span>
                              )}
                              {hasVol && (
                                <span className="rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-300">
                                  Vol. {r.volume || r.volumeNumber}
                                </span>
                              )}
                              {hasCh && (
                                <span className="rounded-full bg-slate-800 px-2 py-0.5 text-[11px] text-slate-300">
                                  Ch. {r.chapter || r.chapterNumber}
                                </span>
                              )}
                              {r.format && (
                                <span className="rounded-full bg-slate-800 px-2 py-0.5 text-[11px] uppercase text-slate-300">
                                  {r.format}
                                </span>
                              )}
                            </div>
                            <div className="mt-1 text-xs text-slate-400">
                              {fmtBytes(r.size)}
                              {r.filePath ? ` • ${r.filePath}` : ""}
                            </div>
                          </div>

                          <div className="flex flex-wrap gap-2">
                            <Link
                              to={`/reader/${encodeURIComponent(r.releaseToken)}${readerQS}`}
                              className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-indigo-500"
                            >
                              <BookOpen className="h-3.5 w-3.5" />
                              Read / Stream
                            </Link>
                            {overview && (
                              <Link
                                to={`/explorer?${new URLSearchParams({
                                  endpoint: "pages",
                                  releaseToken: r.releaseToken,
                                  uncached,
                                }).toString()}`}
                                className="inline-flex items-center gap-1 rounded-lg border border-slate-700 bg-slate-800 px-2.5 py-1.5 text-xs text-slate-200 hover:border-slate-500"
                              >
                                Pages JSON
                              </Link>
                            )}
                          </div>
                        </div>

                        {r.availability === "downloading" && pct !== null && (
                          <div className="mt-2 h-1.5 w-full overflow-hidden rounded-full bg-slate-800">
                            <div className="h-full bg-sky-500 transition-all" style={{ width: `${pct}%` }} />
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

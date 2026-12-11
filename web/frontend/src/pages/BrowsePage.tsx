// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useMemo, useState } from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import { ChevronLeft, ChevronRight, Search, Terminal } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, fetchHealthz, peekCachedJSON } from "../lib/api";
import { ANILIST_LOGO_URL, fmtCatalogSource, fmtCategory, fmtDate } from "../lib/format";
import type { BrowseResult, HealthzResponse } from "../types/api";

export function BrowsePage() {
  const { notify } = useApp();
  const location = useLocation();
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const currentRoute = `${location.pathname}${location.search}`;

  const q = searchParams.get("q") || "";
  const category = searchParams.get("category") || "";
  const sort = searchParams.get("sort") || "";
  const page = Math.max(1, Number(searchParams.get("page") || "1") || 1);
  const nocache = searchParams.get("nocache") === "1";

  const [queryInput, setQueryInput] = useState(q);
  const [directId, setDirectId] = useState("");
  const [result, setResult] = useState<BrowseResult | null>(null);
  const [healthz, setHealthz] = useState<HealthzResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    setQueryInput(q);
  }, [q]);

  useEffect(() => {
    let cancelled = false;
    void fetchHealthz().then((h) => {
      if (!cancelled && h) setHealthz(h);
    });
    return () => {
      cancelled = true;
    };
  }, []);

  const defaultCategoryLabel = healthz?.defaultCategory
    ? fmtCategory(healthz.defaultCategory)
    : "";
  const defaultSortLabel =
    healthz?.defaultSort === "id"
      ? "Latest"
      : healthz?.defaultSort === "leechers"
        ? "Leechers"
        : healthz?.defaultSort === "downloads"
          ? "Completed"
          : healthz?.defaultSort === "seeders"
            ? "Seeders"
            : "";

  const apiEndpoint = useMemo(() => {
    const params = new URLSearchParams({ page: String(page) });
    if (category) params.set("category", category);
    if (sort) params.set("sort", sort);
    if (q.trim()) params.set("q", q.trim());
    if (nocache) params.set("nocache", "1");
    return q.trim()
      ? `/api/v1/search?${params.toString()}`
      : `/api/v1/browse?${params.toString()}`;
  }, [q, category, sort, page, nocache]);

  useEffect(() => {
    let cancelled = false;
    const cached = !nocache ? peekCachedJSON<BrowseResult>(apiEndpoint) : undefined;
    if (cached) {
      setResult(cached);
      setLoading(false);
    } else {
      setLoading(true);
    }
    setError(null);

    apiJSON<BrowseResult>(apiEndpoint, {
      cacheTtlMs: nocache ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
      bypassCache: nocache,
    })
      .then((res) => {
        if (!cancelled) setResult(res);
      })
      .catch((err) => {
        const msg = err instanceof Error ? err.message : "Failed to load catalog";
        if (!cancelled && !cached) {
          setError(msg);
          notify(msg, "error");
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [apiEndpoint, nocache, notify]);

  const updateParams = (patch: Record<string, string>, scrollTop = false) => {
    const next = new URLSearchParams(searchParams);
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    setSearchParams(next);
    if (scrollTop) {
      window.scrollTo({ top: 0, behavior: "smooth" });
    }
  };

  const explorerLink = `/admin/explorer?${new URLSearchParams({
    endpoint: q.trim() ? "search" : "browse",
    q: q.trim(),
    category,
    sort,
    page: String(page),
    ...(nocache ? { nocache: "1" } : {}),
  }).toString()}`;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Browse &amp; Search</h2>
          <p className="text-xs text-neutral-400">
            Grouped manga catalog with AniList metadata enrichment
          </p>
        </div>
        <Link
          to={explorerLink}
          className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
        >
          <Terminal className="h-3.5 w-3.5" />
          Inspect in API Explorer
        </Link>
      </div>

      {/* Search & Filters Card */}
      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            updateParams({ q: queryInput.trim(), page: "1" });
          }}
          className="flex flex-wrap gap-2"
        >
          <div className="relative min-w-[220px] flex-1">
            <Search className="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-neutral-500" />
            <input
              type="search"
              value={queryInput}
              onChange={(e) => setQueryInput(e.target.value)}
              placeholder="Search manga title or release group (empty to browse)..."
              className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
            />
          </div>
          <label className="inline-flex items-center gap-2 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm focus-within:border-brand-500">
            <span className="text-xs text-neutral-400">Category</span>
            <select
              value={category}
              onChange={(e) => updateParams({ category: e.target.value, page: "1" })}
              aria-label="Category"
              className="bg-transparent text-neutral-100 outline-none"
            >
              <option value="" className="bg-neutral-900 text-neutral-100">
                {defaultCategoryLabel ? `Default (${defaultCategoryLabel})` : "Default"}
              </option>
              <option value="3_1" className="bg-neutral-900 text-neutral-100">
                English Literature
              </option>
              <option value="3_0" className="bg-neutral-900 text-neutral-100">
                All Literature
              </option>
              <option value="3_2" className="bg-neutral-900 text-neutral-100">
                Non-English Literature
              </option>
              <option value="3_3" className="bg-neutral-900 text-neutral-100">
                Raw Literature
              </option>
            </select>
          </label>
          <label className="inline-flex items-center gap-2 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm focus-within:border-brand-500">
            <span className="text-xs text-neutral-400">Sort</span>
            <select
              value={sort}
              onChange={(e) => updateParams({ sort: e.target.value, page: "1" })}
              aria-label="Sort"
              className="bg-transparent text-neutral-100 outline-none"
            >
              <option value="" className="bg-neutral-900 text-neutral-100">
                {defaultSortLabel ? `Default (${defaultSortLabel})` : "Default"}
              </option>
              <option value="seeders" className="bg-neutral-900 text-neutral-100">
                Seeders
              </option>
              <option value="id" className="bg-neutral-900 text-neutral-100">
                Latest
              </option>
              <option value="recent" className="bg-neutral-900 text-neutral-100">
                Recently Added
              </option>
              <option value="leechers" className="bg-neutral-900 text-neutral-100">
                Leechers
              </option>
              <option value="downloads" className="bg-neutral-900 text-neutral-100">
                Downloads
              </option>
            </select>
          </label>
          <button
            type="submit"
            className="rounded-lg bg-brand-600 px-4 py-2 text-sm font-medium text-white hover:bg-brand-500"
          >
            Search
          </button>
          <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-xs text-neutral-300">
            <input
              type="checkbox"
              checked={nocache}
              onChange={(e) => updateParams({ nocache: e.target.checked ? "1" : "", page: "1" })}
              className="rounded border-neutral-600 bg-neutral-900 text-brand-500"
            />
            Bypass cache
          </label>
        </form>

        <p className="mt-2 text-[11px] text-neutral-400">
          Search queries indexer torrent titles directly — use romaji, Japanese, or foreign keywords for Raw / Non-English releases, or leave empty to browse by category.
        </p>

        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (directId.trim()) {
              navigate(`/admin/series/${encodeURIComponent(directId.trim())}`, {
                state: { from: currentRoute },
              });
            }
          }}
          className="mt-2.5 flex flex-wrap gap-2"
        >
          <input
            type="text"
            value={directId}
            onChange={(e) => setDirectId(e.target.value)}
            placeholder="Or open seriesId directly (e.g. al:12345 or nyaa:sample-series)"
            className="min-w-[220px] flex-1 rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-1.5 text-xs text-neutral-200 outline-none focus:border-brand-500"
          />
          <button
            type="submit"
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
          >
            Open Series
          </button>
        </form>

        <div className="mt-3 flex flex-wrap items-center justify-between gap-2 border-t border-neutral-800 pt-3">
          <div className="flex flex-wrap items-center gap-2 text-xs">
            <span className="rounded-full bg-brand-500/20 px-2.5 py-0.5 font-mono text-brand-300">
              GET {apiEndpoint}
            </span>
            {result && (
              <>
                <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-neutral-300">
                  Source: {fmtCatalogSource(result.source) || "-"}
                </span>
                <span className="text-neutral-400">{result.items.length} series</span>
              </>
            )}
          </div>

          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={page <= 1 || loading}
              onClick={() => updateParams({ page: String(page - 1) }, true)}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              Prev
            </button>
            <span className="text-xs text-neutral-400">Page {page}</span>
            <button
              type="button"
              disabled={!result?.hasNextPage || loading}
              onClick={() => updateParams({ page: String(page + 1) }, true)}
              className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
            >
              Next
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      </div>

      {/* Series Grid */}
      {loading && !result ? (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5">
          {Array.from({ length: 10 }).map((_, i) => (
            <div
              key={i}
              className="aspect-[2/3] animate-pulse rounded-xl border border-neutral-800 bg-neutral-900/60"
            />
          ))}
        </div>
      ) : error && !result ? (
        <div className="rounded-xl border border-red-500/40 bg-red-950/30 p-4 text-sm text-red-200">
          {error}
        </div>
      ) : !result || result.items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-neutral-800 p-8 text-center text-sm text-neutral-400">
          No series found for this query and filter.
        </div>
      ) : (
        <>
          <div
            className={`grid grid-cols-2 gap-3 transition-opacity duration-150 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 ${
              loading ? "pointer-events-none opacity-60" : "opacity-100"
            }`}
          >
            {result.items.map((item) => (
              <Link
                key={item.id}
                to={`/admin/series/${encodeURIComponent(item.id)}`}
                state={{ from: currentRoute }}
                className="group flex flex-col overflow-hidden rounded-xl border border-neutral-800 bg-neutral-900/80 transition hover:-translate-y-0.5 hover:border-brand-500/60"
              >
                <div className="relative aspect-[2/3] w-full overflow-hidden bg-neutral-950">
                  {item.coverUrl ? (
                    <img
                      src={item.coverUrl}
                      alt={item.title}
                      loading="lazy"
                      className="h-full w-full object-cover transition duration-200 group-hover:scale-[1.03]"
                      onError={(e) => {
                        (e.currentTarget as HTMLImageElement).style.display = "none";
                      }}
                    />
                  ) : (
                    <div className="flex h-full items-center justify-center p-3 text-center text-xs text-neutral-500">
                      No Cover
                    </div>
                  )}
                  <span
                    className={`absolute left-2 top-2 inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-medium backdrop-blur ${
                      item.matched
                        ? "bg-[#152232]/90 text-sky-300 ring-1 ring-[#02A9FF]/40"
                        : "bg-amber-950/80 text-amber-300 ring-1 ring-amber-500/40"
                    }`}
                  >
                    {item.matched && item.id.startsWith("al:") ? (
                      <>
                        <img src={ANILIST_LOGO_URL} alt="AniList" className="h-3 w-3" />
                        {item.id.slice(3)}
                      </>
                    ) : item.matched ? (
                      item.id
                    ) : (
                      "Indexer Fallback"
                    )}
                  </span>
                </div>

                <div className="flex flex-1 flex-col gap-1.5 p-2.5">
                  <div className="line-clamp-2 text-xs font-semibold leading-snug text-neutral-100">
                    {item.title}
                  </div>
                  {item.genres && item.genres.length > 0 && (
                    <div className="flex flex-wrap gap-1">
                      {item.genres.slice(0, 2).map((g) => (
                        <span
                          key={g}
                          className="rounded bg-neutral-800 px-1.5 py-0.5 text-[10px] text-neutral-300"
                        >
                          {g}
                        </span>
                      ))}
                    </div>
                  )}
                  <div className="mt-auto pt-1 text-[11px] text-neutral-400">
                    {item.releaseCount} rel • {item.maxSeeders} seeds • {fmtDate(item.latestAt)}
                  </div>
                </div>
              </Link>
            ))}
          </div>

          <div className="flex items-center justify-center gap-3 pt-2">
            <button
              type="button"
              disabled={page <= 1 || loading}
              onClick={() => updateParams({ page: String(page - 1) }, true)}
              className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              Prev Page
            </button>
            <span className="text-xs text-neutral-400">Page {page}</span>
            <button
              type="button"
              disabled={!result.hasNextPage || loading}
              onClick={() => updateParams({ page: String(page + 1) }, true)}
              className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-40"
            >
              Next Page
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </>
      )}
    </div>
  );
}

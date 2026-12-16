// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS, peekCachedJSON } from "./api.ts";
import type { BrowseResult } from "../types/api";

export interface CatalogQueryValues {
  q: string;
  category: string;
  sort: string;
  page: number;
  nocache: boolean;
}

export function parseCatalogQuery(searchParams: URLSearchParams): CatalogQueryValues {
  const page = Math.max(1, Number(searchParams.get("page") || "1") || 1);
  return {
    q: searchParams.get("q") || "",
    category: searchParams.get("category") || "",
    sort: searchParams.get("sort") || "",
    page,
    nocache: searchParams.get("nocache") === "1",
  };
}

export function buildCatalogEndpoint(values: {
  q?: string;
  category?: string;
  sort?: string;
  page?: number;
  nocache?: boolean;
}): string {
  const page = Math.max(1, Math.floor(Number(values.page || 1) || 1));
  const params = new URLSearchParams({ page: String(page) });
  const category = (values.category || "").trim();
  const sort = (values.sort || "").trim();
  const q = (values.q || "").trim();
  if (category) params.set("category", category);
  if (sort) params.set("sort", sort);
  if (q) params.set("q", q);
  if (values.nocache) params.set("nocache", "1");
  return `${q ? "/api/v1/search" : "/api/v1/browse"}?${params.toString()}`;
}

export function catalogDefaultSortLabel(raw?: string): string {
  switch (raw) {
    case "id":
      return "Latest";
    case "leechers":
      return "Leechers";
    case "downloads":
      return "Downloads";
    case "seeders":
      return "Seeders";
    default:
      return "";
  }
}

export interface CatalogResultOptions {
  accessTokenOnly?: boolean;
  enabled?: boolean;
  cacheTtlMs?: number;
  bypassCache?: boolean;
  peekCache?: boolean;
  onError?: (message: string) => void;
}

export interface CatalogResultState {
  result: BrowseResult | null;
  loading: boolean;
  error: string | null;
  retry: () => void;
}

/** Shared fetch/cache/loading/error/retry loop for catalog result endpoints. */
export function useCatalogResult(
  endpoint: string,
  options: CatalogResultOptions = {},
): CatalogResultState {
  const {
    accessTokenOnly = false,
    enabled = true,
    cacheTtlMs = DEFAULT_PAGE_CACHE_TTL_MS,
    bypassCache = false,
    peekCache = true,
    onError,
  } = options;
  const onErrorRef = useRef(onError);
  useEffect(() => {
    onErrorRef.current = onError;
  }, [onError]);
  const [result, setResult] = useState<BrowseResult | null>(null);
  const [loading, setLoading] = useState(enabled);
  const [error, setError] = useState<string | null>(null);
  const [retryNonce, setRetryNonce] = useState(0);
  const retry = useCallback(() => setRetryNonce((n) => n + 1), []);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      setError(null);
      return;
    }
    let cancelled = false;
    const cached = peekCache && !bypassCache ? peekCachedJSON<BrowseResult>(endpoint) : undefined;
    if (cached) {
      setResult(cached);
      setLoading(false);
    } else {
      setLoading(true);
    }
    setError(null);
    apiJSON<BrowseResult>(endpoint, {
      accessTokenOnly,
      cacheTtlMs: bypassCache ? 0 : cacheTtlMs,
      bypassCache,
    })
      .then((res) => {
        if (!cancelled) setResult(res);
      })
      .catch((err) => {
        const msg = err instanceof Error ? err.message : "Failed to load catalog.";
        if (!cancelled && !cached) {
          setError(msg);
          onErrorRef.current?.(msg);
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [endpoint, accessTokenOnly, enabled, cacheTtlMs, bypassCache, peekCache, retryNonce]);

  return { result, loading, error, retry };
}

export interface CatalogQueryOptions {
  searchParams: URLSearchParams;
  setSearchParams: (next: URLSearchParams, options?: { replace?: boolean }) => void;
  withNocache?: boolean;
  stripToken?: boolean;
  accessTokenOnly?: boolean;
  enabled?: boolean;
  onError?: (message: string) => void;
}

export interface CatalogQueryState {
  values: CatalogQueryValues;
  endpoint: string;
  result: BrowseResult | null;
  loading: boolean;
  error: string | null;
  retry: () => void;
  queryInput: string;
  setQueryInput: (value: string) => void;
  categoryInput: string;
  setCategoryInput: (value: string) => void;
  sortInput: string;
  setSortInput: (value: string) => void;
  nocacheInput: boolean;
  setNocacheInput: (value: boolean) => void;
  updateParams: (patch: Record<string, string>, options?: { scrollTop?: boolean }) => void;
}

export function useCatalogQuery(options: CatalogQueryOptions): CatalogQueryState {
  const {
    searchParams,
    setSearchParams,
    withNocache = false,
    stripToken = false,
    accessTokenOnly = false,
    enabled = true,
    onError,
  } = options;
  const values = useMemo(() => parseCatalogQuery(searchParams), [searchParams]);
  const [queryInput, setQueryInput] = useState(values.q);
  const [categoryInput, setCategoryInput] = useState(values.category);
  const [sortInput, setSortInput] = useState(values.sort);
  const [nocacheInput, setNocacheInput] = useState(values.nocache);

  useEffect(() => {
    setQueryInput(values.q);
  }, [values.q]);
  useEffect(() => {
    setCategoryInput(values.category);
  }, [values.category]);
  useEffect(() => {
    setSortInput(values.sort);
  }, [values.sort]);
  useEffect(() => {
    setNocacheInput(values.nocache);
  }, [values.nocache]);

  const endpoint = useMemo(
    () =>
      buildCatalogEndpoint({
        q: values.q,
        category: values.category,
        sort: values.sort,
        page: values.page,
        nocache: withNocache && values.nocache,
      }),
    [values.q, values.category, values.sort, values.page, values.nocache, withNocache],
  );
  const bypassCache = withNocache && values.nocache;
  const { result, loading, error, retry } = useCatalogResult(endpoint, {
    accessTokenOnly,
    enabled,
    bypassCache,
    onError,
  });

  const updateParams = useCallback(
    (patch: Record<string, string>, updateOptions?: { scrollTop?: boolean }) => {
      const next = new URLSearchParams(searchParams);
      if (stripToken) next.delete("token");
      for (const [key, value] of Object.entries(patch)) {
        if (value) next.set(key, value);
        else next.delete(key);
      }
      setSearchParams(next);
      if (updateOptions?.scrollTop && typeof window !== "undefined") {
        window.scrollTo({ top: 0, behavior: "smooth" });
      }
    },
    [searchParams, setSearchParams, stripToken],
  );

  return {
    values,
    endpoint,
    result,
    loading,
    error,
    retry,
    queryInput,
    setQueryInput,
    categoryInput,
    setCategoryInput,
    sortInput,
    setSortInput,
    nocacheInput,
    setNocacheInput,
    updateParams,
  };
}

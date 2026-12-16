// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DEFAULT_PAGE_CACHE_TTL_MS, peekCachedJSON } from "./api.ts";
import {
  buildSeriesDetailEndpoint,
  buildSeriesReleasesEndpoint,
  clientApi,
} from "./transport.ts";
export { buildSeriesDetailEndpoint, buildSeriesReleasesEndpoint } from "./transport.ts";
import type {
  DiscoverSort,
  ReleaseItem,
  ReleasesResponse,
  SeriesDetail,
} from "../types/api";


export interface UseSeriesDataOptions {
  seriesId: string;
  accessTokenOnly?: boolean;
  view?: "" | "all" | "web";
  uncached?: string;
  category?: string;
  enabled?: boolean;
  peekCache?: boolean;
  onDetailError?: (message: string) => void;
  onReleasesError?: (message: string) => void;
  onDiscoverComplete?: (sort: DiscoverSort, count: number) => void;
  pollIntervalMs?: number;
}

export interface SeriesDataState {
  detail: SeriesDetail | null;
  releases: ReleaseItem[];
  loadingDetail: boolean;
  loadingReleases: boolean;
  discovering: boolean;
  hasDownloading: boolean;
  detailError: string | null;
  releasesError: string | null;
  fetchReleases: (options?: {
    silent?: boolean;
    discoverSort?: DiscoverSort;
    forceRefresh?: boolean;
  }) => Promise<void>;
  reload: () => void;
}

export function useSeriesData(options: UseSeriesDataOptions): SeriesDataState {
  const {
    seriesId,
    accessTokenOnly = false,
    view = "",
    uncached = "",
    category = "",
    enabled = true,
    peekCache = true,
    onDetailError,
    onReleasesError,
    onDiscoverComplete,
    pollIntervalMs = 3000,
  } = options;
  const onDetailErrorRef = useRef(onDetailError);
  const onReleasesErrorRef = useRef(onReleasesError);
  const onDiscoverCompleteRef = useRef(onDiscoverComplete);
  useEffect(() => {
    onDetailErrorRef.current = onDetailError;
    onReleasesErrorRef.current = onReleasesError;
    onDiscoverCompleteRef.current = onDiscoverComplete;
  }, [onDetailError, onReleasesError, onDiscoverComplete]);

  const detailEndpoint = useMemo(() => buildSeriesDetailEndpoint(seriesId), [seriesId]);
  const releasesEndpoint = useMemo(
    () => buildSeriesReleasesEndpoint(seriesId, { view, uncached, category }),
    [seriesId, view, uncached, category],
  );
  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [loadingDetail, setLoadingDetail] = useState(true);
  const [loadingReleases, setLoadingReleases] = useState(true);
  const [discovering, setDiscovering] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [releasesError, setReleasesError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);

  const reload = useCallback(() => setReloadNonce((n) => n + 1), []);

  useEffect(() => {
    if (!enabled) return;
    let cancelled = false;
    const bypass = reloadNonce > 0;
    const cached = peekCache && !bypass ? peekCachedJSON<SeriesDetail>(detailEndpoint) : undefined;
    if (cached) {
      setDetail(cached);
      setLoadingDetail(false);
    } else {
      setLoadingDetail(true);
    }
    setDetailError(null);
    clientApi.getSeries(seriesId, {
      accessTokenOnly,
      cacheTtlMs: bypass ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
      bypassCache: bypass,
    })
      .then((res) => {
        if (!cancelled) setDetail(res);
      })
      .catch((err) => {
        const msg = err instanceof Error ? err.message : "Failed to load series metadata.";
        if (!cancelled && !cached) {
          setDetailError(msg);
          onDetailErrorRef.current?.(msg);
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingDetail(false);
      });
    return () => {
      cancelled = true;
    };
  }, [detailEndpoint, accessTokenOnly, enabled, peekCache, reloadNonce]);

  const fetchReleases = useCallback(
    async (fetchOptions?: {
      silent?: boolean;
      discoverSort?: DiscoverSort;
      forceRefresh?: boolean;
    }) => {
      if (!enabled) return;
      const silent = fetchOptions?.silent ?? false;
      const discoverSort = fetchOptions?.discoverSort;
      const forceRefresh = fetchOptions?.forceRefresh ?? false;
      const bypass = Boolean(discoverSort || forceRefresh || silent || reloadNonce > 0);
      const cached =
        !bypass && peekCache ? peekCachedJSON<ReleasesResponse>(releasesEndpoint) : undefined;
      if (cached) {
        setReleases(cached.releases || []);
        setLoadingReleases(false);
      } else if (!silent) {
        setLoadingReleases(true);
      }
      if (discoverSort) setDiscovering(true);
      try {
        const res = await clientApi.getReleases(
          seriesId,
          {
            view,
            uncached,
            category,
            discover: discoverSort,
          },
          {
            accessTokenOnly,
            cacheTtlMs: bypass ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
            bypassCache: bypass,
          },
        );
        const nextReleases = res.releases || [];
        setReleases(nextReleases);
        setReleasesError(null);
        if (discoverSort) {
          onDiscoverCompleteRef.current?.(discoverSort, nextReleases.length);
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : "Failed to load releases.";
        if (!silent && !cached) {
          setReleasesError(msg);
          onReleasesErrorRef.current?.(msg);
        }
      } finally {
        setLoadingReleases(false);
        if (discoverSort) setDiscovering(false);
      }
    },
    [
      enabled,
      releasesEndpoint,
      reloadNonce,
      peekCache,
      seriesId,
      view,
      uncached,
      category,
      accessTokenOnly,
    ],
  );

  useEffect(() => {
    if (!enabled) return;
    void fetchReleases({ forceRefresh: reloadNonce > 0 });
  }, [enabled, fetchReleases, reloadNonce]);

  const hasDownloading = useMemo(
    () => releases.some((r) => r.availability === "downloading"),
    [releases],
  );

  useEffect(() => {
    if (!enabled || !hasDownloading) return;
    const id = window.setInterval(() => {
      if (document.visibilityState === "visible") {
        void fetchReleases({ silent: true });
      }
    }, pollIntervalMs);
    return () => window.clearInterval(id);
  }, [enabled, hasDownloading, fetchReleases, pollIntervalMs]);

  return {
    detail,
    releases,
    loadingDetail,
    loadingReleases,
    discovering,
    hasDownloading,
    detailError,
    releasesError,
    fetchReleases,
    reload,
  };
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { DEFAULT_PAGE_CACHE_TTL_MS, peekCachedJSON } from "./api.ts";
import {
  buildSeriesDetailEndpoint,
  buildSeriesReleasesEndpoint,
  clientApi,
} from "./transport.ts";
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
  showAllAvailable: boolean;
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
    () =>
      buildSeriesReleasesEndpoint(seriesId, {
        view,
        uncached,
        category,
        checkShowAll: true,
      }),
    [seriesId, view, uncached, category],
  );
  const [detail, setDetail] = useState<SeriesDetail | null>(null);
  const [releases, setReleases] = useState<ReleaseItem[]>([]);
  const [showAllAvailable, setShowAllAvailable] = useState(false);
  const [loadingDetail, setLoadingDetail] = useState(enabled);
  const [loadingReleases, setLoadingReleases] = useState(enabled);
  const [discovering, setDiscovering] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);
  const [releasesError, setReleasesError] = useState<string | null>(null);
  const [reloadNonce, setReloadNonce] = useState(0);
  const mountedRef = useRef(true);
  const releasesReqSeqRef = useRef(0);
  const discoverReqSeqRef = useRef(0);
  const lastDetailReloadNonceRef = useRef(0);
  const lastReleasesReloadNonceRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const reload = useCallback(() => setReloadNonce((n) => n + 1), []);

  useEffect(() => {
    if (!enabled) {
      setLoadingDetail(false);
      setDetailError(null);
      return;
    }
    let cancelled = false;
    const bypass = reloadNonce !== lastDetailReloadNonceRef.current;
    lastDetailReloadNonceRef.current = reloadNonce;
    const cached =
      peekCache && !bypass
        ? peekCachedJSON<SeriesDetail>(detailEndpoint, { accessTokenOnly })
        : undefined;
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
  }, [detailEndpoint, seriesId, accessTokenOnly, enabled, peekCache, reloadNonce]);

  const fetchReleases = useCallback(
    async (fetchOptions?: {
      silent?: boolean;
      discoverSort?: DiscoverSort;
      forceRefresh?: boolean;
    }) => {
      if (!enabled) return;
      const reqSeq = ++releasesReqSeqRef.current;
      const silent = fetchOptions?.silent ?? false;
      const discoverSort = fetchOptions?.discoverSort;
      const forceRefresh = fetchOptions?.forceRefresh ?? false;
      const bypass = Boolean(discoverSort || forceRefresh || silent);
      const cached =
        !bypass && peekCache
          ? peekCachedJSON<ReleasesResponse>(releasesEndpoint, { accessTokenOnly })
          : undefined;
      if (cached) {
        setReleases(cached.releases || []);
        if (cached.hasMoreForShowAll !== undefined) {
          setShowAllAvailable(cached.hasMoreForShowAll);
        }
        setLoadingReleases(false);
      } else if (!silent) {
        setLoadingReleases(true);
      }
      const discoverSeq = discoverSort ? ++discoverReqSeqRef.current : 0;
      if (discoverSort) setDiscovering(true);
      const isCurrent = () => mountedRef.current && releasesReqSeqRef.current === reqSeq;
      try {
        const res = await clientApi.getReleases(
          seriesId,
          {
            view,
            uncached,
            category,
            discover: discoverSort,
            checkShowAll: true,
          },
          {
            accessTokenOnly,
            cacheTtlMs: bypass ? 0 : DEFAULT_PAGE_CACHE_TTL_MS,
            bypassCache: bypass,
          },
        );
        if (!isCurrent()) return;
        const nextReleases = res.releases || [];
        setReleases(nextReleases);
        if (res.hasMoreForShowAll !== undefined) {
          setShowAllAvailable(res.hasMoreForShowAll);
        }
        setReleasesError(null);
        if (discoverSort) {
          onDiscoverCompleteRef.current?.(discoverSort, nextReleases.length);
        }
      } catch (err) {
        if (!isCurrent()) return;
        const msg = err instanceof Error ? err.message : "Failed to load releases.";
        if (!silent && !cached) {
          setReleasesError(msg);
          onReleasesErrorRef.current?.(msg);
        }
      } finally {
        if (isCurrent()) {
          setLoadingReleases(false);
        }
        if (discoverSort && mountedRef.current && discoverReqSeqRef.current === discoverSeq) {
          setDiscovering(false);
        }
      }
    },
    [
      enabled,
      releasesEndpoint,
      peekCache,
      seriesId,
      view,
      uncached,
      category,
      accessTokenOnly,
    ],
  );

  useEffect(() => {
    if (!enabled) {
      releasesReqSeqRef.current++;
      discoverReqSeqRef.current++;
      setLoadingReleases(false);
      setReleasesError(null);
      setDiscovering(false);
      return;
    }
    const forceRefresh = reloadNonce !== lastReleasesReloadNonceRef.current;
    lastReleasesReloadNonceRef.current = reloadNonce;
    void fetchReleases({ forceRefresh });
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
    showAllAvailable,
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

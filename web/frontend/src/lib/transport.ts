// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { apiFetch, apiJSON, type ApiFetchInit } from "./api.ts";
import type {
  AdminOverview,
  AdminSettings,
  AdminSettingsPatch,
  AniListSearchResponse,
  BrowseResult,
  CachePurgeResponse,
  DownloadsResponse,
  IndexerImportRequest,
  IndexerImportResult,
  IndexerSearchParams,
  IndexerSearchResult,
  IndexerTestResult,
  LibraryListParams,
  LibraryResponse,
  LibrarySeriesMatchRequest,
  LogsClearResponse,
  LogsQueryResult,
  PagesResult,
  ReleaseUnitUpdateRequest,
  ReleaseUnitsResponse,
  ReposResponse,
  SeriesDetail,
  SeriesResolutionResponse,
  ReleasesResponse,
  ServiceTestRequest,
  ServiceTestResult,
  ServiceUpdateRequest,
  ServicesResponse,
  StartDownloadRequest,
  StartDownloadResponse,
  StatusResponse,
  StorageAnalysis,
  StorageCleanupRequest,
  StorageCleanupResult,
  StorageScanResponse,
  UpdateCheckResponse,
} from "../types/api.ts";

export type TransportOptions = Omit<ApiFetchInit, "method" | "body" | "invalidateCache">;

interface InternalRequestInit extends TransportOptions {
  method?: string;
  body?: unknown;
  invalidate?: readonly string[] | "all" | false;
}

function enc(value: string): string {
  return encodeURIComponent(value);
}

function queryString(
  params: Record<string, string | number | boolean | undefined | null>,
): string {
  const qs = new URLSearchParams();
  for (const [key, raw] of Object.entries(params)) {
    if (raw === undefined || raw === null || raw === "" || raw === false) continue;
    qs.set(key, raw === true ? "1" : String(raw));
  }
  const query = qs.toString();
  return query ? `?${query}` : "";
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

export function buildSeriesDetailEndpoint(seriesId: string): string {
  return `/api/v1/manga/${enc(seriesId)}`;
}

export function buildSeriesReleasesEndpoint(
  seriesId: string,
  options: {
    view?: "" | "all" | "web";
    uncached?: string;
    category?: string;
    discover?: string;
  } = {},
): string {
  const qs = new URLSearchParams();
  if (options.view) qs.set("view", options.view);
  if (options.uncached) qs.set("uncached", options.uncached);
  if (options.category) qs.set("category", options.category);
  if (options.discover) qs.set("discover", options.discover);
  const query = qs.toString();
  return `/api/v1/manga/${enc(seriesId)}/releases${query ? `?${query}` : ""}`;
}

export function buildReleaseSeriesEndpoint(releaseToken: string): string {
  return `/api/v1/release/${enc(releaseToken)}/series`;
}

export function buildIndexerSearchEndpoint(params: IndexerSearchParams = {}): string {
  const page = Math.max(1, Math.floor(Number(params.page || 1) || 1));
  const sort = (params.sort || "seeders").trim() || "seeders";
  const qs = new URLSearchParams({ page: String(page), sort });
  const q = (params.q || "").trim();
  if (q) qs.set("q", q);
  const category = (params.category || "").trim();
  if (category) qs.set("category", category);
  if (params.checkDebrid) qs.set("checkDebrid", "1");
  return `/admin/api/indexer/search?${qs.toString()}`;
}

export function buildDownloadsEndpoint(params: { refresh?: boolean } = {}): string {
  return `/admin/api/downloads${params.refresh ? "?refresh=true" : ""}`;
}

export function buildLibraryEndpoint(params: LibraryListParams = {}): string {
  const qs = new URLSearchParams({
    scope: params.scope || "local",
    filter: params.filter || "all",
    page: String(params.page || 1),
    limit: String(params.limit || 50),
  });
  if (params.q) qs.set("q", params.q);
  return `/admin/api/library?${qs.toString()}`;
}

export function buildLogsEndpoint(
  params: URLSearchParams,
  suffix = "",
): string {
  const query = params.toString();
  return `/admin/api/logs${suffix}${query ? `?${query}` : ""}`;
}

export const apiPaths = {
  catalog: buildCatalogEndpoint,
  series: buildSeriesDetailEndpoint,
  releases: buildSeriesReleasesEndpoint,
  releaseSeries: buildReleaseSeriesEndpoint,
  indexerSearch: buildIndexerSearchEndpoint,
  downloads: buildDownloadsEndpoint,
  library: buildLibraryEndpoint,
  logs: (params: URLSearchParams) => buildLogsEndpoint(params),
  logsStream: (params: URLSearchParams) => buildLogsEndpoint(params, "/stream"),
  logsExport: (params: URLSearchParams) => buildLogsEndpoint(params, "/export"),
};

const INVALIDATE = {
  settings: ["/admin/api/settings", "/admin/api/overview"],
  services: ["/admin/api/services", "/admin/api/settings", "/admin/api/overview"],
  downloads: [
    "/admin/api/downloads",
    "/admin/api/overview",
    "/admin/api/library",
    "/api/v1/",
  ],
  library: ["/admin/api/library", "/admin/api/overview", "/api/v1/"],
  storage: [
    "/admin/api/storage",
    "/admin/api/overview",
    "/admin/api/library",
    "/admin/api/downloads",
    "/api/v1/",
  ],
  indexer: [
    "/admin/api/indexer",
    "/admin/api/library",
    "/admin/api/overview",
    "/api/v1/",
  ],
  logs: ["/admin/api/logs"],
  cache: [
    "/admin/api/cache",
    "/admin/api/overview",
    "/admin/api/library",
    "/admin/api/downloads",
    "/api/v1/",
  ],
} as const;
const NO_INVALIDATE = false;

async function requestJson<T>(path: string, init: InternalRequestInit = {}): Promise<T> {
  const { method = "GET", body, invalidate, ...rest } = init;
  const apiInit: ApiFetchInit = { ...rest, method: method.toUpperCase() };
  if (body !== undefined) apiInit.body = JSON.stringify(body);
  if (invalidate !== undefined) apiInit.invalidateCache = invalidate;
  return apiJSON<T>(path, apiInit);
}

export const clientApi = {
  repos(options: TransportOptions = {}) {
    return requestJson<ReposResponse>("/api/v1/repos", options);
  },
  browse(
    params: { q?: string; category?: string; sort?: string; page?: number; nocache?: boolean } = {},
    options: TransportOptions = {},
  ) {
    return requestJson<BrowseResult>(
      buildCatalogEndpoint({ ...params, q: params.q || "" }),
      options,
    );
  },
  search(
    params: { q?: string; category?: string; sort?: string; page?: number; nocache?: boolean } = {},
    options: TransportOptions = {},
  ) {
    return requestJson<BrowseResult>(buildCatalogEndpoint(params), options);
  },
  getSeries(seriesId: string, options: TransportOptions = {}) {
    return requestJson<SeriesDetail>(buildSeriesDetailEndpoint(seriesId), options);
  },
  getReleases(
    seriesId: string,
    params: {
      view?: "" | "all" | "web";
      uncached?: string;
      category?: string;
      discover?: string;
    } = {},
    options: TransportOptions = {},
  ) {
    return requestJson<ReleasesResponse>(
      buildSeriesReleasesEndpoint(seriesId, params),
      options,
    );
  },
  resolveReleaseSeries(releaseToken: string, options: TransportOptions = {}) {
    return requestJson<SeriesResolutionResponse>(
      buildReleaseSeriesEndpoint(releaseToken),
      options,
    );
  },
  getStreamPages(
    releaseToken: string,
    params: { uncached?: string } = {},
    options: TransportOptions = {},
  ) {
    const query = queryString({ uncached: params.uncached });
    return requestJson<PagesResult>(
      `/api/v1/stream/${enc(releaseToken)}/pages${query}`,
      options,
    );
  },
};

export const adminApi = {
  overview(options: TransportOptions = {}) {
    return requestJson<AdminOverview>("/admin/api/overview", options);
  },
  updateCheck(options: TransportOptions = {}) {
    return requestJson<UpdateCheckResponse>("/admin/api/update", options);
  },
  getSettings(options: TransportOptions = {}) {
    return requestJson<AdminSettings>("/admin/api/settings", options);
  },
  updateSettings(patch: AdminSettingsPatch, options: TransportOptions = {}) {
    return requestJson<AdminSettings>("/admin/api/settings", {
      ...options,
      method: "PUT",
      body: patch,
      invalidate: INVALIDATE.settings,
    });
  },
  listServices(options: TransportOptions = {}) {
    return requestJson<ServicesResponse>("/admin/api/services", options);
  },
  updateService(id: string, body: ServiceUpdateRequest, options: TransportOptions = {}) {
    return requestJson<ServicesResponse>(`/admin/api/services/${enc(id)}`, {
      ...options,
      method: "PUT",
      body,
      invalidate: INVALIDATE.services,
    });
  },
  testService(id: string, credentials: Record<string, string> = {}, options: TransportOptions = {}) {
    const body: ServiceTestRequest = { credentials };
    return requestJson<ServiceTestResult>(`/admin/api/services/${enc(id)}/test`, {
      ...options,
      method: "POST",
      body,
      invalidate: NO_INVALIDATE,
    });
  },
  reorderServices(order: string[], options: TransportOptions = {}) {
    return requestJson<ServicesResponse>("/admin/api/services/order", {
      ...options,
      method: "PUT",
      body: { order },
      invalidate: INVALIDATE.services,
    });
  },
  listDownloads(params: { refresh?: boolean } = {}, options: TransportOptions = {}) {
    return requestJson<DownloadsResponse>(buildDownloadsEndpoint(params), options);
  },
  startDownload(body: StartDownloadRequest, options: TransportOptions = {}) {
    return requestJson<StartDownloadResponse>("/admin/api/downloads", {
      ...options,
      method: "POST",
      body,
      invalidate: INVALIDATE.downloads,
    });
  },
  pauseDownload(infoHash: string, options: TransportOptions = {}) {
    return requestJson<StatusResponse>(`/admin/api/downloads/${enc(infoHash)}/pause`, {
      ...options,
      method: "POST",
      invalidate: INVALIDATE.downloads,
    });
  },
  resumeDownload(infoHash: string, options: TransportOptions = {}) {
    return requestJson<StatusResponse>(`/admin/api/downloads/${enc(infoHash)}/resume`, {
      ...options,
      method: "POST",
      invalidate: INVALIDATE.downloads,
    });
  },
  pinDownload(infoHash: string, pinned: boolean, options: TransportOptions = {}) {
    return requestJson<{ status: string; pinned: boolean }>(
      `/admin/api/downloads/${enc(infoHash)}/pin`,
      { ...options, method: "POST", body: { pinned }, invalidate: INVALIDATE.downloads },
    );
  },
  setDownloadFiles(infoHash: string, selectedFiles: number[], options: TransportOptions = {}) {
    return requestJson<{ status: string; selectedFiles: number[] }>(
      `/admin/api/downloads/${enc(infoHash)}/files`,
      {
        ...options,
        method: "PUT",
        body: { selectedFiles },
        invalidate: INVALIDATE.downloads,
      },
    );
  },
  removeDownload(infoHash: string, deleteFiles = false, options: TransportOptions = {}) {
    const query = deleteFiles ? "?deleteFiles=true" : "";
    return requestJson<StatusResponse>(`/admin/api/downloads/${enc(infoHash)}${query}`, {
      ...options,
      method: "DELETE",
      invalidate: INVALIDATE.downloads,
    });
  },
  removeDebridTorrent(
    provider: string,
    id: string,
    hash?: string,
    options: TransportOptions = {},
  ) {
    const query = queryString({ hash });
    return requestJson<StatusResponse>(
      `/admin/api/downloads/debrid/${enc(provider || "default")}/${enc(id)}${query}`,
      { ...options, method: "DELETE", invalidate: INVALIDATE.downloads },
    );
  },
  storageScan(options: TransportOptions = {}) {
    return requestJson<StorageScanResponse>("/admin/api/storage/scan", {
      ...options,
      method: "POST",
      invalidate: INVALIDATE.storage,
    });
  },
  storageAnalyze(options: TransportOptions = {}) {
    return requestJson<StorageAnalysis>("/admin/api/storage/analyze", {
      ...options,
      method: "POST",
      invalidate: INVALIDATE.storage,
    });
  },
  storageCleanup(body: StorageCleanupRequest, options: TransportOptions = {}) {
    return requestJson<StorageCleanupResult>("/admin/api/storage/cleanup", {
      ...options,
      method: "POST",
      body,
      invalidate: INVALIDATE.storage,
    });
  },
  cachePurge(scope: string, options: TransportOptions = {}) {
    return requestJson<CachePurgeResponse>("/admin/api/cache/purge", {
      ...options,
      method: "POST",
      body: { scope },
      invalidate: INVALIDATE.cache,
    });
  },
  listLibrary(params: LibraryListParams = {}, options: TransportOptions = {}) {
    return requestJson<LibraryResponse>(buildLibraryEndpoint(params), options);
  },
  saveLibrarySeries(body: LibrarySeriesMatchRequest, options: TransportOptions = {}) {
    return requestJson<StatusResponse>("/admin/api/library/series", {
      ...options,
      method: "PUT",
      body,
      invalidate: INVALIDATE.library,
    });
  },
  resetLibraryMapping(normalizedTitles: string[], options: TransportOptions = {}) {
    return requestJson<StatusResponse>("/admin/api/library/series/mapping", {
      ...options,
      method: "DELETE",
      body: { normalizedTitles },
      invalidate: INVALIDATE.library,
    });
  },
  setTorrentMatch(infoHash: string, anilistId: number, options: TransportOptions = {}) {
    return requestJson<StatusResponse>(
      `/admin/api/library/torrents/${enc(infoHash)}/match`,
      {
        ...options,
        method: "PUT",
        body: { anilistId },
        invalidate: INVALIDATE.library,
      },
    );
  },
  resetTorrentMatch(infoHash: string, options: TransportOptions = {}) {
    return requestJson<StatusResponse>(`/admin/api/library/torrents/${enc(infoHash)}/match`, {
      ...options,
      method: "DELETE",
      invalidate: INVALIDATE.library,
    });
  },
  listLibraryReleases(infoHash: string, options: TransportOptions = {}) {
    return requestJson<ReleaseUnitsResponse>(
      `/admin/api/library/torrents/${enc(infoHash)}/releases`,
      options,
    );
  },
  updateLibraryRelease(
    infoHash: string,
    body: ReleaseUnitUpdateRequest,
    options: TransportOptions = {},
  ) {
    return requestJson<StatusResponse>(
      `/admin/api/library/torrents/${enc(infoHash)}/releases`,
      { ...options, method: "PUT", body, invalidate: INVALIDATE.library },
    );
  },
  updateTorrentCategory(infoHash: string, category: string, options: TransportOptions = {}) {
    return requestJson<StatusResponse>(
      `/admin/api/library/torrents/${enc(infoHash)}/category`,
      { ...options, method: "PUT", body: { category }, invalidate: INVALIDATE.library },
    );
  },
  listIndexer(params: IndexerSearchParams = {}, options: TransportOptions = {}) {
    return requestJson<IndexerSearchResult>(buildIndexerSearchEndpoint(params), options);
  },
  importIndexer(body: IndexerImportRequest, options: TransportOptions = {}) {
    return requestJson<IndexerImportResult>("/admin/api/indexer/import", {
      ...options,
      method: "POST",
      body,
      invalidate: INVALIDATE.indexer,
    });
  },
  testIndexer(url: string, options: TransportOptions = {}) {
    return requestJson<IndexerTestResult>("/admin/api/indexer/test", {
      ...options,
      method: "POST",
      body: { url },
      invalidate: false,
    });
  },
  anilistSearch(query: string, options: TransportOptions = {}) {
    const queryStringValue = queryString({ q: query.trim() });
    return requestJson<AniListSearchResponse>(
      `/admin/api/anilist/search${queryStringValue}`,
      options,
    );
  },
  logsQuery(params: URLSearchParams, options: TransportOptions = {}) {
    return requestJson<LogsQueryResult>(buildLogsEndpoint(params), options);
  },
  logsStream(params: URLSearchParams, options: TransportOptions = {}) {
    return apiFetch(buildLogsEndpoint(params, "/stream"), options);
  },
  logsExport(params: URLSearchParams, options: TransportOptions = {}) {
    return apiFetch(buildLogsEndpoint(params, "/export"), options);
  },
  clearLogs(options: TransportOptions = {}) {
    return requestJson<LogsClearResponse>("/admin/api/logs", {
      ...options,
      method: "DELETE",
      invalidate: INVALIDATE.logs,
    });
  },
};

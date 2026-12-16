// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  ApiError,
  getStoredAccessToken,
  getStoredToken,
  invalidateCapabilities,
  reportUnauthorizedResponse,
} from "./session.ts";

export interface ApiFetchInit extends RequestInit {
  skipAuthPrompt?: boolean;
  /** Cache GET responses in memory for this many milliseconds (default: 0 = disabled). */
  cacheTtlMs?: number;
  /** Bypass in-memory GET cache for this request. */
  bypassCache?: boolean;
  /** Use only the stored access token (never the admin key) for auth resolution. */
  accessTokenOnly?: boolean;
  /**
   * For non-GET requests, path prefixes to drop from the in-memory GET cache after
   * success. Defaults to the request pathname; "all" clears the entire cache; false skips.
   */
  invalidateCache?: readonly string[] | "all" | false;
  /** For non-GET requests, drop the session capabilities snapshot after success. */
  invalidateCapabilities?: boolean;
}

const MAX_JSON_CACHE_ENTRIES = 150;
export const DEFAULT_PAGE_CACHE_TTL_MS = 2 * 60 * 1000;

interface CachedEntry {
  data: unknown;
  fetchedAt: number;
}

const jsonCache = new Map<string, CachedEntry>();
const inflightJsonGets = new Map<string, Promise<unknown>>();
let cacheEpoch = 0;

function resolveAuthToken(path: string, headers: Headers, accessTokenOnly = false): string {
  const existing = headers.get("Authorization") || "";
  if (existing) return existing;
  if (accessTokenOnly) return getStoredAccessToken();
  const isClientAPI = path.startsWith("/api/v1/");
  return isClientAPI ? getStoredAccessToken() || getStoredToken() : getStoredToken();
}

function cacheKeyFor(path: string, authKey: string): string {
  return `${path}::${authKey}`;
}

export interface PeekCachedJSONOptions {
  maxAgeMs?: number;
  accessTokenOnly?: boolean;
  authToken?: string;
}

export function peekCachedJSON<T>(
  path: string,
  options: number | PeekCachedJSONOptions = DEFAULT_PAGE_CACHE_TTL_MS,
): T | undefined {
  const opts: PeekCachedJSONOptions =
    typeof options === "number" ? { maxAgeMs: options } : options;
  const maxAgeMs = opts.maxAgeMs ?? DEFAULT_PAGE_CACHE_TTL_MS;
  const authKey =
    opts.authToken !== undefined
      ? opts.authToken
      : resolveAuthToken(path, new Headers(), Boolean(opts.accessTokenOnly));
  const key = cacheKeyFor(path, authKey);
  const entry = jsonCache.get(key);
  if (!entry) return undefined;
  if (maxAgeMs > 0 && Date.now() - entry.fetchedAt > maxAgeMs) {
    return undefined;
  }
  return entry.data as T;
}

export function invalidateApiCache(pathPrefix?: string): void {
  cacheEpoch++;
  if (!pathPrefix) {
    jsonCache.clear();
    inflightJsonGets.clear();
    return;
  }
  for (const key of jsonCache.keys()) {
    if (key.startsWith(pathPrefix)) {
      jsonCache.delete(key);
    }
  }
  for (const key of inflightJsonGets.keys()) {
    if (key.startsWith(pathPrefix)) {
      inflightJsonGets.delete(key);
    }
  }
}

export async function apiFetch(path: string, init: ApiFetchInit = {}): Promise<Response> {
  const {
    skipAuthPrompt,
    cacheTtlMs: _ttl,
    bypassCache: _bypass,
    accessTokenOnly,
    invalidateCache: _invalidate,
    invalidateCapabilities: _invalidateCaps,
    ...fetchInit
  } = init;
  const headers = new Headers(fetchInit.headers);
  const token = resolveAuthToken(path, headers, accessTokenOnly);
  if (token && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  const resp = await fetch(path, { ...fetchInit, headers });
  if (resp.status === 401 && !skipAuthPrompt) {
    await reportUnauthorizedResponse(resp, path);
  }
  return resp;
}

function invalidateAfterMutation(path: string, invalidateCache: ApiFetchInit["invalidateCache"]) {
  if (invalidateCache === "all") {
    invalidateApiCache();
    return;
  }
  if (Array.isArray(invalidateCache)) {
    for (const prefix of invalidateCache) {
      invalidateApiCache(prefix);
    }
    return;
  }
  if (invalidateCache === false) return;
  invalidateApiCache(path.split("?")[0]);
}

export async function apiJSON<T>(path: string, init: ApiFetchInit = {}): Promise<T> {
  const method = (init.method || "GET").toUpperCase();
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }

  const isGet = method === "GET";
  const cacheTtlMs = init.cacheTtlMs ?? 0;
  const bypassCache = Boolean(init.bypassCache) || init.cache === "no-store";
  const canShareInflight = isGet && !bypassCache && !init.signal;
  const authKey = resolveAuthToken(path, headers, init.accessTokenOnly);
  const key = cacheKeyFor(path, authKey);

  if (isGet && cacheTtlMs > 0 && !bypassCache) {
    const cached = jsonCache.get(key);
    if (cached && Date.now() - cached.fetchedAt < cacheTtlMs) {
      // Refresh LRU insertion order.
      jsonCache.delete(key);
      jsonCache.set(key, cached);
      return cached.data as T;
    }
    if (canShareInflight) {
      const inflight = inflightJsonGets.get(key);
      if (inflight) {
        return inflight as Promise<T>;
      }
    }
  }

  const epoch = cacheEpoch;
  const run = async (): Promise<T> => {
    const resp = await apiFetch(path, { ...init, headers });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      const msg = typeof data?.error === "string" ? data.error : `Request failed (${resp.status})`;
      const code = typeof data?.code === "string" ? data.code : undefined;
      throw new ApiError(msg, resp.status, code);
    }
    if (isGet && init.cache !== "no-store") {
      if (epoch === cacheEpoch) {
        if (jsonCache.size >= MAX_JSON_CACHE_ENTRIES) {
          const oldestKey = jsonCache.keys().next().value;
          if (oldestKey !== undefined) {
            jsonCache.delete(oldestKey);
          }
        }
        jsonCache.delete(key);
        jsonCache.set(key, { data, fetchedAt: Date.now() });
      }
    } else if (!isGet) {
      invalidateAfterMutation(path, init.invalidateCache);
      if (init.invalidateCapabilities) {
        invalidateCapabilities();
      }
    }
    return data as T;
  };

  if (canShareInflight) {
    const promise = run().finally(() => {
      if (inflightJsonGets.get(key) === promise) {
        inflightJsonGets.delete(key);
      }
    });
    inflightJsonGets.set(key, promise);
    return promise;
  }

  return run();
}

export interface RawResponseResult {
  status: number;
  ok: boolean;
  elapsedMs: number;
  contentType: string;
  cacheControl: string;
  bodyText?: string;
  blobUrl?: string;
  blobSize?: number;
}

export async function apiRaw(path: string, signal?: AbortSignal): Promise<RawResponseResult> {
  const started = performance.now();
  const resp = await apiFetch(path, { signal });
  const elapsedMs = Math.round(performance.now() - started);
  const contentType = resp.headers.get("Content-Type") || "unknown";
  const cacheControl = resp.headers.get("Cache-Control") || "-";

  if (contentType.startsWith("image/")) {
    const blob = await resp.blob();
    return {
      status: resp.status,
      ok: resp.ok,
      elapsedMs,
      contentType,
      cacheControl,
      blobUrl: URL.createObjectURL(blob),
      blobSize: blob.size,
    };
  }

  const rawText = await resp.text();
  let formatted = rawText;
  try {
    formatted = JSON.stringify(JSON.parse(rawText), null, 2);
  } catch {
    // Keep non-JSON text as-is.
  }

  return {
    status: resp.status,
    ok: resp.ok,
    elapsedMs,
    contentType,
    cacheControl,
    bodyText: formatted,
  };
}

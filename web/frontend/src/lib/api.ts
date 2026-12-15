// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { HealthzResponse } from "../types/api";

const TOKEN_STORAGE_KEY = "komabox_token";
const ACCESS_TOKEN_STORAGE_KEY = "komabox_access_token";

type UnauthorizedListener = () => void;
let onUnauthorized: UnauthorizedListener | null = null;
let onClientUnauthorized: UnauthorizedListener | null = null;

export function setUnauthorizedHandler(fn: UnauthorizedListener | null): void {
  onUnauthorized = fn;
}

export function setClientUnauthorizedHandler(fn: UnauthorizedListener | null): void {
  onClientUnauthorized = fn;
}

export function getStoredToken(): string {
  try {
    return localStorage.getItem(TOKEN_STORAGE_KEY) || "";
  } catch {
    return "";
  }
}

export function setStoredToken(token: string): void {
  const trimmed = token.trim();
  try {
    if (trimmed) {
      localStorage.setItem(TOKEN_STORAGE_KEY, trimmed);
    } else {
      localStorage.removeItem(TOKEN_STORAGE_KEY);
    }
  } catch {
    // Storage may be unavailable (private mode/quota).
  }
}

export function getStoredAccessToken(): string {
  try {
    return localStorage.getItem(ACCESS_TOKEN_STORAGE_KEY) || "";
  } catch {
    return "";
  }
}

export function setStoredAccessToken(token: string): void {
  const trimmed = token.trim();
  try {
    if (trimmed) {
      localStorage.setItem(ACCESS_TOKEN_STORAGE_KEY, trimmed);
    } else {
      localStorage.removeItem(ACCESS_TOKEN_STORAGE_KEY);
    }
  } catch {
    // Storage may be unavailable (private mode/quota).
  }
}

export class ApiError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.status = status;
  }
}

export interface ApiFetchInit extends RequestInit {
  skipAuthPrompt?: boolean;
  /** Cache GET responses in memory for this many milliseconds (default: 0 = disabled). */
  cacheTtlMs?: number;
  /** Bypass in-memory GET cache for this request. */
  bypassCache?: boolean;
  /** Use only the stored access token (never the admin key) for auth resolution. */
  accessTokenOnly?: boolean;
}

const MAX_JSON_CACHE_ENTRIES = 150;
export const DEFAULT_PAGE_CACHE_TTL_MS = 2 * 60 * 1000;

interface CachedEntry {
  data: unknown;
  fetchedAt: number;
}

const jsonCache = new Map<string, CachedEntry>();
const inflightJsonGets = new Map<string, Promise<unknown>>();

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

export function peekCachedJSON<T>(path: string, maxAgeMs = DEFAULT_PAGE_CACHE_TTL_MS, authToken?: string): T | undefined {
  const authKey = authToken ? `Bearer ${authToken}` : resolveAuthToken(path, new Headers());
  const key = cacheKeyFor(path, authKey);
  const entry = jsonCache.get(key);
  if (!entry) return undefined;
  if (maxAgeMs > 0 && Date.now() - entry.fetchedAt > maxAgeMs) {
    return undefined;
  }
  return entry.data as T;
}

export function invalidateApiCache(pathPrefix?: string): void {
  if (!pathPrefix) {
    jsonCache.clear();
    return;
  }
  for (const key of jsonCache.keys()) {
    if (key.startsWith(pathPrefix)) {
      jsonCache.delete(key);
    }
  }
}

export function notifyClientUnauthorized(): void {
  onClientUnauthorized?.();
}

export async function apiFetch(path: string, init: ApiFetchInit = {}): Promise<Response> {
  const { skipAuthPrompt, cacheTtlMs: _ttl, bypassCache: _bypass, accessTokenOnly, ...fetchInit } = init;
  const headers = new Headers(fetchInit.headers);
  const isClientAPI = path.startsWith("/api/v1/");
  const token = resolveAuthToken(path, headers, accessTokenOnly);
  if (token && !headers.has("Authorization")) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  const resp = await fetch(path, { ...fetchInit, headers });
  if (resp.status === 401 && !skipAuthPrompt) {
    if (isClientAPI) {
      notifyClientUnauthorized();
    } else {
      onUnauthorized?.();
    }
  }
  return resp;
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
    const inflight = inflightJsonGets.get(key);
    if (inflight) {
      return inflight as Promise<T>;
    }
  }

  const run = async (): Promise<T> => {
    const resp = await apiFetch(path, { ...init, headers });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
      const msg = typeof data?.error === "string" ? data.error : `Request failed (${resp.status})`;
      throw new ApiError(msg, resp.status);
    }
    if (isGet && init.cache !== "no-store") {
      if (jsonCache.size >= MAX_JSON_CACHE_ENTRIES) {
        const oldestKey = jsonCache.keys().next().value;
        if (oldestKey !== undefined) {
          jsonCache.delete(oldestKey);
        }
      }
      jsonCache.delete(key);
      jsonCache.set(key, { data, fetchedAt: Date.now() });
    } else if (!isGet) {
      invalidateApiCache();
    }
    return data as T;
  };

  if (isGet && !bypassCache) {
    const promise = run().finally(() => {
      inflightJsonGets.delete(key);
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

export type TokenCheckResult = "valid" | "invalid" | "error";

async function verifyToken(path: string, token: string): Promise<TokenCheckResult> {
  try {
    const resp = await apiFetch(path, {
      headers: { Authorization: `Bearer ${token}` },
      skipAuthPrompt: true,
    });
    if (resp.ok) return "valid";
    return resp.status === 401 ? "invalid" : "error";
  } catch {
    return "error";
  }
}

export function verifyAdminToken(token: string): Promise<TokenCheckResult> {
  return verifyToken("/admin/api/auth-check", token);
}

export function verifyAccessToken(token: string): Promise<TokenCheckResult> {
  return verifyToken("/api/v1/auth-check", token);
}

export async function fetchHealthz(options?: {
  accessTokenOnly?: boolean;
}): Promise<HealthzResponse | null> {
  try {
    const headers = new Headers();
    const token = options?.accessTokenOnly
      ? getStoredAccessToken()
      : getStoredToken() || getStoredAccessToken();
    if (token) {
      headers.set("Authorization", `Bearer ${token}`);
    }
    const resp = await fetch("/healthz", { headers });
    if (!resp.ok) return null;
    return (await resp.json()) as HealthzResponse;
  } catch {
    return null;
  }
}

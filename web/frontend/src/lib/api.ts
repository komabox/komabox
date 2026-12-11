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
  return localStorage.getItem(TOKEN_STORAGE_KEY) || "";
}

export function setStoredToken(token: string): void {
  const trimmed = token.trim();
  if (trimmed) {
    localStorage.setItem(TOKEN_STORAGE_KEY, trimmed);
  } else {
    localStorage.removeItem(TOKEN_STORAGE_KEY);
  }
}

export function getStoredAccessToken(): string {
  return localStorage.getItem(ACCESS_TOKEN_STORAGE_KEY) || "";
}

export function setStoredAccessToken(token: string): void {
  const trimmed = token.trim();
  if (trimmed) {
    localStorage.setItem(ACCESS_TOKEN_STORAGE_KEY, trimmed);
  } else {
    localStorage.removeItem(ACCESS_TOKEN_STORAGE_KEY);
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
}

export async function apiFetch(path: string, init: ApiFetchInit = {}): Promise<Response> {
  const { skipAuthPrompt, ...fetchInit } = init;
  const headers = new Headers(fetchInit.headers);
  const isClientAPI = path.startsWith("/api/v1/");
  const token = isClientAPI ? getStoredAccessToken() || getStoredToken() : getStoredToken();
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  const resp = await fetch(path, { ...fetchInit, headers });
  if (resp.status === 401 && !skipAuthPrompt) {
    if (isClientAPI) {
      onClientUnauthorized?.();
    } else {
      onUnauthorized?.();
    }
  }
  return resp;
}

export async function apiJSON<T>(path: string, init: ApiFetchInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  const resp = await apiFetch(path, { ...init, headers });
  const data = await resp.json().catch(() => ({}));
  if (!resp.ok) {
    const msg = typeof data?.error === "string" ? data.error : `Request failed (${resp.status})`;
    throw new ApiError(msg, resp.status);
  }
  return data as T;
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

export async function fetchHealthz(): Promise<HealthzResponse | null> {
  try {
    const headers = new Headers();
    const token = getStoredToken() || getStoredAccessToken();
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

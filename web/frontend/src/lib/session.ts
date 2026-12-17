// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { HealthzResponse } from "../types/api";

const TOKEN_STORAGE_KEY = "komabox_token";
const ACCESS_TOKEN_STORAGE_KEY = "komabox_access_token";

export type TokenCheckResult = "valid" | "invalid" | "error";
export type AuthScope = "admin" | "access";
export type UnauthorizedReason = "required" | "invalid" | "unauthorized";

export interface UnauthorizedEvent {
  path: string;
  code?: string;
  scope: AuthScope;
  reason: UnauthorizedReason;
}

export type UnauthorizedListener = (event: UnauthorizedEvent) => void;

export interface CapabilitiesOptions {
  accessTokenOnly?: boolean;
}

export interface SessionReaderState {
  tokenRequired: boolean;
  authReady: boolean;
  indexerConfigured: boolean;
  adminEnabled: boolean;
  browserReaderDisabled: boolean;
  gateOpen: boolean;
  gateMessage: string;
}

export interface SessionState {
  adminToken: string;
  accessToken: string;
  authRevision: number;
  capabilities: HealthzResponse | null;
  reader: SessionReaderState;
}

export const ACCESS_TOKEN_REQUIRED_MESSAGE = "Enter the Komabox access token to continue.";
export const INVALID_ACCESS_TOKEN_MESSAGE =
  "Invalid access token. Check the token and try again.";
const ACCESS_TOKEN_VERIFY_ERROR_MESSAGE =
  "Could not verify the access token. Check your connection and try again.";
export const INVALID_ADMIN_KEY_MESSAGE = "Invalid admin key. Check the key and try again.";
export const ADMIN_KEY_VERIFY_ERROR_MESSAGE =
  "Could not verify the admin key. Check your connection and try again.";

export type ReaderIndexerGateMode = "admin" | "headless";

function readStorage(key: string): string {
  try {
    return localStorage.getItem(key) || "";
  } catch {
    return "";
  }
}

function writeStorage(key: string, value: string): void {
  try {
    if (value) {
      localStorage.setItem(key, value);
    } else {
      localStorage.removeItem(key);
    }
  } catch {
    // Storage may be unavailable (private mode/quota).
  }
}

function defaultReaderState(): SessionReaderState {
  return {
    tokenRequired: false,
    authReady: false,
    indexerConfigured: true,
    adminEnabled: false,
    browserReaderDisabled: false,
    gateOpen: false,
    gateMessage: "",
  };
}

function initialState(): SessionState {
  return {
    adminToken: readStorage(TOKEN_STORAGE_KEY),
    accessToken: readStorage(ACCESS_TOKEN_STORAGE_KEY),
    authRevision: 0,
    capabilities: null,
    reader: defaultReaderState(),
  };
}

let state: SessionState = initialState();
const sessionListeners = new Set<() => void>();
const unauthorizedListeners = new Set<UnauthorizedListener>();

let capabilitiesCache: { key: string; data: HealthzResponse } | null = null;
let capabilitiesInflight: { key: string; promise: Promise<HealthzResponse | null> } | null =
  null;
let capabilitiesRequestSeq = 0;
let lastCapabilitiesRequest: CapabilitiesOptions | null = null;
let readerBootstrapPromise: Promise<void> | null = null;

function emit(): void {
  for (const listener of [...sessionListeners]) {
    listener();
  }
}

export function getSessionState(): SessionState {
  return state;
}

export function subscribeSession(listener: () => void): () => void {
  sessionListeners.add(listener);
  return () => {
    sessionListeners.delete(listener);
  };
}

export function getStoredToken(): string {
  return state.adminToken;
}

export function getStoredAccessToken(): string {
  return state.accessToken;
}

export function setStoredToken(token: string): void {
  const trimmed = token.trim();
  writeStorage(TOKEN_STORAGE_KEY, trimmed);
  if (trimmed === state.adminToken) return;
  state = {
    ...state,
    adminToken: trimmed,
    authRevision: state.authRevision + 1,
  };
  emit();
  invalidateCapabilities();
}

export function setStoredAccessToken(token: string): void {
  const trimmed = token.trim();
  writeStorage(ACCESS_TOKEN_STORAGE_KEY, trimmed);
  if (trimmed === state.accessToken) return;
  state = {
    ...state,
    accessToken: trimmed,
    authRevision: state.authRevision + 1,
  };
  emit();
  invalidateCapabilities();
}

export class ApiError extends Error {
  status: number;
  code?: string;
  constructor(message: string, status: number, code?: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export function tokenErrorMessage(scope: AuthScope, result: TokenCheckResult): string {
  if (scope === "admin") {
    return result === "invalid" ? INVALID_ADMIN_KEY_MESSAGE : ADMIN_KEY_VERIFY_ERROR_MESSAGE;
  }
  return result === "invalid"
    ? INVALID_ACCESS_TOKEN_MESSAGE
    : ACCESS_TOKEN_VERIFY_ERROR_MESSAGE;
}

export function isPublicAdminPath(pathname: string): boolean {
  return pathname.startsWith("/admin/series/") || pathname.startsWith("/admin/reader/");
}

export function shouldPromptClientAccessToken(pathname: string, hasAdminKey: boolean): boolean {
  return isPublicAdminPath(pathname) || hasAdminKey;
}

export function isReaderCatalogRoute(pathname: string): boolean {
  const normalized = pathname.replace(/\/+$/, "").toLowerCase() || "/";
  return normalized === "/" || normalized === "/browse";
}

export function indexerConfiguredFromHealthz(
  healthz: Pick<HealthzResponse, "indexerConfigured"> | null | undefined,
): boolean {
  return healthz?.indexerConfigured !== false;
}

export function shouldShowIndexerSetupGate(
  pathname: string,
  indexerConfigured: boolean,
): boolean {
  return isReaderCatalogRoute(pathname) && !indexerConfigured;
}

export function readerIndexerGateMode(adminEnabled: boolean | undefined): ReaderIndexerGateMode {
  return adminEnabled ? "admin" : "headless";
}

function normalizeRequestPath(path: string): string {
  const trimmed = path.trim();
  if (/^[a-z][a-z0-9+.-]*:\/\//i.test(trimmed)) {
    try {
      const url = new URL(trimmed);
      return `${url.pathname}${url.search}`;
    } catch {
      // Treat malformed absolute URLs as raw paths.
    }
  }
  return trimmed;
}

function classifyUnauthorized(path: string, code?: string): UnauthorizedEvent {
  const normalized = normalizeRequestPath(path);
  const scope: AuthScope = normalized.startsWith("/api/v1/") ? "access" : "admin";
  let reason: UnauthorizedReason = "unauthorized";
  if (scope === "access") {
    if (code === "access_token_required") {
      reason = "required";
    } else if (code === "invalid_access_token") {
      reason = "invalid";
    }
  }
  return { path: normalized, code, scope, reason };
}

export function subscribeUnauthorized(listener: UnauthorizedListener): () => void {
  unauthorizedListeners.add(listener);
  return () => {
    unauthorizedListeners.delete(listener);
  };
}

export function reportUnauthorized(input: { path: string; code?: string }): void {
  const event = classifyUnauthorized(input.path, input.code);
  if (
    event.scope === "access" &&
    (state.reader.tokenRequired || event.reason === "required" || event.reason === "invalid")
  ) {
    let gateMessage: string;
    if (event.reason === "invalid") {
      gateMessage = INVALID_ACCESS_TOKEN_MESSAGE;
    } else if (event.reason === "required") {
      gateMessage = ACCESS_TOKEN_REQUIRED_MESSAGE;
    } else if (state.accessToken) {
      gateMessage = INVALID_ACCESS_TOKEN_MESSAGE;
    } else {
      gateMessage = ACCESS_TOKEN_REQUIRED_MESSAGE;
    }
    if (
      !state.reader.tokenRequired ||
      !state.reader.gateOpen ||
      gateMessage !== state.reader.gateMessage
    ) {
      state = {
        ...state,
        reader: {
          ...state.reader,
          tokenRequired: true,
          gateOpen: true,
          gateMessage,
        },
      };
      emit();
    }
  }
  for (const listener of [...unauthorizedListeners]) {
    listener(event);
  }
}

export async function reportUnauthorizedResponse(
  response: Response,
  path: string,
): Promise<void> {
  let code: string | undefined;
  try {
    const data = (await response.clone().json()) as { code?: unknown };
    if (typeof data?.code === "string") code = data.code;
  } catch {
    // Non-JSON 401 bodies fall back to path-based classification.
  }
  reportUnauthorized({ path, code });
}

async function verifyToken(path: string, token: string): Promise<TokenCheckResult> {
  try {
    const resp = await fetch(path, {
      headers: { Authorization: `Bearer ${token}` },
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

function capabilityToken(accessTokenOnly: boolean): string {
  if (accessTokenOnly) return state.accessToken;
  return state.adminToken || state.accessToken;
}

function capabilityCacheKey(accessTokenOnly: boolean): string {
  return `${accessTokenOnly ? "access" : "auto"}:${capabilityToken(accessTokenOnly)}`;
}

async function fetchCapabilities(token: string): Promise<HealthzResponse | null> {
  try {
    const headers = new Headers();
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

function applyCapabilities(data: HealthzResponse | null): void {
  state = {
    ...state,
    capabilities: data,
    reader: {
      ...state.reader,
      tokenRequired: Boolean(data?.accessTokenRequired),
      indexerConfigured: indexerConfiguredFromHealthz(data),
      adminEnabled: Boolean(data?.adminEnabled),
      browserReaderDisabled: data?.browserReaderEnabled === false,
    },
  };
  emit();
}

export function ensureCapabilities(
  options: CapabilitiesOptions = {},
): Promise<HealthzResponse | null> {
  const accessTokenOnly = Boolean(options.accessTokenOnly);
  lastCapabilitiesRequest = { accessTokenOnly };
  const key = capabilityCacheKey(accessTokenOnly);
  if (capabilitiesCache && capabilitiesCache.key === key) {
    return Promise.resolve(capabilitiesCache.data);
  }
  if (capabilitiesInflight && capabilitiesInflight.key === key) {
    return capabilitiesInflight.promise;
  }
  const requestId = ++capabilitiesRequestSeq;
  const promise = fetchCapabilities(capabilityToken(accessTokenOnly)).then((data) => {
    if (requestId !== capabilitiesRequestSeq) return data;
    capabilitiesInflight = null;
    if (data) {
      capabilitiesCache = { key, data };
    }
    applyCapabilities(data);
    return data;
  });
  capabilitiesInflight = { key, promise };
  return promise;
}

function resetCapabilitiesSnapshot(clearState: boolean): void {
  capabilitiesCache = null;
  capabilitiesInflight = null;
  capabilitiesRequestSeq++;
  if (clearState && state.capabilities !== null) {
    state = { ...state, capabilities: null };
    emit();
  }
}

export function invalidateCapabilities(options: { refetch?: boolean } = {}): void {
  const willRefetch =
    options.refetch !== false &&
    (capabilitiesCache !== null || capabilitiesInflight !== null) &&
    lastCapabilitiesRequest !== null;
  resetCapabilitiesSnapshot(!willRefetch);
  if (willRefetch && lastCapabilitiesRequest) {
    void ensureCapabilities(lastCapabilitiesRequest);
  }
}

function updateReaderState(patch: Partial<SessionReaderState>): void {
  state = { ...state, reader: { ...state.reader, ...patch } };
  emit();
}

export function bootstrapReaderSession(urlToken?: string): Promise<void> {
  if (readerBootstrapPromise) return readerBootstrapPromise;
  const run = (async () => {
    const healthz = await ensureCapabilities({ accessTokenOnly: true });
    if (healthz?.browserReaderEnabled === false) {
      updateReaderState({
        tokenRequired: false,
        authReady: true,
        browserReaderDisabled: true,
        gateOpen: false,
        gateMessage: "",
      });
      return;
    }
    const required = Boolean(healthz?.accessTokenRequired);
    if (!required) {
      updateReaderState({
        tokenRequired: false,
        authReady: true,
        gateOpen: false,
        gateMessage: "",
      });
      return;
    }
    const candidate = (urlToken || "").trim() || getStoredAccessToken();
    if (!candidate) {
      updateReaderState({
        tokenRequired: true,
        authReady: true,
        gateOpen: true,
        gateMessage: ACCESS_TOKEN_REQUIRED_MESSAGE,
      });
      return;
    }
    const result = await verifyAccessToken(candidate);
    if (result === "valid") {
      if (candidate !== getStoredAccessToken()) {
        setStoredAccessToken(candidate);
        await ensureCapabilities({ accessTokenOnly: true });
      }
      updateReaderState({
        tokenRequired: true,
        authReady: true,
        gateOpen: false,
        gateMessage: "",
      });
    } else if (result === "invalid") {
      updateReaderState({
        tokenRequired: true,
        authReady: true,
        gateOpen: true,
        gateMessage: INVALID_ACCESS_TOKEN_MESSAGE,
      });
    } else {
      updateReaderState({
        tokenRequired: true,
        authReady: true,
        gateOpen: true,
        gateMessage: ACCESS_TOKEN_VERIFY_ERROR_MESSAGE,
      });
    }
  })();
  readerBootstrapPromise = run;
  void run.then(
    () => {
      if (readerBootstrapPromise === run) readerBootstrapPromise = null;
    },
    () => {
      if (readerBootstrapPromise === run) readerBootstrapPromise = null;
    },
  );
  return run;
}

export async function saveReaderAccessToken(next: string): Promise<TokenCheckResult> {
  const trimmed = next.trim();
  const result = await verifyAccessToken(trimmed);
  if (result !== "valid") return result;
  setStoredAccessToken(trimmed);
  updateReaderState({
    authReady: true,
    gateOpen: false,
    gateMessage: "",
  });
  return "valid";
}

export function clearReaderAccessToken(): void {
  setStoredAccessToken("");
  if (state.reader.tokenRequired) {
    updateReaderState({
      gateOpen: true,
      gateMessage: ACCESS_TOKEN_REQUIRED_MESSAGE,
    });
  } else {
    updateReaderState({ gateOpen: false, gateMessage: "" });
  }
}

export function resetSessionForTests(): void {
  try {
    localStorage.removeItem(TOKEN_STORAGE_KEY);
    localStorage.removeItem(ACCESS_TOKEN_STORAGE_KEY);
  } catch {
    // Ignore unavailable storage in tests.
  }
  state = {
    adminToken: "",
    accessToken: "",
    authRevision: 0,
    capabilities: null,
    reader: defaultReaderState(),
  };
  capabilitiesCache = null;
  capabilitiesInflight = null;
  capabilitiesRequestSeq++;
  lastCapabilitiesRequest = null;
  readerBootstrapPromise = null;
  sessionListeners.clear();
  unauthorizedListeners.clear();
}

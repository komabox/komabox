// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Loader2 } from "lucide-react";
import {
  fetchHealthz,
  getStoredAccessToken,
  setClientUnauthorizedHandler,
  setStoredAccessToken,
} from "../lib/api";
import { ReaderTokenGate } from "../components/ReaderTokenGate";
import { indexerConfiguredFromHealthz } from "../lib/readerIndexerGate";

const REQUIRED_MESSAGE = "Enter the Komabox access token to continue.";
const INVALID_MESSAGE = "Invalid access token. Enter a valid token to continue.";

export interface ReaderAuthValue {
  accessToken: string;
  tokenRequired: boolean;
  authReady: boolean;
  indexerConfigured: boolean;
  adminEnabled: boolean;
  gateOpen: boolean;
  gateMessage: string;
  canDismissGate: boolean;
  saveToken: (next: string) => void;
  clearToken: () => void;
  openTokenGate: (message?: string) => void;
  closeTokenGate: () => void;
}

const ReaderAuthContext = createContext<ReaderAuthValue | null>(null);

/** Read a legacy ?token= / #token= value from the address bar (scrubbed via router below). */
function readUrlToken(): string {
  try {
    const url = new URL(window.location.href);
    const searchToken = url.searchParams.get("token")?.trim() || "";
    const hashParams = new URLSearchParams(url.hash.replace(/^#/, ""));
    const hashToken = hashParams.get("token")?.trim() || "";
    return searchToken || hashToken;
  } catch {
    return "";
  }
}

export function ReaderAuthProvider({ children }: { children: ReactNode }) {
  const navigate = useNavigate();
  const location = useLocation();
  const [urlToken] = useState(() => readUrlToken());
  const [accessToken, setAccessToken] = useState<string>(() => {
    if (urlToken) {
      setStoredAccessToken(urlToken);
      return urlToken;
    }
    return getStoredAccessToken();
  });
  const [tokenRequired, setTokenRequired] = useState(false);
  const [indexerConfigured, setIndexerConfigured] = useState(true);
  const [adminEnabled, setAdminEnabled] = useState(false);
  const [authReady, setAuthReady] = useState(false);
  const [gateOpen, setGateOpen] = useState(false);
  const [gateMessage, setGateMessage] = useState("");
  const [canDismissGate, setCanDismissGate] = useState(false);

  useEffect(() => {
    setClientUnauthorizedHandler(() => {
      if (!getStoredAccessToken()) return;
      setGateMessage(INVALID_MESSAGE);
      setCanDismissGate(false);
      setGateOpen(true);
    });
    return () => setClientUnauthorizedHandler(null);
  }, []);

  useEffect(() => {
    if (!urlToken) return;
    const searchParams = new URLSearchParams(location.search);
    searchParams.delete("token");
    const hashParams = new URLSearchParams(location.hash.replace(/^#/, ""));
    hashParams.delete("token");
    const nextHash = hashParams.toString();
    navigate(
      {
        pathname: location.pathname,
        search: searchParams.toString(),
        hash: nextHash ? `#${nextHash}` : "",
      },
      { replace: true, state: location.state },
    );
    // Scrub once on mount; the router location must update so later
    // useSearchParams clones cannot reintroduce the token.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    let cancelled = false;
    const hasToken = Boolean(accessToken);
    void fetchHealthz({ accessTokenOnly: true }).then((h) => {
      if (cancelled) return;
      const required = Boolean(h?.accessTokenRequired);
      setTokenRequired(required);
      setIndexerConfigured(indexerConfiguredFromHealthz(h));
      setAdminEnabled(Boolean(h?.adminEnabled));
      if (required && !hasToken) {
        setGateMessage(REQUIRED_MESSAGE);
        setCanDismissGate(false);
        setGateOpen(true);
      }
      setAuthReady(true);
    });
    return () => {
      cancelled = true;
    };
    // Only the initial token decides whether the first gate appears; later saves
    // or clears update the gate state directly.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const saveToken = useCallback((next: string) => {
    const trimmed = next.trim();
    if (!trimmed) return;
    setStoredAccessToken(trimmed);
    setAccessToken(trimmed);
    setGateOpen(false);
    setGateMessage("");
    setCanDismissGate(false);
  }, []);

  const clearToken = useCallback(() => {
    setStoredAccessToken("");
    setAccessToken("");
    if (tokenRequired) {
      setGateMessage(REQUIRED_MESSAGE);
      setCanDismissGate(false);
      setGateOpen(true);
    } else {
      setGateOpen(false);
      setGateMessage("");
      setCanDismissGate(false);
    }
  }, [tokenRequired]);

  const openTokenGate = useCallback((message?: string) => {
    setGateMessage(message ?? "Enter the Komabox access token.");
    setCanDismissGate(true);
    setGateOpen(true);
  }, []);

  const closeTokenGate = useCallback(() => {
    if (!canDismissGate) return;
    setGateOpen(false);
    setGateMessage("");
  }, [canDismissGate]);

  const value = useMemo<ReaderAuthValue>(
    () => ({
      accessToken,
      tokenRequired,
      authReady,
      indexerConfigured,
      adminEnabled,
      gateOpen,
      gateMessage,
      canDismissGate,
      saveToken,
      clearToken,
      openTokenGate,
      closeTokenGate,
    }),
    [
      accessToken,
      tokenRequired,
      authReady,
      indexerConfigured,
      adminEnabled,
      gateOpen,
      gateMessage,
      canDismissGate,
      saveToken,
      clearToken,
      openTokenGate,
      closeTokenGate,
    ],
  );

  let content: ReactNode;
  if (!authReady) {
    content = (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 bg-neutral-950 text-sm text-neutral-400">
        <Loader2 className="h-5 w-5 animate-spin text-brand-400" aria-hidden="true" />
        Checking server…
      </div>
    );
  } else {
    content = (
      <>
        {children}
        {gateOpen && <ReaderTokenGate />}
      </>
    );
  }

  return <ReaderAuthContext.Provider value={value}>{content}</ReaderAuthContext.Provider>;
}

export function useReaderAuth(): ReaderAuthValue {
  const value = useContext(ReaderAuthContext);
  if (!value) {
    throw new Error("useReaderAuth must be used within ReaderAuthProvider");
  }
  return value;
}

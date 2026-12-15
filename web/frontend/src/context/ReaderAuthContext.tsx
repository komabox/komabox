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
  verifyAccessToken,
  type TokenCheckResult,
} from "../lib/api";
import { ReaderTokenGate } from "../components/ReaderTokenGate";
import { indexerConfiguredFromHealthz } from "../lib/readerIndexerGate";

const REQUIRED_MESSAGE = "Enter the Komabox access token to continue.";
const INVALID_MESSAGE = "Invalid access token. Check the token and try again.";
const VERIFY_ERROR_MESSAGE =
  "Could not verify the access token. Check your connection and try again.";

export interface ReaderAuthValue {
  accessToken: string;
  tokenRequired: boolean;
  authReady: boolean;
  indexerConfigured: boolean;
  adminEnabled: boolean;
  gateOpen: boolean;
  gateMessage: string;
  saveToken: (next: string) => Promise<TokenCheckResult>;
  clearToken: () => void;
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
  const [accessToken, setAccessToken] = useState<string>(() => getStoredAccessToken());
  const [tokenRequired, setTokenRequired] = useState(false);
  const [indexerConfigured, setIndexerConfigured] = useState(true);
  const [adminEnabled, setAdminEnabled] = useState(false);
  const [authReady, setAuthReady] = useState(false);
  const [gateOpen, setGateOpen] = useState(false);
  const [gateMessage, setGateMessage] = useState("");

  useEffect(() => {
    setClientUnauthorizedHandler(() => {
      if (!tokenRequired || !getStoredAccessToken()) return;
      setGateMessage(INVALID_MESSAGE);
      setGateOpen(true);
    });
    return () => setClientUnauthorizedHandler(null);
  }, [tokenRequired]);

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
    const run = async () => {
      const h = await fetchHealthz({ accessTokenOnly: true });
      if (cancelled) return;
      const required = Boolean(h?.accessTokenRequired);
      setTokenRequired(required);
      setIndexerConfigured(indexerConfiguredFromHealthz(h));
      setAdminEnabled(Boolean(h?.adminEnabled));
      if (required) {
        const candidate = urlToken || getStoredAccessToken();
        if (!candidate) {
          setGateMessage(REQUIRED_MESSAGE);
          setGateOpen(true);
        } else {
          const result = await verifyAccessToken(candidate);
          if (cancelled) return;
          if (result === "valid") {
            if (candidate !== getStoredAccessToken()) setStoredAccessToken(candidate);
            setAccessToken(candidate);
            setGateOpen(false);
          } else if (result === "invalid") {
            setGateMessage(INVALID_MESSAGE);
            setGateOpen(true);
          } else {
            setGateMessage(VERIFY_ERROR_MESSAGE);
            setGateOpen(true);
          }
        }
      }
      setAuthReady(true);
    };
    void run();
    return () => {
      cancelled = true;
    };
    // Only the initial token decides whether the first gate appears; later saves
    // or clears update the gate state directly.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const saveToken = useCallback(async (next: string): Promise<TokenCheckResult> => {
    const trimmed = next.trim();
    const result = await verifyAccessToken(trimmed);
    if (result !== "valid") return result;
    setStoredAccessToken(trimmed);
    setAccessToken(trimmed);
    setGateOpen(false);
    setGateMessage("");
    return "valid";
  }, []);

  const clearToken = useCallback(() => {
    setStoredAccessToken("");
    setAccessToken("");
    if (tokenRequired) {
      setGateMessage(REQUIRED_MESSAGE);
      setGateOpen(true);
    } else {
      setGateOpen(false);
      setGateMessage("");
    }
  }, [tokenRequired]);

  const value = useMemo<ReaderAuthValue>(
    () => ({
      accessToken,
      tokenRequired,
      authReady,
      indexerConfigured,
      adminEnabled,
      gateOpen,
      gateMessage,
      saveToken,
      clearToken,
    }),
    [
      accessToken,
      tokenRequired,
      authReady,
      indexerConfigured,
      adminEnabled,
      gateOpen,
      gateMessage,
      saveToken,
      clearToken,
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

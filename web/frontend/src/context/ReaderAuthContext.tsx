// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Loader2 } from "lucide-react";
import { BrowserReaderDisabledPage } from "../components/BrowserReaderDisabledPage";
import { TokenDialog } from "../components/TokenDialog";
import {
  ACCESS_TOKEN_REQUIRED_MESSAGE,
  bootstrapReaderSession,
  clearReaderAccessToken,
  getSessionState,
  saveReaderAccessToken,
  subscribeSession,
  tokenErrorMessage,
  type TokenCheckResult,
} from "../lib/session";
import type { HealthzResponse } from "../types/api";

export interface ReaderAuthValue {
  accessToken: string;
  tokenRequired: boolean;
  authReady: boolean;
  indexerConfigured: boolean;
  adminEnabled: boolean;
  capabilities: HealthzResponse | null;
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

function ReaderTokenGateDialog() {
  const { gateMessage, saveToken } = useReaderAuth();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const trimmed = draft.trim();

  const handleSubmit = async () => {
    setBusy(true);
    setError(null);
    const result = await saveToken(trimmed);
    if (result === "valid") return;
    setError(tokenErrorMessage("access", result));
    setBusy(false);
  };

  return (
    <TokenDialog
      title="Access Token Required"
      description={gateMessage || ACCESS_TOKEN_REQUIRED_MESSAGE}
      placeholder="Client access token..."
      value={draft}
      onChange={(next) => {
        setDraft(next);
        setError(null);
      }}
      onSubmit={handleSubmit}
      submitLabel="Unlock"
      submitDisabled={!trimmed}
      busy={busy}
      error={error}
    />
  );
}

export function ReaderAuthProvider({ children }: { children: ReactNode }) {
  const navigate = useNavigate();
  const location = useLocation();
  const session = useSyncExternalStore(subscribeSession, getSessionState, getSessionState);
  const { accessToken, capabilities, reader } = session;
  const {
    tokenRequired,
    authReady,
    indexerConfigured,
    adminEnabled,
    browserReaderDisabled,
    gateOpen,
    gateMessage,
  } = reader;
  const [urlToken] = useState(() => readUrlToken());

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
    void bootstrapReaderSession(urlToken);
    // Only the initial token decides whether the first gate appears; later saves
    // or clears update the gate state directly.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const value = useMemo<ReaderAuthValue>(
    () => ({
      accessToken,
      tokenRequired,
      authReady,
      indexerConfigured,
      adminEnabled,
      capabilities,
      gateOpen,
      gateMessage,
      saveToken: saveReaderAccessToken,
      clearToken: clearReaderAccessToken,
    }),
    [
      accessToken,
      tokenRequired,
      authReady,
      indexerConfigured,
      adminEnabled,
      capabilities,
      gateOpen,
      gateMessage,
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
  } else if (browserReaderDisabled) {
    content = <BrowserReaderDisabledPage adminEnabled={adminEnabled} />;
  } else {
    content = (
      <>
        {children}
        {gateOpen && <ReaderTokenGateDialog />}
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

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { TokenDialog } from "../components/TokenDialog";
import {
  ApiError,
  apiJSON,
  getStoredAccessToken,
  getStoredToken,
  setClientUnauthorizedHandler,
  setStoredAccessToken,
  setStoredToken,
  setUnauthorizedHandler,
  verifyAccessToken,
  verifyAdminToken,
} from "../lib/api";
import { isPublicAdminPath, shouldPromptClientAccessToken } from "../lib/authPrompt";
import type { AdminOverview } from "../types/api";

export interface ToastItem {
  id: number;
  message: string;
  tone: "info" | "success" | "error";
}

export interface ConfirmOptions {
  title: string;
  message: string;
  confirmLabel?: string;
  danger?: boolean;
}

interface AppContextValue {
  token: string;
  accessToken: string;
  authRevision: number;
  saveToken: (next: string) => Promise<void>;
  saveAccessToken: (next: string) => Promise<void>;
  authRequired: boolean;
  adminDisabled: boolean;
  overview: AdminOverview | null;
  overviewUpdatedAt: number;
  overviewError: string | null;
  refreshOverview: () => Promise<boolean>;
  notify: (message: string, tone?: ToastItem["tone"]) => void;
  confirm: (opts: ConfirmOptions) => Promise<boolean>;
}

const AppContext = createContext<AppContextValue | null>(null);

type TokenDialogState = {
  kind: "admin" | "access";
  draft: string;
  busy: boolean;
  error: string | null;
};

export function AppProvider({ children }: { children: React.ReactNode }) {
  const [token, setToken] = useState<string>(() => getStoredToken());
  const [accessToken, setAccessToken] = useState<string>(() => getStoredAccessToken());
  const [authRevision, setAuthRevision] = useState(0);
  const [tokenDialog, setTokenDialog] = useState<TokenDialogState | null>(null);
  const [authRequired, setAuthRequired] = useState(false);
  const [adminDisabled, setAdminDisabled] = useState(false);
  const [overview, setOverview] = useState<AdminOverview | null>(null);
  const [overviewUpdatedAt, setOverviewUpdatedAt] = useState<number>(() => Date.now());
  const [overviewError, setOverviewError] = useState<string | null>(null);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const [confirmState, setConfirmState] = useState<{
    opts: ConfirmOptions;
    resolve: (v: boolean) => void;
  } | null>(null);
  const confirmCancelRef = useRef<HTMLButtonElement | null>(null);
  const confirmOkRef = useRef<HTMLButtonElement | null>(null);

  const notify = useCallback((message: string, tone: ToastItem["tone"] = "info") => {
    const id = Date.now() + Math.floor(Math.random() * 1000);
    setToasts((prev) => [...prev.slice(-3), { id, message, tone }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 3200);
  }, []);

  const refreshOverview = useCallback(async (): Promise<boolean> => {
    const onPublicView = isPublicAdminPath(window.location.pathname);
    try {
      const ov = await apiJSON<AdminOverview>("/admin/api/overview", {
        skipAuthPrompt: onPublicView,
      });
      setOverview(ov);
      setOverviewUpdatedAt(Date.now());
      setOverviewError(null);
      setAuthRequired(false);
      setAdminDisabled(false);
      return true;
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to connect";
      setOverviewError(msg);
      if (err instanceof ApiError && err.status === 403) {
        setOverview(null);
        setAdminDisabled(true);
        setAuthRequired(false);
        setTokenDialog((prev) => (prev?.kind === "admin" ? null : prev));
      } else if (err instanceof ApiError && err.status === 401) {
        setOverview(null);
        setAdminDisabled(false);
        setAuthRequired(true);
      }
      return false;
    }
  }, []);

  const saveToken = useCallback(
    async (next: string): Promise<void> => {
      const trimmed = next.trim();
      setTokenDialog((prev) => (prev ? { ...prev, busy: true, error: null } : prev));
      const result = await verifyAdminToken(trimmed);
      if (result === "valid") {
        setStoredToken(trimmed);
        setToken(trimmed);
        setTokenDialog(null);
        setAuthRequired(false);
        notify("Access token updated", "success");
        const ok = await refreshOverview();
        if (ok) {
          setAuthRevision((n) => n + 1);
        }
        return;
      }
      setTokenDialog((prev) =>
        prev?.kind === "admin"
          ? {
              ...prev,
              busy: false,
              error:
                result === "invalid"
                  ? "Invalid admin key. Check the key and try again."
                  : "Could not verify the admin key. Check your connection and try again.",
            }
          : prev,
      );
    },
    [notify, refreshOverview],
  );

  const saveAccessToken = useCallback(
    async (next: string): Promise<void> => {
      const trimmed = next.trim();
      setTokenDialog((prev) => (prev ? { ...prev, busy: true, error: null } : prev));
      const result = await verifyAccessToken(trimmed);
      if (result === "valid") {
        setStoredAccessToken(trimmed);
        setAccessToken(trimmed);
        setTokenDialog(null);
        setAuthRevision((n) => n + 1);
        notify("Client access token updated", "success");
        return;
      }
      setTokenDialog((prev) =>
        prev?.kind === "access"
          ? {
              ...prev,
              busy: false,
              error:
                result === "invalid"
                  ? "Invalid access token. Check the token and try again."
                  : "Could not verify the access token. Check your connection and try again.",
            }
          : prev,
      );
    },
    [notify],
  );

  const confirm = useCallback((opts: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      setConfirmState({ opts, resolve });
    });
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      setAuthRequired(true);
      setTokenDialog((prev) =>
        prev?.kind === "admin"
          ? prev
          : { kind: "admin", draft: getStoredToken(), busy: false, error: null },
      );
    });
    setClientUnauthorizedHandler(() => {
      // On admin routes, defer to the admin key prompt until an admin key is stored.
      if (!shouldPromptClientAccessToken(window.location.pathname, Boolean(getStoredToken()))) {
        return;
      }
      setTokenDialog(
        (prev) =>
          prev ?? { kind: "access", draft: getStoredAccessToken(), busy: false, error: null },
      );
    });
    return () => {
      setUnauthorizedHandler(null);
      setClientUnauthorizedHandler(null);
    };
  }, []);

  useEffect(() => {
    void refreshOverview();
    if (adminDisabled) return;
    const id = window.setInterval(() => {
      void refreshOverview();
    }, 15000);
    return () => window.clearInterval(id);
  }, [refreshOverview, adminDisabled]);

  const closeConfirm = useCallback(
    (result: boolean) => {
      if (confirmState) {
        confirmState.resolve(result);
        setConfirmState(null);
      }
    },
    [confirmState],
  );

  useEffect(() => {
    if (!confirmState) return;

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        closeConfirm(false);
      } else if (e.key === "Enter") {
        e.preventDefault();
        e.stopPropagation();
        if (document.activeElement === confirmCancelRef.current) {
          closeConfirm(false);
        } else {
          closeConfirm(true);
        }
      }
    };

    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [confirmState, closeConfirm]);

  useEffect(() => {
    if (confirmState) {
      confirmOkRef.current?.focus();
    }
  }, [confirmState]);

  return (
    <AppContext.Provider
      value={{
        token,
        accessToken,
        authRevision,
        saveToken,
        saveAccessToken,
        authRequired,
        adminDisabled,
        overview,
        overviewUpdatedAt,
        overviewError,
        refreshOverview,
        notify,
        confirm,
      }}
    >
      {children}

      {/* Toast stack */}
      <div className="fixed bottom-4 right-4 z-50 flex flex-col gap-2 max-w-sm">
        {toasts.map((t) => (
          <div
            key={t.id}
            className={`rounded-lg border px-3.5 py-2.5 text-sm shadow-lg backdrop-blur transition-all ${
              t.tone === "error"
                ? "border-red-500/50 bg-red-950/90 text-red-200"
                : t.tone === "success"
                  ? "border-emerald-500/50 bg-emerald-950/90 text-emerald-200"
                  : "border-brand-500/40 bg-neutral-900/95 text-neutral-100"
            }`}
          >
            {t.message}
          </div>
        ))}
      </div>

      {/* Admin Key Modal */}
      {tokenDialog?.kind === "admin" && (
        <TokenDialog
          title="Admin Authentication"
          description={
            <>
              Enter the <code className="text-brand-300">KOMABOX_ADMIN_KEY</code> to unlock the
              admin dashboard.
            </>
          }
          placeholder="Bearer token..."
          value={tokenDialog.draft}
          onChange={(draft) =>
            setTokenDialog((prev) => (prev ? { ...prev, draft, error: null } : prev))
          }
          onSubmit={() => saveToken(tokenDialog.draft)}
          submitDisabled={!tokenDialog.draft.trim()}
          busy={tokenDialog.busy}
          error={tokenDialog.error}
        />
      )}

      {/* Client Access Token Modal */}
      {tokenDialog?.kind === "access" && (
        <TokenDialog
          title="Access Token Required"
          description={
            <>
              Enter your <code className="text-brand-300">KOMABOX_ACCESS_TOKEN</code> to access
              browse, series, and reader endpoints.
            </>
          }
          placeholder="Client access token..."
          value={tokenDialog.draft}
          onChange={(draft) =>
            setTokenDialog((prev) => (prev ? { ...prev, draft, error: null } : prev))
          }
          onSubmit={() => saveAccessToken(tokenDialog.draft)}
          submitDisabled={!tokenDialog.draft.trim()}
          busy={tokenDialog.busy}
          error={tokenDialog.error}
        />
      )}

      {/* Confirm Modal */}
      {confirmState && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-[2px] motion-safe:animate-dialog-backdrop"
          onClick={(e) => {
            if (e.target === e.currentTarget) closeConfirm(false);
          }}
        >
          <div
            role="dialog"
            aria-modal="true"
            className="w-full max-w-md rounded-xl border border-neutral-700 bg-neutral-900 p-5 shadow-2xl motion-safe:animate-dialog-panel"
          >
            <h3 className="text-base font-semibold text-neutral-100">{confirmState.opts.title}</h3>
            <p className="mt-2 text-sm text-neutral-300">{confirmState.opts.message}</p>
            <div className="mt-4 flex justify-end gap-2">
              <button
                ref={confirmCancelRef}
                type="button"
                onClick={() => closeConfirm(false)}
                className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-700"
              >
                Cancel
              </button>
              <button
                ref={confirmOkRef}
                type="button"
                onClick={() => closeConfirm(true)}
                className={`rounded-lg px-3.5 py-1.5 text-sm font-medium text-white ${
                  confirmState.opts.danger
                    ? "bg-red-600 hover:bg-red-500"
                    : "bg-brand-600 hover:bg-brand-500"
                }`}
              >
                {confirmState.opts.confirmLabel || "Confirm"}
              </button>
            </div>
          </div>
        </div>
      )}
    </AppContext.Provider>
  );
}

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error("useApp must be used inside AppProvider");
  return ctx;
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import {
  ApiError,
  apiJSON,
  getStoredAccessToken,
  getStoredToken,
  setClientUnauthorizedHandler,
  setStoredAccessToken,
  setStoredToken,
  setUnauthorizedHandler,
} from "../lib/api";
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
  saveToken: (next: string) => Promise<boolean>;
  saveAccessToken: (next: string) => Promise<boolean>;
  openTokenModal: () => void;
  openAccessTokenModal: () => void;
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

export function AppProvider({ children }: { children: React.ReactNode }) {
  const [token, setToken] = useState<string>(() => getStoredToken());
  const [accessToken, setAccessToken] = useState<string>(() => getStoredAccessToken());
  const [authRevision, setAuthRevision] = useState(0);
  const [tokenModalOpen, setTokenModalOpen] = useState(false);
  const [tokenDraft, setTokenDraft] = useState("");
  const [accessTokenModalOpen, setAccessTokenModalOpen] = useState(false);
  const [accessTokenDraft, setAccessTokenDraft] = useState("");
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
    const onPublicView =
      window.location.pathname.startsWith("/admin/series/") ||
      window.location.pathname.startsWith("/admin/reader/");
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
      setOverview(null);
      setOverviewError(msg);
      if (err instanceof ApiError && err.status === 403) {
        setAdminDisabled(true);
        setAuthRequired(false);
        setTokenModalOpen(false);
      } else if (err instanceof ApiError && err.status === 401) {
        setAdminDisabled(false);
        setAuthRequired(true);
      }
      return false;
    }
  }, []);

  const saveToken = useCallback(
    async (next: string): Promise<boolean> => {
      const trimmed = next.trim();
      setStoredToken(trimmed);
      setToken(trimmed);
      setTokenModalOpen(false);
      setAuthRequired(false);
      const ok = await refreshOverview();
      if (ok) {
        setAuthRevision((n) => n + 1);
      }
      return ok;
    },
    [refreshOverview],
  );

  const openTokenModal = useCallback(() => {
    setTokenDraft(getStoredToken());
    setTokenModalOpen(true);
  }, []);

  const saveAccessToken = useCallback(async (next: string): Promise<boolean> => {
    const trimmed = next.trim();
    setStoredAccessToken(trimmed);
    setAccessToken(trimmed);
    setAccessTokenModalOpen(false);
    if (!trimmed) {
      setAuthRevision((n) => n + 1);
      return true;
    }
    try {
      await apiJSON("/api/v1/browse?page=1", { skipAuthPrompt: true });
      setAuthRevision((n) => n + 1);
      return true;
    } catch {
      return false;
    }
  }, []);

  const openAccessTokenModal = useCallback(() => {
    setAccessTokenDraft(getStoredAccessToken());
    setAccessTokenModalOpen(true);
  }, []);

  const confirm = useCallback((opts: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      setConfirmState({ opts, resolve });
    });
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      setAuthRequired(true);
      setTokenDraft(getStoredToken());
      setTokenModalOpen(true);
    });
    setClientUnauthorizedHandler(() => {
      const onPublicView =
        window.location.pathname.startsWith("/admin/series/") ||
        window.location.pathname.startsWith("/admin/reader/");
      // On admin routes, defer to the admin key prompt until an admin key is stored.
      if (!onPublicView && !getStoredToken()) {
        return;
      }
      setAccessTokenDraft(getStoredAccessToken());
      setAccessTokenModalOpen(true);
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
    if (!confirmState && !tokenModalOpen && !accessTokenModalOpen) return;

    const onKeyDown = (e: KeyboardEvent) => {
      if (confirmState) {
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
        return;
      }

      if (tokenModalOpen && e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setTokenModalOpen(false);
      }
      if (accessTokenModalOpen && e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        setAccessTokenModalOpen(false);
      }
    };

    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [confirmState, tokenModalOpen, accessTokenModalOpen, closeConfirm]);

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
        openTokenModal,
        openAccessTokenModal,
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

      {/* Access Token Modal */}
      {tokenModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-[2px] motion-safe:animate-dialog-backdrop"
          onClick={(e) => {
            if (e.target === e.currentTarget) setTokenModalOpen(false);
          }}
        >
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              const ok = await saveToken(tokenDraft);
              if (ok) {
                notify("Access token updated", "success");
              } else {
                notify("Invalid access token", "error");
              }
            }}
            className="w-full max-w-md rounded-xl border border-neutral-700 bg-neutral-900 p-5 shadow-2xl motion-safe:animate-dialog-panel"
          >
            <h3 className="text-base font-semibold text-neutral-100">
              {authRequired ? "Admin Authentication Required" : "Admin Key"}
            </h3>
            <p className="mt-1 text-xs text-neutral-400">
              Enter your <code className="text-brand-300">KOMABOX_ADMIN_KEY</code> to unlock the
              admin dashboard (leave blank to clear).
            </p>
            <input
              type="password"
              autoFocus
              value={tokenDraft}
              onChange={(e) => setTokenDraft(e.target.value)}
              placeholder="Bearer token..."
              className="mt-3 w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
            />
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setTokenModalOpen(false)}
                className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-700"
              >
                Cancel
              </button>
              <button
                type="submit"
                className="rounded-lg bg-brand-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-brand-500"
              >
                Save Token
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Client Access Token Modal */}
      {accessTokenModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-[2px] motion-safe:animate-dialog-backdrop"
          onClick={(e) => {
            if (e.target === e.currentTarget) setAccessTokenModalOpen(false);
          }}
        >
          <form
            onSubmit={async (e) => {
              e.preventDefault();
              const ok = await saveAccessToken(accessTokenDraft);
              if (ok) {
                notify("Client access token updated", "success");
              } else {
                notify("Invalid client access token", "error");
              }
            }}
            className="w-full max-w-md rounded-xl border border-neutral-700 bg-neutral-900 p-5 shadow-2xl motion-safe:animate-dialog-panel"
          >
            <h3 className="text-base font-semibold text-neutral-100">
              Client Access Token Required
            </h3>
            <p className="mt-1 text-xs text-neutral-400">
              Enter your <code className="text-brand-300">KOMABOX_ACCESS_TOKEN</code> to access
              browse, series, and reader endpoints (leave blank to clear).
            </p>
            <input
              type="password"
              autoFocus
              value={accessTokenDraft}
              onChange={(e) => setAccessTokenDraft(e.target.value)}
              placeholder="Client access token..."
              className="mt-3 w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
            />
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setAccessTokenModalOpen(false)}
                className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-sm text-neutral-200 hover:bg-neutral-700"
              >
                Cancel
              </button>
              <button
                type="submit"
                className="rounded-lg bg-brand-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-brand-500"
              >
                Save Token
              </button>
            </div>
          </form>
        </div>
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

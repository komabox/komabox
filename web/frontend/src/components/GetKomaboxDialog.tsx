// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useMemo, useState } from "react";
import { Check, Copy, Download, ExternalLink, RefreshCw, Smartphone, X } from "lucide-react";
import { apiJSON, DEFAULT_PAGE_CACHE_TTL_MS } from "../lib/api";
import { copyToClipboard } from "../lib/clipboard";
import { isIosDevice } from "../lib/pwa";
import { formatRepoLabel, getRepoDirectAdd } from "../lib/repos";
import type { PwaInstallState } from "../lib/usePwaInstall";
import { ServerUrlRow } from "./ServerUrlRow";

interface GetKomaboxDialogProps {
  open: boolean;
  onClose: () => void;
  initialSection?: "all" | "clients";
  install: PwaInstallState;
}

export function GetKomaboxDialog({
  open,
  onClose,
  initialSection = "all",
  install,
}: GetKomaboxDialogProps) {
  const [repos, setRepos] = useState<Record<string, string>>({});
  const [serverUrl, setServerUrl] = useState("");
  const [loadingRepos, setLoadingRepos] = useState(false);
  const [reposError, setReposError] = useState<string | null>(null);
  const [copiedClient, setCopiedClient] = useState<string | null>(null);
  const [retryNonce, setRetryNonce] = useState(0);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [open, onClose]);

  useEffect(() => {
    if (!open) {
      setCopiedClient(null);
      return;
    }
    let cancelled = false;
    setLoadingRepos(true);
    setReposError(null);
    apiJSON<{ repos: Record<string, string>; serverUrl?: string }>("/api/v1/repos", {
      accessTokenOnly: true,
      cacheTtlMs: DEFAULT_PAGE_CACHE_TTL_MS,
      bypassCache: retryNonce > 0,
    })
      .then((res) => {
        if (!cancelled) {
          setRepos(res.repos || {});
          setServerUrl(res.serverUrl || "");
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setReposError(err instanceof Error ? err.message : "Failed to load repositories");
        }
      })
      .finally(() => {
        if (!cancelled) setLoadingRepos(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, retryNonce]);

  const repoEntries = useMemo(
    () => Object.entries(repos).sort(([a], [b]) => a.localeCompare(b)),
    [repos],
  );

  if (!open) return null;

  const showInstall = !install.installed && initialSection !== "clients";
  const ios = isIosDevice(navigator.userAgent, navigator.maxTouchPoints);

  const handleCopy = async (client: string, url: string) => {
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopiedClient(client);
      window.setTimeout(() => {
        setCopiedClient((current) => (current === client ? null : current));
      }, 1800);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-[2px] motion-safe:animate-dialog-backdrop"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="get-komabox-title"
        className="max-h-[90vh] w-full max-w-lg overflow-y-auto rounded-xl border border-neutral-700 bg-neutral-900 p-5 shadow-2xl motion-safe:animate-dialog-panel"
      >
        <div className="flex items-start justify-between gap-3">
          <div>
            <h3 id="get-komabox-title" className="text-base font-semibold text-neutral-100">
              Get Komabox
            </h3>
            <p className="mt-0.5 text-xs text-neutral-400">
              Install the web app or connect your manga client.
            </p>
          </div>
          <button
            type="button"
            aria-label="Close dialog"
            onClick={onClose}
            className="rounded-md p-1 text-neutral-400 hover:bg-neutral-800 hover:text-neutral-200"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {showInstall && (
          <section className="mt-4 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3.5">
            <div className="flex items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <Download className="h-4 w-4 text-brand-400" />
                <h4 className="text-sm font-semibold text-neutral-100">Install web app</h4>
              </div>
              {install.canPrompt && (
                <button
                  type="button"
                  onClick={() => void install.promptInstall()}
                  className="inline-flex shrink-0 items-center rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
                >
                  Install
                </button>
              )}
            </div>
            {!install.canPrompt && (
              <div className="mt-2 text-xs leading-relaxed text-neutral-300">
                {ios ? (
                  <p>Tap Share, then Add to Home Screen.</p>
                ) : (
                  <p>Use your browser&rsquo;s Install app / Add to Home Screen menu.</p>
                )}
              </div>
            )}
          </section>
        )}

        <section className="mt-4">
          <div className="flex items-center gap-2">
            <Smartphone className="h-4 w-4 text-emerald-400" />
            <h4 className="text-sm font-semibold text-neutral-100">Connect a client</h4>
          </div>
          <p className="mt-1 text-xs text-neutral-400">
            Add the repository URL in Mihon, Aidoku, or Paperback, then set your server URL in the
            extension settings.
          </p>

          {serverUrl && <ServerUrlRow url={serverUrl} className="mt-3" />}

          {loadingRepos ? (
            <p className="mt-3 text-xs text-neutral-500">Loading repositories...</p>
          ) : reposError ? (
            <div className="mt-3 flex items-center gap-2 text-xs text-red-300">
              <span>{reposError}</span>
              <button
                type="button"
                onClick={() => setRetryNonce((n) => n + 1)}
                className="inline-flex items-center gap-1 rounded-md border border-red-500/40 bg-red-900/30 px-2 py-1 text-red-100 hover:bg-red-900/50"
              >
                <RefreshCw className="h-3 w-3" />
                Retry
              </button>
            </div>
          ) : repoEntries.length === 0 ? (
            <p className="mt-3 text-xs text-neutral-500">No extension repositories configured.</p>
          ) : (
            <div className="mt-3 space-y-2">
              {repoEntries.map(([client, url]) => {
                const label = formatRepoLabel(client);
                const directAdd = getRepoDirectAdd(client, url);
                const copied = copiedClient === client;
                return (
                  <div
                    key={client}
                    className="flex items-center justify-between gap-2 rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2"
                  >
                    <div className="min-w-0">
                      <div className="text-xs font-semibold text-neutral-200">{label}</div>
                      <div className="truncate font-mono text-[11px] text-neutral-500">{url}</div>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {directAdd && (
                        <a
                          href={directAdd.href}
                          className="inline-flex items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
                          title={directAdd.label}
                          aria-label={directAdd.label}
                        >
                          <ExternalLink className="h-3.5 w-3.5" />
                        </a>
                      )}
                      <button
                        type="button"
                        onClick={() => void handleCopy(client, url)}
                        className="inline-flex items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
                        title={`Copy ${label} repo URL`}
                        aria-label={`Copy ${label} repo URL`}
                      >
                        {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      </div>
    </div>
  );
}

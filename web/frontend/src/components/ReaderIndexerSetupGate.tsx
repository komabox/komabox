// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Link } from "react-router-dom";
import { AlertTriangle, ArrowRight, Globe } from "lucide-react";
import { readerIndexerGateMode } from "../lib/readerIndexerGate";

export function ReaderIndexerSetupGate({ adminEnabled }: { adminEnabled: boolean }) {
  const mode = readerIndexerGateMode(adminEnabled);

  return (
    <div className="flex min-h-[calc(100vh-140px)] items-center justify-center px-2 py-10">
      <div className="flex w-full max-w-[520px] flex-col items-center gap-5 text-center">
        <div className="flex h-16 w-16 items-center justify-center rounded-2xl border border-amber-500/30 bg-amber-500/10 text-amber-300">
          {mode === "admin" ? (
            <Globe className="h-[30px] w-[30px]" aria-hidden="true" />
          ) : (
            <AlertTriangle className="h-[30px] w-[30px]" aria-hidden="true" />
          )}
        </div>
        <h1 className="text-2xl font-bold tracking-tight text-neutral-100">
          Indexer not configured
        </h1>
        {mode === "admin" ? (
          <>
            <p className="max-w-[440px] text-sm leading-relaxed text-neutral-400">
              This server doesn't have an indexer set up yet. Configure one in the Admin Dashboard
              to start browsing and searching manga.
            </p>
            <Link
              to="/admin/setup"
              className="inline-flex items-center gap-2 rounded-[10px] bg-brand-600 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-brand-500"
            >
              Open Admin Setup
              <ArrowRight className="h-4 w-4" aria-hidden="true" />
            </Link>
          </>
        ) : (
          <>
            <p className="max-w-[440px] text-sm leading-relaxed text-neutral-400">
              This server doesn't have an indexer set up yet. Set{" "}
              <code className="font-mono text-[0.92em] text-brand-300">KOMABOX_NYAA_URL</code> in
              your <code className="font-mono text-[0.92em] text-brand-300">.env</code> file and
              restart the server to enable browsing and search.
            </p>
            <div className="w-full max-w-[460px] overflow-hidden rounded-[10px] border border-neutral-800 bg-neutral-900 text-left">
              <div className="border-b border-neutral-800 px-3 py-2 text-[11px] font-semibold uppercase tracking-wider text-neutral-500">
                .env
              </div>
              <pre className="m-0 overflow-x-auto px-3.5 py-3 font-mono text-xs leading-relaxed text-neutral-200">
                <span className="text-brand-300">KOMABOX_NYAA_URL</span>=
                <span className="text-amber-300">https://mirror.example.test</span>
              </pre>
            </div>
          </>
        )}
      </div>
    </div>
  );
}

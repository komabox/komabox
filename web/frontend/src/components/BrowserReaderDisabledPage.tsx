// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { Link } from "react-router-dom";
import { ArrowRight, BookOpen } from "lucide-react";

export function BrowserReaderDisabledPage({ adminEnabled }: { adminEnabled: boolean }) {
  return (
    <div className="flex min-h-screen items-center justify-center bg-neutral-950 px-4 py-10 text-neutral-100">
      <div className="flex w-full max-w-[520px] flex-col items-center gap-5 text-center">
        <div className="flex h-16 w-16 items-center justify-center rounded-2xl border border-neutral-700 bg-neutral-900 text-neutral-300">
          <BookOpen className="h-[30px] w-[30px]" aria-hidden="true" />
        </div>
        <h1 className="text-2xl font-bold tracking-tight text-neutral-100">
          Browser reader disabled
        </h1>
        <p className="max-w-[440px] text-sm leading-relaxed text-neutral-400">
          The browser reader is disabled on this server. Use a client app to read your library.
        </p>
        {adminEnabled && (
          <Link
            to="/admin"
            className="inline-flex items-center gap-2 rounded-[10px] bg-brand-600 px-4 py-2.5 text-sm font-semibold text-white transition-colors hover:bg-brand-500"
          >
            Open Admin Dashboard
            <ArrowRight className="h-4 w-4" aria-hidden="true" />
          </Link>
        )}
      </div>
    </div>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { AlertTriangle } from "lucide-react";

export function OnDemandHideWarning() {
  return (
    <div
      role="alert"
      className="flex items-start gap-2.5 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-xs leading-relaxed text-amber-200"
    >
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-400" />
      <span>
        Your Default Uncached Policy is set to <strong className="font-semibold text-amber-100">Hide Uncached</strong>.
        Because on-demand probe providers cannot check cache status while browsing, unprobed
        releases will be <strong className="font-semibold text-amber-100">hidden</strong> unless you
        also enable a bulk cache-check provider or switch your policy to{" "}
        <strong className="font-semibold text-amber-100">P2P Fallback</strong> or{" "}
        <strong className="font-semibold text-amber-100">Debrid-Only</strong>.
      </span>
    </div>
  );
}

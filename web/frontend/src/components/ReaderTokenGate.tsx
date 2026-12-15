// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { KeyRound } from "lucide-react";
import { useReaderAuth } from "../context/ReaderAuthContext";

export function ReaderTokenGate() {
  const { gateMessage, canDismissGate, saveToken, closeTokenGate } = useReaderAuth();
  const [draft, setDraft] = useState("");
  const trimmed = draft.trim();

  return (
    <div className="flex min-h-screen items-center justify-center bg-neutral-950 p-4 text-neutral-100">
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!trimmed) return;
          saveToken(trimmed);
        }}
        className="w-full max-w-md space-y-4 rounded-xl border border-neutral-800 bg-neutral-900/90 p-6 shadow-2xl"
      >
        <div className="flex items-center gap-3">
          <img src="/favicon.svg" alt="Komabox" className="h-8 w-8 shrink-0" />
          <div>
            <h1 className="text-base font-semibold text-neutral-100">Access token required</h1>
            <p className="text-xs text-neutral-400">Komabox Reader</p>
          </div>
        </div>
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-950/20 p-3 text-xs text-amber-200">
          <KeyRound className="mt-0.5 h-4 w-4 shrink-0" />
          <span>{gateMessage || "Enter the Komabox access token to continue."}</span>
        </div>
        <input
          type="password"
          autoFocus
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          placeholder="Enter KOMABOX_ACCESS_TOKEN"
          aria-label="Access token"
          className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
        />
        <div className="flex items-center justify-end gap-2">
          {canDismissGate && (
            <button
              type="button"
              onClick={closeTokenGate}
              className="rounded-lg border border-neutral-700 bg-neutral-800 px-4 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
            >
              Cancel
            </button>
          )}
          <button
            type="submit"
            disabled={!trimmed}
            className="rounded-lg bg-brand-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:cursor-not-allowed disabled:opacity-50"
          >
            Unlock
          </button>
        </div>
      </form>
    </div>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ReactNode } from "react";

interface TokenDialogProps {
  title: string;
  description: ReactNode;
  placeholder: string;
  value: string;
  onChange: (next: string) => void;
  onSubmit: () => void | Promise<void>;
  submitLabel?: string;
  submitDisabled?: boolean;
  busy?: boolean;
  error?: string | null;
}

export function TokenDialog({
  title,
  description,
  placeholder,
  value,
  onChange,
  onSubmit,
  submitLabel = "Save Token",
  submitDisabled = false,
  busy = false,
  error = null,
}: TokenDialogProps) {
  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-[2px] motion-safe:animate-dialog-backdrop"
      aria-busy={busy}
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (busy || submitDisabled) return;
          void onSubmit();
        }}
        className="w-full max-w-md rounded-xl border border-neutral-700 bg-neutral-900 p-5 shadow-2xl motion-safe:animate-dialog-panel"
      >
        <h3 className="text-base font-semibold text-neutral-100">{title}</h3>
        <p className="mt-1 text-xs text-neutral-400">{description}</p>
        <input
          type="password"
          autoFocus
          disabled={busy}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={placeholder}
          className="mt-3 w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500 disabled:opacity-60"
        />
        {error && (
          <p className="mt-2 text-xs text-red-300" role="alert">
            {error}
          </p>
        )}
        <div className="mt-4 flex justify-end gap-2">
          <button
            type="submit"
            disabled={busy || submitDisabled}
            className="rounded-lg bg-brand-600 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-brand-500 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {busy ? "Verifying…" : submitLabel}
          </button>
        </div>
      </form>
    </div>
  );
}

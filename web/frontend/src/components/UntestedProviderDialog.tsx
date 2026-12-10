// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect } from "react";
import { ExternalLink, Info, X } from "lucide-react";
import type { DebridServiceView } from "../types/api";

interface UntestedProviderBadgeProps {
  onClick: () => void;
}

export function UntestedProviderBadge({ onClick }: UntestedProviderBadgeProps) {
  return (
    <button
      type="button"
      onClick={onClick}
      title="Click for details about this untested provider"
      className="inline-flex cursor-pointer items-center gap-1 rounded-full border border-amber-500/35 bg-amber-500/10 px-2 py-0.5 text-[11px] font-medium text-amber-300 transition-colors hover:border-amber-400/60 hover:bg-amber-500/20"
    >
      <Info className="h-3 w-3" />
      Untested
    </button>
  );
}

interface UntestedProviderDialogProps {
  service: DebridServiceView | null;
  onClose: () => void;
}

export function UntestedProviderDialog({ service, onClose }: UntestedProviderDialogProps) {
  useEffect(() => {
    if (!service) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [service, onClose]);

  if (!service) return null;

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
        aria-labelledby="untested-provider-title"
        className="w-full max-w-lg rounded-xl border border-neutral-700 bg-neutral-900 p-6 shadow-2xl motion-safe:animate-dialog-panel"
      >
        <div className="flex items-start justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <Info className="h-5 w-5 shrink-0 text-amber-400" />
            <h3
              id="untested-provider-title"
              className="text-lg font-semibold text-neutral-100"
            >
              Untested Provider — {service.name}
            </h3>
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

        <div className="mt-4 space-y-3 text-sm leading-relaxed text-neutral-300">
          <p>
            {service.name} was implemented from its official API documentation, but has not yet
            been tested against a live account.
          </p>
          <p>
            If you already have an account, please report whether it works (or any issues you run
            into) on the GitHub Issues page.
          </p>
          <p>
            You can also support testing on Ko-fi (leave a note mentioning{" "}
            <span className="font-medium text-neutral-100">{service.name}</span>) so a subscription
            can be purchased to test and maintain this provider directly.
          </p>
        </div>

        <div className="mt-5 flex flex-wrap gap-2.5">
          <a
            href="https://github.com/komabox/komabox/issues"
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3.5 py-2 text-sm font-medium text-neutral-100 hover:border-neutral-500"
          >
            GitHub Issues
            <ExternalLink className="h-4 w-4" />
          </a>
          <a
            href="https://ko-fi.com/erid3"
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 rounded-lg border border-[#719CDF] bg-[#719CDF] px-3.5 py-2 text-sm font-medium text-white transition-colors hover:border-[#5f8dd5] hover:bg-[#5f8dd5]"
          >
            <img
              src="https://storage.ko-fi.com/cdn/brandasset/v2/kofi_symbol.png"
              alt=""
              className="h-4 w-4 object-contain"
            />
            Support on Ko-fi
            <ExternalLink className="h-4 w-4" />
          </a>
        </div>

        <div className="mt-5 flex justify-end border-t border-neutral-800 pt-3.5">
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3.5 py-2 text-sm text-neutral-200 hover:border-neutral-500"
          >
            Close
          </button>
        </div>
      </div>
    </div>
  );
}

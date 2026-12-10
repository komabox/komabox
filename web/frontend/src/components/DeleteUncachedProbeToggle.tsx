// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { SETTINGS_COPY } from "../lib/settingsCopy";

interface DeleteUncachedProbeToggleProps {
  checked: boolean;
  disabled?: boolean;
  onToggle: () => void;
}

export function DeleteUncachedProbeToggle({
  checked,
  disabled = false,
  onToggle,
}: DeleteUncachedProbeToggleProps) {
  return (
    <div className="flex items-center justify-between gap-4 rounded-xl border border-neutral-800 bg-neutral-900/80 px-4 py-3">
      <div className="min-w-0">
        <div className="text-xs font-medium text-neutral-100">
          {SETTINGS_COPY.debridProbeGroup.deleteUncachedProbe.label}
        </div>
        <p className="mt-0.5 text-[11px] text-neutral-400">
          {SETTINGS_COPY.debridProbeGroup.deleteUncachedProbe.description}
        </p>
      </div>
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={onToggle}
        className={`relative inline-flex h-6 w-11 shrink-0 items-center rounded-full transition-colors disabled:opacity-50 ${
          checked ? "bg-brand-600" : "bg-neutral-700"
        }`}
      >
        <span
          className={`inline-block h-4 w-4 transform rounded-full bg-white transition-transform ${
            checked ? "translate-x-6" : "translate-x-1"
          }`}
        />
      </button>
    </div>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { ReactNode } from "react";
import { Loader2, Save } from "lucide-react";
import { hasCredentialDraft } from "../lib/debridEditor";
import type { DebridServiceView, ServiceTestResult } from "../types/api";
import { DebridCredentialFields } from "./DebridCredentialFields";

export interface DebridServiceFormProps {
  service: DebridServiceView;
  draft: Record<string, string>;
  visibleSecrets: Record<string, boolean>;
  testResult?: ServiceTestResult;
  busy: boolean;
  testing: boolean;
  saveDisabled?: boolean;
  saveLabel: string;
  savingLabel: string;
  className: string;
  onSubmit: () => void;
  onVerify: () => void;
  onFieldChange: (fieldKey: string, value: string) => void;
  onToggleSecret: (fieldKey: string) => void;
  notice?: ReactNode;
  leadingActions?: ReactNode;
  trailingActions?: ReactNode;
}

export function DebridServiceForm({
  service,
  draft,
  visibleSecrets,
  testResult,
  busy,
  testing,
  saveDisabled,
  saveLabel,
  savingLabel,
  className,
  onSubmit,
  onVerify,
  onFieldChange,
  onToggleSecret,
  notice,
  leadingActions,
  trailingActions,
}: DebridServiceFormProps) {
  const hasDraft = hasCredentialDraft(service, draft);
  const verifyDisabled = testing || busy || (!service.configured && !hasDraft);
  const isSaveDisabled = saveDisabled ?? (busy || !hasDraft);
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        onSubmit();
      }}
      className={className}
    >
      <DebridCredentialFields
        service={service}
        draft={draft}
        visibleSecrets={visibleSecrets}
        testResult={testResult}
        onFieldChange={onFieldChange}
        onToggleSecret={onToggleSecret}
      />
      {notice}
      <div className="flex flex-wrap items-center justify-between gap-2">
        {leadingActions ?? <span />}
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={verifyDisabled}
            onClick={onVerify}
            className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
          >
            {testing ? (
              <>
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Checking...
              </>
            ) : (
              "Verify"
            )}
          </button>
          {trailingActions}
          <button
            type="submit"
            disabled={isSaveDisabled}
            className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
          >
            <Save className="h-3.5 w-3.5" />
            {busy ? savingLabel : saveLabel}
          </button>
        </div>
      </div>
    </form>
  );
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { AlertCircle, CheckCircle2, ExternalLink, Eye, EyeOff } from "lucide-react";
import type { DebridServiceView, ServiceTestResult } from "../types/api";

interface DebridCredentialFieldsProps {
  service: DebridServiceView;
  draft: Record<string, string>;
  visibleSecrets: Record<string, boolean>;
  testResult?: ServiceTestResult;
  onFieldChange: (fieldKey: string, value: string) => void;
  onToggleSecret: (fieldKey: string) => void;
}

export function DebridCredentialFields({
  service,
  draft,
  visibleSecrets,
  testResult,
  onFieldChange,
  onToggleSecret,
}: DebridCredentialFieldsProps) {
  return (
    <div className="space-y-3">
      {service.fields.map((field, fieldIdx) => {
        const visKey = `${service.id}:${field.key}`;
        const isShown = Boolean(visibleSecrets[visKey]);
        const maskedVal = service.maskedCredentials?.[field.key];
        const draftVal = draft[field.key] || "";

        return (
          <div key={field.key} className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label htmlFor={visKey} className="text-xs font-medium text-neutral-300">
                {field.label}
              </label>
              {fieldIdx === 0 && service.keyUrl && (
                <a
                  href={service.keyUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1 text-[11px] text-brand-400 hover:text-brand-300"
                >
                  Get {field.label}
                  <ExternalLink className="h-3 w-3" />
                </a>
              )}
            </div>

            <div className="relative flex items-center">
              <input
                id={visKey}
                type={field.secret && !isShown ? "password" : "text"}
                value={draftVal}
                onChange={(e) => onFieldChange(field.key, e.target.value)}
                placeholder={
                  maskedVal
                    ? `Configured (${maskedVal}) — enter new value to replace`
                    : field.placeholder
                }
                className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-3 pr-10 text-sm text-neutral-100 outline-none focus:border-brand-500"
              />
              {field.secret && (
                <button
                  type="button"
                  onClick={() => onToggleSecret(field.key)}
                  aria-label={isShown ? `Hide ${field.label}` : `Show ${field.label}`}
                  className="absolute right-2.5 rounded p-1 text-neutral-400 hover:text-neutral-200"
                >
                  {isShown ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                </button>
              )}
            </div>
          </div>
        );
      })}

      {testResult && (
        <div
          className={`flex items-start gap-1.5 rounded-lg border px-2.5 py-2 text-xs ${
            testResult.ok
              ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
              : "border-red-500/30 bg-red-500/10 text-red-300"
          }`}
        >
          {testResult.ok ? (
            <>
              <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>
                API verified
                {typeof testResult.latencyMs === "number"
                  ? ` (${testResult.latencyMs} ms)`
                  : ""}
              </span>
            </>
          ) : (
            <>
              <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span className="break-words">{testResult.error || "Verification failed"}</span>
            </>
          )}
        </div>
      )}
    </div>
  );
}

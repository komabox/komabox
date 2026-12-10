// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { AlertCircle, CheckCircle2, Loader2 } from "lucide-react";
import { apiJSON } from "../lib/api";
import { NYAA_WIKI_URL, SETTINGS_COPY } from "../lib/settingsCopy";
import type { IndexerTestResult } from "../types/api";

interface IndexerUrlFieldProps {
  value: string;
  onChange: (value: string) => void;
  autoFocus?: boolean;
  compact?: boolean;
}

export function IndexerUrlField({
  value,
  onChange,
  autoFocus = false,
  compact = false,
}: IndexerUrlFieldProps) {
  const [testing, setTesting] = useState(false);
  const [result, setResult] = useState<IndexerTestResult | null>(null);

  const handleVerify = async () => {
    const candidate = value.trim();
    if (!candidate) {
      setResult({ ok: false, url: "", error: "Enter an indexer URL first" });
      return;
    }
    setTesting(true);
    setResult(null);
    try {
      const res = await apiJSON<IndexerTestResult>("/admin/api/indexer/test", {
        method: "POST",
        body: JSON.stringify({ url: candidate }),
      });
      setResult(res);
    } catch (err) {
      setResult({
        ok: false,
        url: candidate,
        error: err instanceof Error ? err.message : "Verification failed",
      });
    } finally {
      setTesting(false);
    }
  };

  return (
    <label
      className={
        compact
          ? "flex flex-col gap-1 text-xs text-neutral-400"
          : "flex flex-col gap-1.5 text-xs font-medium text-neutral-300"
      }
    >
      {SETTINGS_COPY.indexerUrl.label}
      <div className={compact ? "flex gap-1.5" : "flex gap-2"}>
        <input
          type="url"
          value={value}
          onChange={(e) => {
            onChange(e.target.value);
            setResult(null);
          }}
          placeholder={SETTINGS_COPY.indexerUrl.placeholder}
          autoFocus={autoFocus}
          className={`min-w-0 flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-3 text-sm font-normal text-neutral-100 outline-none focus:border-brand-500 ${
            compact ? "py-2" : "py-2.5"
          }`}
        />
        <button
          type="button"
          disabled={testing || !value.trim()}
          onClick={() => void handleVerify()}
          className={`inline-flex shrink-0 items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 py-2 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-50 ${
            compact ? "px-3" : "px-3.5"
          }`}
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
      </div>

      {result && (
        <span
          className={
            compact
              ? `flex items-start gap-1 text-[11px] font-normal ${
                  result.ok ? "text-emerald-300" : "text-red-300"
                }`
              : `flex items-start gap-1.5 rounded-lg border px-2.5 py-2 text-xs font-normal ${
                  result.ok
                    ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
                    : "border-red-500/30 bg-red-500/10 text-red-300"
                }`
          }
        >
          {result.ok ? (
            <>
              <CheckCircle2
                className={`mt-0.5 shrink-0 ${compact ? "h-3 w-3" : "h-3.5 w-3.5"}`}
              />
              <span>
                Usable — found {result.resultCount ?? 0} releases via{" "}
                {(result.source || "html").toUpperCase()}
                {typeof result.latencyMs === "number" ? ` (${result.latencyMs} ms)` : ""}
              </span>
            </>
          ) : (
            <>
              <AlertCircle
                className={`mt-0.5 shrink-0 ${compact ? "h-3 w-3" : "h-3.5 w-3.5"}`}
              />
              <span className="break-words">
                {result.error || "Unable to verify indexer URL"}
              </span>
            </>
          )}
        </span>
      )}

      <span className="text-[11px] font-normal text-neutral-500">
        Base URL of{" "}
        <a
          href={NYAA_WIKI_URL}
          target="_blank"
          rel="noreferrer"
          className="text-brand-400 underline decoration-brand-400/40 underline-offset-2 hover:text-brand-300"
        >
          Nyaa
        </a>
        -compatible torrent mirror.
      </span>
    </label>
  );
}

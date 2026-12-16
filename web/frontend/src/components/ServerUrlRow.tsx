// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { copyToClipboard } from "../lib/clipboard";
import { isLoopbackUrl } from "../lib/repos";

interface ServerUrlRowProps {
  url: string;
  className?: string;
  notify?: (message: string, tone: "success" | "error") => void;
}

export function ServerUrlRow({ url, className, notify }: ServerUrlRowProps) {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    }
    notify?.(
      ok ? "Copied server URL" : "Failed to copy to clipboard",
      ok ? "success" : "error",
    );
  };

  return (
    <div
      className={[
        "flex items-center justify-between gap-2 rounded-lg border border-neutral-800 bg-neutral-950/70 px-3 py-2",
        className,
      ]
        .filter(Boolean)
        .join(" ")}
    >
      <div className="min-w-0">
        <div className="text-xs font-semibold text-neutral-200">Server URL</div>
        <div className="truncate font-mono text-[11px] text-neutral-400">{url}</div>
        {isLoopbackUrl(url) && (
          <div className="mt-0.5 text-[11px] text-amber-300/80">
            Use your LAN address (e.g. http://192.168.1.10:4511) when connecting from another
            device.
          </div>
        )}
      </div>
      <button
        type="button"
        onClick={() => void handleCopy()}
        className="inline-flex shrink-0 items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
        title="Copy server URL"
        aria-label="Copy server URL"
      >
        {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
      </button>
    </div>
  );
}

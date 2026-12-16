// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { Check, Copy, ExternalLink } from "lucide-react";
import { copyToClipboard } from "../lib/clipboard";
import { formatRepoLabel, getRepoDirectAdd } from "../lib/repos";

interface ClientRepoCardProps {
  client: string;
  url: string;
  notify?: (message: string, tone: "success" | "error") => void;
}

function clientIcon(client: string): { src: string; className: string } {
  switch (client.toLowerCase()) {
    case "mihon":
      return {
        src: "https://raw.githubusercontent.com/mihonapp/website/refs/heads/main/website/src/public/img/mihon.svg",
        className: "h-8 w-8",
      };
    case "aidoku":
      return {
        src: "https://aidoku.app/images/aidoku.svg",
        className: "h-8 w-8",
      };
    default:
      return {
        src: "https://paperback.moe/pb-logo.svg",
        className: "h-10 w-10",
      };
  }
}

export function ClientRepoCard({ client, url, notify }: ClientRepoCardProps) {
  const [copied, setCopied] = useState(false);
  const label = formatRepoLabel(client);
  const directAdd = getRepoDirectAdd(client, url);
  const icon = clientIcon(client);

  const handleCopy = async () => {
    const ok = await copyToClipboard(url);
    if (ok) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
    }
    notify?.(
      ok ? `Copied ${label} repo URL` : "Failed to copy to clipboard",
      ok ? "success" : "error",
    );
  };

  return (
    <div className="flex min-w-0 flex-col items-center gap-2 rounded-xl border border-neutral-800 bg-neutral-950/70 px-2 py-4">
      <div className="flex h-10 w-10 items-center justify-center">
        <img src={icon.src} alt="" className={icon.className} />
      </div>
      <div className="w-full truncate text-center text-xs font-semibold text-neutral-200">
        {label}
      </div>
      <div className="flex items-center gap-1.5">
        {directAdd && (
          <a
            href={directAdd.href}
            className="inline-flex items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
            title={directAdd.label}
            aria-label={directAdd.label}
          >
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        )}
        <button
          type="button"
          onClick={() => void handleCopy()}
          className="inline-flex items-center justify-center rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-200 hover:border-neutral-500"
          title={`Copy ${label} repo URL`}
          aria-label={`Copy ${label} repo URL`}
        >
          {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
        </button>
      </div>
    </div>
  );
}

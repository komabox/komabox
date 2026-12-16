// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

export interface DirectAddConfig {
  label: string;
  href: string;
}

export function isLoopbackUrl(rawUrl: string): boolean {
  try {
    const host = new URL(rawUrl).hostname.toLowerCase();
    return host === "localhost" || host === "127.0.0.1" || host === "[::1]" || host === "::1";
  } catch {
    return false;
  }
}

export function formatRepoLabel(name: string): string {
  switch (name.toLowerCase()) {
    case "aidoku":
      return "Aidoku";
    case "mihon":
      return "Mihon";
    case "paperback":
      return "Paperback 0.9";
    case "paperback-08":
      return "Paperback 0.8";
    default:
      return name ? name.charAt(0).toUpperCase() + name.slice(1) : name;
  }
}

export function getRepoDirectAdd(name: string, url: string): DirectAddConfig | null {
  switch (name.toLowerCase()) {
    case "aidoku":
      return {
        label: "Add to Aidoku",
        href: `aidoku://addSourceList?url=${url}`,
      };
    case "mihon":
      return {
        label: "Add to Mihon",
        href: `mihon://extension-store?url=${encodeURIComponent(url)}`,
      };
    case "paperback":
    case "paperback-08": {
      const repoBaseUrl = url.replace(/\/versioning\.json$/, "");
      return {
        label: "Add to Paperback",
        href: `paperback://addRepo?displayName=${encodeURIComponent("Komabox")}&url=${encodeURIComponent(repoBaseUrl)}`,
      };
    }
    default:
      return null;
  }
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { getStoredAccessToken } from "./api";
import type { ReleaseItem } from "../types/api";

export function fmtBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let idx = 0;
  let val = n;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export function fmtRate(bps?: number): string {
  return `${fmtBytes(bps)}/s`;
}

/**
 * Reader-facing chapter label: "Vol. 2 · Ch. 5" from numeric metadata, falling
 * back to the raw volume/chapter strings, then the release title. Client
 * extensions show the title; the web reader needs a short label.
 */
export function fmtReleaseChapterLabel(
  release: Pick<ReleaseItem, "title" | "volume" | "chapter" | "volumeNumber" | "chapterNumber">,
): string {
  const volume =
    release.volumeNumber > 0 ? String(release.volumeNumber) : (release.volume || "").trim();
  const chapter =
    release.chapterNumber >= 0 ? String(release.chapterNumber) : (release.chapter || "").trim();
  const parts: string[] = [];
  if (volume) parts.push(`Vol. ${volume}`);
  if (chapter) parts.push(`Ch. ${chapter}`);
  return parts.join(" · ") || release.title || "Chapter";
}

export function fmtDate(unixSec?: number): string {
  if (!unixSec || unixSec <= 0) return "-";
  return new Date(unixSec * 1000).toLocaleDateString();
}

/** Relative timestamp for recently read progress entries. */
export function fmtRelativeTime(ms: number): string {
  const diff = Date.now() - ms;
  if (!Number.isFinite(diff) || diff < 60_000) return "just now";
  const minutes = Math.floor(diff / 60_000);
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  return `${days}d ago`;
}

export function fmtDuration(sec?: number): string {
  if (!sec || sec < 0) return "-";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

export function fmtCategory(cat?: string): string {
  switch (cat) {
    case "3_0":
      return "All Literature";
    case "3_1":
      return "English";
    case "3_2":
      return "Non-English";
    case "3_3":
      return "Raw";
    default:
      return cat || "";
  }
}

function decodeBasicEntities(s: string): string {
  return s
    .replace(/&nbsp;/gi, " ")
    .replace(/&lt;/gi, "<")
    .replace(/&gt;/gi, ">")
    .replace(/&quot;/gi, "\"")
    .replace(/&#0*39;|&apos;/gi, "'")
    .replace(/&amp;/gi, "&");
}

function sanitizeDescriptionUrl(rawUrl: string): string {
  const url = decodeBasicEntities(rawUrl).trim();
  if (!url) return "";
  if (url.startsWith("/") && !url.startsWith("//")) {
    return `https://anilist.co${url}`;
  }
  if (/^https?:\/\//i.test(url)) {
    return url;
  }
  return "";
}

function wrapInlineTag(rawInner: string, marker: string): string {
  const inner = rawInner.replace(/\0/g, "\n");
  if (!inner.trim()) return inner;
  const lead = inner.match(/^[ \t]*/)?.[0] ?? "";
  const tail = inner.match(/[ \t]*$/)?.[0] ?? "";
  const core = inner.slice(lead.length, inner.length - tail.length);
  const wrapped = core
    .split("\n")
    .map((line) => {
      const lws = line.match(/^[ \t]*/)?.[0] ?? "";
      const rws = line.match(/[ \t]*$/)?.[0] ?? "";
      const lcore = line.slice(lws.length, line.length - rws.length);
      return lcore ? `${lws}${marker}${lcore}${marker}${rws}` : line;
    })
    .join("\n");
  return `${lead}${wrapped}${tail}`;
}

function convertInlineTags(s: string): string {
  return s
    .replace(/<(?:i|em)\b[^>]*>([\s\S]*?)<\/(?:i|em)>/gi, (_, inner: string) => wrapInlineTag(inner, "*"))
    .replace(/<(?:b|strong)\b[^>]*>([\s\S]*?)<\/(?:b|strong)>/gi, (_, inner: string) => wrapInlineTag(inner, "**"))
    .replace(/<(?:del|s|strike)\b[^>]*>([\s\S]*?)<\/(?:del|s|strike)>/gi, (_, inner: string) => wrapInlineTag(inner, "~~"))
    .replace(/<code\b[^>]*>([\s\S]*?)<\/code>/gi, (_, inner: string) => wrapInlineTag(inner, "`"));
}

export function cleanDescription(raw?: string): string {
  if (!raw) return "";
  let s = raw
    .replace(/\0/g, "")
    .replace(/\r\n?/g, "\n")
    .replace(/<br\s*\/?>/gi, "\0")
    .replace(/<hr\s*\/?>/gi, "\n\n---\n\n");

  s = convertInlineTags(s);
  s = s.replace(
    /<a\b[^>]*href\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))[^>]*>([\s\S]*?)<\/a>/gi,
    (_, dq?: string, sq?: string, uq?: string, rawInner?: string) => {
      const inner = (rawInner ?? "").replace(/\0/g, " ");
      const safeUrl = sanitizeDescriptionUrl(dq ?? sq ?? uq ?? "");
      if (!safeUrl) return inner;
      const lead = inner.match(/^[ \t]*/)?.[0] ?? "";
      const tail = inner.match(/[ \t]*$/)?.[0] ?? "";
      const labelCore = inner.slice(lead.length, inner.length - tail.length).replace(/\n+/g, " ").trim();
      const escapedLabel = (labelCore || safeUrl).replace(/\[/g, "\\[").replace(/\]/g, "\\]");
      const escapedUrl = safeUrl.replace(/ /g, "%20").replace(/\(/g, "%28").replace(/\)/g, "%29");
      return `${lead}[${escapedLabel}](${escapedUrl})${tail}`;
    },
  );
  s = convertInlineTags(s);

  s = s
    .replace(/<\/?(?:p|div|blockquote|ul|ol|h[1-6])\b[^>]*>/gi, "\n\n")
    .replace(/<li\b[^>]*>/gi, "\n- ")
    .replace(/<\/li>/gi, "")
    .replace(/<\/?[a-zA-Z][^>]*>/g, "");

  s = decodeBasicEntities(s);

  return s
    .replace(/[ \t]*\0[ \t]*\n/g, "\n")
    .replace(/\n[ \t]*\0[ \t]*/g, "\n")
    .replace(/[ \t]*\0[ \t]*/g, "\n")
    .replace(/[ \t]+\n/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

export function isSafeHttpUrl(raw?: string): boolean {
  return Boolean(raw && /^https?:\/\//i.test(raw.trim()));
}

export function streamPageUrl(
  releaseToken: string,
  pageIndex: number,
  options?: { uncached?: string; cacheBust?: number; token?: string },
): string {
  const params = new URLSearchParams();
  if (options?.uncached) params.set("uncached", options.uncached);
  if (options?.cacheBust) params.set("_ts", String(options.cacheBust));
  const tok = options?.token !== undefined ? options.token : getStoredAccessToken();
  if (tok) params.set("token", tok);
  const qs = params.toString();
  return `/api/v1/stream/${encodeURIComponent(releaseToken)}/pages/${pageIndex}${qs ? `?${qs}` : ""}`;
}

export const ANILIST_LOGO_URL = "https://anilist.co/img/icons/icon.svg";

function humanizeLabel(raw?: string): string {
  const s = (raw || "").trim();
  if (!s) return "";
  return s
    .replace(/[_-]+/g, " ")
    .replace(/\s+/g, " ")
    .split(" ")
    .map((word) => (word ? word[0].toUpperCase() + word.slice(1).toLowerCase() : ""))
    .join(" ");
}

export function fmtAvailability(avail: string): string {
  switch (avail) {
    case "local":
      return "Local";
    case "debrid_cached":
      return "Debrid";
    case "downloading":
      return "Downloading";
    case "p2p_seeded":
      return "P2P Seeded";
    case "uncached":
      return "Unseeded";
    default:
      return humanizeLabel(avail);
  }
}

export function fmtTransferState(state?: string): string {
  const s = (state || "").trim();
  if (!s) return "";
  switch (s.toLowerCase()) {
    case "cached":
      return "Cached";
    case "downloading":
      return "Downloading";
    case "seeding":
      return "Seeding";
    case "uploading":
      return "Uploading";
    case "completed":
      return "Completed";
    case "finished":
      return "Completed";
    case "downloaded":
      return "Downloaded";
    case "queued":
      return "Queued";
    case "running":
      return "Downloading";
    case "waiting_files_selection":
      return "Selecting Files";
    case "magnet_conversion":
      return "Fetching Metadata";
    case "paused":
      return "Paused";
    case "missing":
      return "Missing";
    case "idle":
      return "Idle";
    case "stopped":
      return "Stopped";
    case "buffering":
      return "Buffering";
    case "metadl":
      return "Fetching Metadata";
    case "checkingresumedata":
      return "Checking";
    default:
      return humanizeLabel(s);
  }
}

export function isPartialTransfer(
  state?: string,
  bytesDone?: number,
  totalBytes?: number,
): boolean {
  const s = (state || "").trim().toLowerCase();
  if (s !== "completed" && s !== "seeding") return false;
  return (totalBytes || 0) > 0 && (bytesDone || 0) < (totalBytes || 0);
}

export function isQueueTransfer(
  state?: string,
  bytesDone?: number,
  totalBytes?: number,
): boolean {
  const s = (state || "").trim().toLowerCase();
  if (s !== "completed" && s !== "seeding") return true;
  return isPartialTransfer(state, bytesDone, totalBytes);
}

export function fmtTorrentTransferState(
  state?: string,
  missing?: boolean,
  bytesDone?: number,
  totalBytes?: number,
): string {
  if (missing) return fmtTransferState("missing");
  if (isPartialTransfer(state, bytesDone, totalBytes)) return "Partial";
  return fmtTransferState(state);
}

export function fmtProviderName(provider?: string): string {
  const p = (provider || "").trim();
  if (!p) return "";
  switch (p.toLowerCase()) {
    case "torbox":
      return "TorBox";
    case "realdebrid":
    case "real-debrid":
      return "Real-Debrid";
    case "alldebrid":
      return "AllDebrid";
    case "premiumize":
      return "Premiumize";
    case "debridlink":
    case "debrid-link":
      return "Debrid-Link";
    default:
      return humanizeLabel(p);
  }
}

export function fmtCatalogSource(source?: string): string {
  const s = (source || "").trim();
  if (!s) return "";
  switch (s.toLowerCase()) {
    case "cache":
      return "Cache";
    case "html":
      return "HTML";
    case "rss":
      return "RSS";
    case "local":
      return "Local";
    default:
      return humanizeLabel(s);
  }
}

export function fmtSeriesStatus(status?: string): string {
  const s = (status || "").trim();
  if (!s) return "";
  switch (s.toUpperCase()) {
    case "FINISHED":
      return "Finished";
    case "RELEASING":
      return "Releasing";
    case "NOT_YET_RELEASED":
      return "Not Yet Released";
    case "CANCELLED":
      return "Cancelled";
    case "HIATUS":
      return "Hiatus";
    default:
      return humanizeLabel(s);
  }
}

export function availabilityBadgeTone(avail: string): string {
  switch (avail) {
    case "local":
    case "debrid_cached":
      return "bg-emerald-500/20 text-emerald-300 border-emerald-500/30";
    case "downloading":
      return "bg-sky-500/20 text-sky-300 border-sky-500/30";
    case "p2p_seeded":
      return "bg-brand-500/20 text-brand-300 border-brand-500/30";
    case "uncached":
      return "bg-amber-500/20 text-amber-300 border-amber-500/30";
    default:
      return "bg-neutral-700/60 text-neutral-300 border-neutral-600";
  }
}

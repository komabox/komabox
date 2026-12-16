// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Copy, Play } from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiRaw, type RawResponseResult } from "../lib/api";
import { CATEGORY_OPTIONS, DEFAULT_OPTION_LABEL, sortLabel } from "../lib/catalogLabels";
import { useDocumentTitle } from "../lib/documentTitle";
import { copyToClipboard } from "../lib/clipboard";
import { fmtBytes } from "../lib/format";

type EndpointKey =
  | "healthz"
  | "browse"
  | "search"
  | "manga"
  | "releases"
  | "pages"
  | "page";

const ENDPOINT_PARAMS: Record<EndpointKey, string[]> = {
  healthz: [],
  browse: ["category", "sort", "page", "nocache"],
  search: ["q", "category", "sort", "page", "nocache"],
  manga: ["seriesId", "nocache"],
  releases: ["seriesId", "uncached", "category", "discover", "nocache"],
  pages: ["releaseToken", "uncached"],
  page: ["releaseToken", "pageIndex", "uncached"],
};

export function ExplorerPage() {
  const { token, notify } = useApp();
  useDocumentTitle("API Explorer", "Komabox Admin");
  const [searchParams, setSearchParams] = useSearchParams();

  const endpoint = (searchParams.get("endpoint") as EndpointKey) || "browse";
  const q = searchParams.get("q") || "";
  const category = searchParams.get("category") ?? "";
  const sort = searchParams.get("sort") || "";
  const page = searchParams.get("page") || "1";
  const seriesId = searchParams.get("seriesId") || "";
  const uncached = searchParams.get("uncached") || "";
  const discover = searchParams.get("discover") || "";
  const releaseToken = searchParams.get("releaseToken") || "";
  const pageIndex = searchParams.get("pageIndex") || "0";
  const nocache = searchParams.get("nocache") || "";

  const [response, setResponse] = useState<RawResponseResult | null>(null);
  const [running, setRunning] = useState(false);
  const blobUrlRef = useRef<string | undefined>(undefined);

  const visibleParams = ENDPOINT_PARAMS[endpoint] || [];

  const setParam = (key: string, val: string) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (val !== "") next.set(key, val);
        else next.delete(key);
        return next;
      },
      { replace: true },
    );
  };

  const requestPath = useMemo(() => {
    const qs = new URLSearchParams();
    switch (endpoint) {
      case "healthz":
        return "/healthz";
      case "browse":
        if (category) qs.set("category", category);
        if (sort) qs.set("sort", sort);
        if (page) qs.set("page", page);
        if (nocache) qs.set("nocache", nocache);
        return `/api/v1/browse?${qs.toString()}`;
      case "search":
        if (q) qs.set("q", q);
        if (category) qs.set("category", category);
        if (sort) qs.set("sort", sort);
        if (page) qs.set("page", page);
        if (nocache) qs.set("nocache", nocache);
        return `/api/v1/search?${qs.toString()}`;
      case "manga":
        if (nocache) qs.set("nocache", nocache);
        return `/api/v1/manga/${encodeURIComponent(seriesId || "nyaa:sample-series")}${qs.toString() ? `?${qs.toString()}` : ""}`;
      case "releases":
        if (uncached) qs.set("uncached", uncached);
        if (category) qs.set("category", category);
        if (discover) qs.set("discover", discover);
        if (nocache) qs.set("nocache", nocache);
        return `/api/v1/manga/${encodeURIComponent(seriesId || "nyaa:sample-series")}/releases${qs.toString() ? `?${qs.toString()}` : ""}`;
      case "pages":
        if (uncached) qs.set("uncached", uncached);
        return `/api/v1/stream/${encodeURIComponent(releaseToken || "RELEASE_TOKEN")}/pages${qs.toString() ? `?${qs.toString()}` : ""}`;
      case "page":
        if (uncached) qs.set("uncached", uncached);
        return `/api/v1/stream/${encodeURIComponent(releaseToken || "RELEASE_TOKEN")}/pages/${encodeURIComponent(pageIndex || "0")}${qs.toString() ? `?${qs.toString()}` : ""}`;
    }
  }, [endpoint, q, category, sort, page, seriesId, uncached, discover, releaseToken, pageIndex, nocache]);

  const fullUrl = window.location.origin + requestPath;
  const curlCmd = useMemo(() => {
    const parts = ["curl -sS"];
    if (endpoint !== "healthz" && token) {
      parts.push(`-H "Authorization: Bearer ${token}"`);
    }
    parts.push(`"${fullUrl}"`);
    return parts.join(" ");
  }, [endpoint, token, fullUrl]);

  const sendRequest = useCallback(async () => {
    setRunning(true);
    if (blobUrlRef.current) {
      URL.revokeObjectURL(blobUrlRef.current);
      blobUrlRef.current = undefined;
    }
    try {
      const res = await apiRaw(requestPath);
      blobUrlRef.current = res.blobUrl;
      setResponse(res);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Request failed", "error");
    } finally {
      setRunning(false);
    }
  }, [requestPath, notify]);

  useEffect(() => {
    return () => {
      if (blobUrlRef.current) {
        URL.revokeObjectURL(blobUrlRef.current);
      }
    };
  }, []);

  return (
    <div className="space-y-5">
      <div>
        <h2 className="text-xl font-bold text-neutral-100">API Explorer</h2>
        <p className="text-xs text-neutral-400">
          Test every public Komabox REST &amp; streaming endpoint interactively
        </p>
      </div>

      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 space-y-4">
        <div className="flex flex-wrap gap-2">
          <select
            value={endpoint}
            onChange={(e) => setParam("endpoint", e.target.value)}
            className="min-w-[260px] flex-1 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
          >
            <option value="healthz">GET /healthz — Service health &amp; storage mode</option>
            <option value="browse">GET /api/v1/browse — Browse grouped manga series</option>
            <option value="search">GET /api/v1/search — Search indexer &amp; group series</option>
            <option value="manga">GET /api/v1/manga/&#123;seriesId&#125; — Series metadata detail</option>
            <option value="releases">
              GET /api/v1/manga/&#123;seriesId&#125;/releases — Expanded releases
            </option>
            <option value="pages">
              GET /api/v1/stream/&#123;releaseToken&#125;/pages — Resolve archive pages
            </option>
            <option value="page">
              GET /api/v1/stream/&#123;releaseToken&#125;/pages/&#123;pageIndex&#125; — Stream page image
            </option>
          </select>

          <button
            type="button"
            disabled={running}
            onClick={() => void sendRequest()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-4 py-2 text-sm font-medium text-white hover:bg-brand-500 disabled:opacity-60"
          >
            <Play className="h-3.5 w-3.5" />
            {running ? "Sending..." : "Send Request"}
          </button>
        </div>

        {visibleParams.length > 0 && (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {visibleParams.includes("q") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Query (q)
                <input
                  type="text"
                  value={q}
                  onChange={(e) => setParam("q", e.target.value)}
                  placeholder="e.g. sample series"
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>
            )}
            {visibleParams.includes("category") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Category
                <select
                  value={category}
                  onChange={(e) => setParam("category", e.target.value)}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                >
                  <option value="">{DEFAULT_OPTION_LABEL}</option>
                  {CATEGORY_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {visibleParams.includes("sort") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Sort
                <select
                  value={sort}
                  onChange={(e) => setParam("sort", e.target.value)}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                >
                  <option value="">{DEFAULT_OPTION_LABEL}</option>
                  {(["seeders", "id", "leechers", "downloads"] as const).map((value) => (
                    <option key={value} value={value}>
                      {sortLabel(value)}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {visibleParams.includes("page") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Page
                <input
                  type="number"
                  min={1}
                  value={page}
                  onChange={(e) => setParam("page", e.target.value)}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>
            )}
            {visibleParams.includes("seriesId") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Series ID (seriesId)
                <input
                  type="text"
                  value={seriesId}
                  onChange={(e) => setParam("seriesId", e.target.value)}
                  placeholder="al:12345 or nyaa:sample-series"
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>
            )}
            {visibleParams.includes("uncached") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Uncached Policy
                <select
                  value={uncached}
                  onChange={(e) => setParam("uncached", e.target.value)}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                >
                  <option value="">Default</option>
                  <option value="p2p">p2p</option>
                  <option value="debrid">debrid</option>
                  <option value="hide">hide</option>
                </select>
              </label>
            )}
            {visibleParams.includes("discover") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Indexer Discover (discover)
                <select
                  value={discover}
                  onChange={(e) => setParam("discover", e.target.value)}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                >
                  <option value="">Off (cached only)</option>
                  <option value="seeders">seeders</option>
                  <option value="latest">latest</option>
                </select>
              </label>
            )}
            {visibleParams.includes("releaseToken") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400 sm:col-span-2">
                Release Token (releaseToken)
                <input
                  type="text"
                  value={releaseToken}
                  onChange={(e) => setParam("releaseToken", e.target.value)}
                  placeholder="Base64url releaseToken from /releases"
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>
            )}
            {visibleParams.includes("pageIndex") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Page Index
                <input
                  type="number"
                  min={0}
                  value={pageIndex}
                  onChange={(e) => setParam("pageIndex", e.target.value)}
                  className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100 outline-none focus:border-brand-500"
                />
              </label>
            )}
            {visibleParams.includes("nocache") && (
              <label className="flex flex-col gap-1 text-xs text-neutral-400">
                Cache Bypass (nocache)
                <span className="flex items-center justify-between rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm text-neutral-100">
                  <span>{nocache === "1" ? "Bypass caches (nocache=1)" : "Use caches"}</span>
                  <input
                    type="checkbox"
                    checked={nocache === "1"}
                    onChange={(e) => setParam("nocache", e.target.checked ? "1" : "")}
                    className="h-4 w-4 rounded border-neutral-600 bg-neutral-900 text-brand-500"
                  />
                </span>
              </label>
            )}
          </div>
        )}

        <div className="rounded-lg border border-neutral-800 bg-neutral-950 p-3">
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="text-xs text-neutral-400">Request Preview</span>
            <div className="flex gap-2">
              <button
                type="button"
                onClick={async () => {
                  const ok = await copyToClipboard(fullUrl);
                  notify(ok ? "Copied URL" : "Failed to copy to clipboard", ok ? "success" : "error");
                }}
                className="inline-flex items-center gap-1 rounded border border-neutral-700 bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-200"
              >
                <Copy className="h-3 w-3" /> URL
              </button>
              <button
                type="button"
                onClick={async () => {
                  const ok = await copyToClipboard(curlCmd);
                  notify(ok ? "Copied cURL" : "Failed to copy to clipboard", ok ? "success" : "error");
                }}
                className="inline-flex items-center gap-1 rounded border border-neutral-700 bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-200"
              >
                <Copy className="h-3 w-3" /> cURL
              </button>
            </div>
          </div>
          <code className="block break-all font-mono text-xs text-brand-300">{curlCmd}</code>
        </div>
      </div>

      {/* Response Panel */}
      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-sm font-semibold text-neutral-100">Response</h3>
            {response && (
              <>
                <span
                  className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${
                    response.ok
                      ? "bg-emerald-500/20 text-emerald-300"
                      : "bg-red-500/20 text-red-300"
                  }`}
                >
                  HTTP {response.status}
                </span>
                <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-300">
                  {response.elapsedMs} ms
                </span>
                <span className="rounded-full bg-neutral-800 px-2 py-0.5 text-[11px] text-neutral-300">
                  {response.contentType}
                </span>
              </>
            )}
          </div>
          {response?.bodyText && (
            <button
              type="button"
              onClick={async () => {
                const ok = await copyToClipboard(response.bodyText || "");
                notify(ok ? "Copied response body" : "Failed to copy to clipboard", ok ? "success" : "error");
              }}
              className="inline-flex items-center gap-1 rounded border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200"
            >
              <Copy className="h-3 w-3" /> Copy Body
            </button>
          )}
        </div>

        {!response ? (
          <div className="text-sm text-neutral-400">
            Click &quot;Send Request&quot; to inspect the live response.
          </div>
        ) : response.blobUrl ? (
          <div className="space-y-2">
            <div className="text-xs text-neutral-400">
              Image payload ({fmtBytes(response.blobSize)}) • Cache-Control: {response.cacheControl}
            </div>
            <img
              src={response.blobUrl}
              alt="Streamed page preview"
              className="max-h-[560px] rounded-lg border border-neutral-800"
            />
          </div>
        ) : (
          <pre className="max-h-[540px] overflow-auto whitespace-pre-wrap break-words rounded-lg border border-neutral-800 bg-neutral-950 p-3 font-mono text-xs leading-relaxed text-neutral-200">
            {response.bodyText}
          </pre>
        )}
      </div>
    </div>
  );
}

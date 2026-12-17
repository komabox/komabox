// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { ChevronLeft, ChevronRight, RefreshCw, Search, Trash2 } from "lucide-react";
import { ReaderProgressCard } from "../components/ReaderProgressCard";
import { ReaderSeriesCard } from "../components/ReaderSeriesCard";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { useCatalogQuery } from "../lib/catalogQuery";
import { CATEGORY_OPTIONS, DEFAULT_OPTION_LABEL, SORT_OPTIONS, sortLabel } from "../lib/catalogLabels";
import { useDocumentTitle } from "../lib/documentTitle";
import { fmtCategory } from "../lib/format";
import {
  clearReadingProgress,
  listReadingProgress,
  removeReadingProgress,
} from "../lib/readingProgress";

export function ReaderBrowsePage() {
  const { gateOpen, capabilities } = useReaderAuth();
  const [searchParams, setSearchParams] = useSearchParams();
  const view = searchParams.get("view") || "";
  const isContinue = view === "continue";
  useDocumentTitle(isContinue ? "Continue Reading" : "Browse & Search");
  const [progressRevision, setProgressRevision] = useState(0);
  const progressEntries = useMemo(
    () => (isContinue ? listReadingProgress() : []),
    [isContinue, progressRevision],
  );
  const handleRemoveProgress = (seriesId: string) => {
    removeReadingProgress(seriesId);
    setProgressRevision((revision) => revision + 1);
  };
  const handleClearProgress = () => {
    if (!window.confirm("Clear all Continue Reading history in this browser?")) return;
    clearReadingProgress();
    setProgressRevision((revision) => revision + 1);
  };
  const {
    values,
    result,
    loading,
    error: loadError,
    retry,
    queryInput,
    setQueryInput,
    categoryInput,
    setCategoryInput,
    sortInput,
    setSortInput,
    updateParams,
  } = useCatalogQuery({
    searchParams,
    setSearchParams,
    accessTokenOnly: true,
    enabled: !isContinue && !gateOpen,
    stripToken: true,
  });
  const { page } = values;
  const error = isContinue ? null : loadError;

  const defaultCategoryLabel = capabilities?.defaultCategory
    ? fmtCategory(capabilities.defaultCategory)
    : "";
  const defaultSortLabel = sortLabel(capabilities?.defaultSort);

  if (isContinue) {
    return (
      <div className="space-y-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-xl font-bold text-neutral-100">Continue Reading</h2>
            <p className="text-xs text-neutral-400">Saved in this browser</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {progressEntries.length > 0 && (
              <button
                type="button"
                onClick={handleClearProgress}
                className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-red-500/60 hover:text-red-200"
              >
                <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                Clear all
              </button>
            )}
            <Link
              to="/browse"
              className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
            >
              Browse catalog
            </Link>
          </div>
        </div>
        {progressEntries.length === 0 ? (
          <div className="rounded-xl border border-dashed border-neutral-800 p-8 text-center text-sm text-neutral-400">
            Nothing in progress yet.
          </div>
        ) : (
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
            {progressEntries.map((entry) => (
              <ReaderProgressCard
                key={entry.seriesId}
                entry={entry}
                className="w-full"
                onRemove={() => handleRemoveProgress(entry.seriesId)}
              />
            ))}
          </div>
        )}
      </div>
    );
  }

  return (
    <div className="space-y-5">
      <div>
        <h2 className="text-xl font-bold text-neutral-100">Browse &amp; Search</h2>
        <p className="text-xs text-neutral-400">Find manga and chapters to read</p>
      </div>

      <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            updateParams({
              q: queryInput.trim(),
              category: categoryInput,
              sort: sortInput,
              page: "1",
            });
          }}
          className="flex flex-wrap gap-2"
        >
          <div className="relative min-w-[200px] flex-1">
            <Search className="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-neutral-500" />
            <input
              type="search"
              value={queryInput}
              onChange={(e) => setQueryInput(e.target.value)}
              placeholder="Search manga title or release group…"
              className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-9 pr-3 text-sm text-neutral-100 outline-none focus:border-brand-500"
            />
          </div>
          <label className="inline-flex items-center gap-2 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm focus-within:border-brand-500">
            <span className="text-xs text-neutral-400">Category</span>
            <select
              value={categoryInput}
              onChange={(e) => setCategoryInput(e.target.value)}
              aria-label="Category"
              className="bg-transparent text-neutral-100 outline-none"
            >
              <option value="" className="bg-neutral-900 text-neutral-100">
                {defaultCategoryLabel ? `Default (${defaultCategoryLabel})` : DEFAULT_OPTION_LABEL}
              </option>
              {CATEGORY_OPTIONS.map((opt) => (
                <option key={opt.value} value={opt.value} className="bg-neutral-900 text-neutral-100">
                  {opt.label}
                </option>
              ))}
            </select>
          </label>
          <label className="inline-flex items-center gap-2 rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 text-sm focus-within:border-brand-500">
            <span className="text-xs text-neutral-400">Sort</span>
            <select
              value={sortInput}
              onChange={(e) => setSortInput(e.target.value)}
              aria-label="Sort"
              className="bg-transparent text-neutral-100 outline-none"
            >
              <option value="" className="bg-neutral-900 text-neutral-100">
                {defaultSortLabel ? `Default (${defaultSortLabel})` : DEFAULT_OPTION_LABEL}
              </option>
              {SORT_OPTIONS.map((opt) => (
                <option key={opt.value} value={opt.value} className="bg-neutral-900 text-neutral-100">
                  {opt.label}
                </option>
              ))}
            </select>
          </label>
          <button
            type="submit"
            className="ml-auto rounded-lg bg-brand-600 px-4 py-2 text-sm font-medium text-white hover:bg-brand-500"
          >
            Search
          </button>
        </form>
      </div>

      {error ? (
        <div className="rounded-xl border border-red-500/30 bg-red-950/30 p-5 text-sm text-red-200">
          <p>{error}</p>
          <button
            type="button"
            onClick={retry}
            className="mt-3 inline-flex items-center gap-1.5 rounded-lg border border-red-500/40 bg-red-900/30 px-3 py-1.5 text-xs font-medium text-red-100 hover:bg-red-900/50"
          >
            <RefreshCw className="h-3.5 w-3.5" />
            Retry
          </button>
        </div>
      ) : loading ? (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
          {Array.from({ length: 10 }).map((_, i) => (
            <div key={i} className="space-y-2">
              <div className="aspect-[2/3] animate-pulse rounded-lg bg-neutral-900" />
              <div className="h-3 w-3/4 animate-pulse rounded bg-neutral-900" />
            </div>
          ))}
        </div>
      ) : !result || result.items.length === 0 ? (
        <div className="rounded-xl border border-dashed border-neutral-800 p-8 text-center text-sm text-neutral-400">
          No series found.
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6">
            {result.items.map((series) => (
              <ReaderSeriesCard key={series.id} series={series} className="w-full" />
            ))}
          </div>
          <div className="flex items-center justify-center gap-2">
            <button
              type="button"
              disabled={page <= 1}
              onClick={() => updateParams({ page: String(page - 1) })}
              className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:cursor-not-allowed disabled:opacity-40"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              Previous
            </button>
            <span className="px-2 text-xs text-neutral-400">Page {result.page}</span>
            <button
              type="button"
              disabled={!result.hasNextPage}
              onClick={() => updateParams({ page: String(page + 1) })}
              className="inline-flex items-center gap-1 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500 disabled:cursor-not-allowed disabled:opacity-40"
            >
              Next
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </>
      )}
    </div>
  );
}

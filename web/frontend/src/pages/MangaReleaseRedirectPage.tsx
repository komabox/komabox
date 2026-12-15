// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";

export function MangaReleaseRedirectPage() {
  useDocumentTitle("Manga");
  const { releaseToken = "" } = useParams();
  const decodedToken = decodeURIComponent(releaseToken);
  const navigate = useNavigate();
  const [error, setError] = useState<string | null>(null);
  const [retryNonce, setRetryNonce] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setError(null);
    apiJSON<{ seriesId?: string }>(
      `/api/v1/release/${encodeURIComponent(decodedToken)}/series`,
      { accessTokenOnly: true },
    )
      .then((res) => {
        if (cancelled) return;
        if (!res.seriesId) {
          setError("Could not resolve release series.");
          return;
        }
        navigate(
          `/manga/${encodeURIComponent(res.seriesId)}?release=${encodeURIComponent(decodedToken)}`,
          { replace: true },
        );
      })
      .catch((err) => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : "Could not resolve release.");
        }
      });
    return () => {
      cancelled = true;
    };
  }, [decodedToken, navigate, retryNonce]);

  return (
    <div className="flex min-h-screen items-center justify-center bg-neutral-950 p-4 text-neutral-100">
      <div className="w-full max-w-md space-y-3 rounded-xl border border-neutral-800 bg-neutral-900/80 p-5">
        {error ? (
          <>
            <div className="text-sm text-red-300">{error}</div>
            <button
              type="button"
              onClick={() => setRetryNonce((n) => n + 1)}
              className="rounded-lg bg-brand-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-brand-500"
            >
              Retry
            </button>
          </>
        ) : (
          <div className="text-sm text-neutral-400">Redirecting to manga details…</div>
        )}
      </div>
    </div>
  );
}

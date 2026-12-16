// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback } from "react";
import { useLocation, useNavigate } from "react-router-dom";

export function canGoBackInApp(
  historyState: unknown = typeof window !== "undefined" ? window.history.state : undefined,
): boolean {
  const idx = (historyState as { idx?: unknown } | null)?.idx;
  return typeof idx === "number" && idx > 0;
}

export function backFallbackFromState(state: unknown): string | undefined {
  const from = (state as { from?: unknown } | null)?.from;
  return typeof from === "string" && from ? from : undefined;
}

export function useBackNavigation(fallback: string): () => void {
  const location = useLocation();
  const navigate = useNavigate();
  return useCallback(() => {
    if (canGoBackInApp()) {
      navigate(-1);
      return;
    }
    navigate(backFallbackFromState(location.state) || fallback);
  }, [fallback, location.state, navigate]);
}

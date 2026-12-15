// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { backFallbackFromState, canGoBackInApp } from "./navigation";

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

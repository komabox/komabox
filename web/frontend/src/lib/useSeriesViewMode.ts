// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";

export type SeriesViewMode = "torrents" | "files";

const VIEW_MODE_STORAGE_KEY = "komabox.seriesViewMode";

function loadStoredViewMode(): SeriesViewMode {
  try {
    const v = window.localStorage.getItem(VIEW_MODE_STORAGE_KEY);
    if (v === "files" || v === "torrents") return v;
  } catch {
    // ignore storage errors
  }
  return "torrents";
}

export function useSeriesViewMode() {
  const [viewMode, setViewModeState] = useState<SeriesViewMode>(loadStoredViewMode);
  const [showAllFiles, setShowAllFiles] = useState(false);

  const setViewMode = (mode: SeriesViewMode) => {
    setViewModeState(mode);
    try {
      window.localStorage.setItem(VIEW_MODE_STORAGE_KEY, mode);
    } catch {
      // ignore storage errors
    }
  };

  return { viewMode, setViewMode, showAllFiles, setShowAllFiles };
}

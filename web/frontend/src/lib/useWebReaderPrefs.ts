// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useSyncExternalStore } from "react";
import {
  getWebReaderDownscale,
  setWebReaderDownscale,
  subscribeWebReaderDownscale,
} from "./webReaderPrefs";

export function useWebReaderDownscale(): [boolean, (enabled: boolean) => void] {
  const downscale = useSyncExternalStore(
    subscribeWebReaderDownscale,
    getWebReaderDownscale,
    () => false,
  );
  return [downscale, setWebReaderDownscale];
}

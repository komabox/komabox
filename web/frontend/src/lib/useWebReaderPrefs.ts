// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useSyncExternalStore } from "react";

const STORAGE_KEY = "komabox_web_reader_downscale";
const EVENT_NAME = "komabox-web-reader-downscale-change";

export function getWebReaderDownscale(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

export function setWebReaderDownscale(enabled: boolean): void {
  try {
    if (enabled) {
      localStorage.setItem(STORAGE_KEY, "1");
    } else {
      localStorage.removeItem(STORAGE_KEY);
    }
  } catch {
    // Storage may be unavailable (private mode/quota).
  }
  window.dispatchEvent(new Event(EVENT_NAME));
}

export function subscribeWebReaderDownscale(listener: () => void): () => void {
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === STORAGE_KEY) listener();
  };
  const onCustom = () => listener();
  window.addEventListener("storage", onStorage);
  window.addEventListener(EVENT_NAME, onCustom);
  return () => {
    window.removeEventListener("storage", onStorage);
    window.removeEventListener(EVENT_NAME, onCustom);
  };
}

export function withDownscaleParam(url: string, enabled: boolean): string {
  if (!enabled) return url;
  if (/(?:[?&])downscale=/.test(url)) return url;
  const sep = url.includes("?") ? "&" : "?";
  return `${url}${sep}downscale=1`;
}

export function useWebReaderDownscale(): [boolean, (enabled: boolean) => void] {
  const downscale = useSyncExternalStore(
    subscribeWebReaderDownscale,
    getWebReaderDownscale,
    () => false,
  );
  return [downscale, setWebReaderDownscale];
}

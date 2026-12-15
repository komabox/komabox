// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

const PWA_INSTALLED_KEY = "komabox_pwa_installed";

function defaultStorage(): Storage | null {
  try {
    return localStorage;
  } catch {
    return null;
  }
}

export function isStandaloneMode(
  mediaMatches: (query: string) => boolean,
  iosStandalone = false,
): boolean {
  return iosStandalone || mediaMatches("(display-mode: standalone)");
}

export function isIosDevice(userAgent: string, maxTouchPoints: number): boolean {
  if (/iPhone|iPad|iPod/i.test(userAgent)) return true;
  return maxTouchPoints > 1 && /Macintosh/i.test(userAgent);
}

export function hasStoredPwaInstalled(
  storage: Pick<Storage, "getItem"> | null = defaultStorage(),
): boolean {
  if (!storage) return false;
  try {
    return storage.getItem(PWA_INSTALLED_KEY) === "1";
  } catch {
    return false;
  }
}

export function markPwaInstalled(
  storage: Pick<Storage, "setItem"> | null = defaultStorage(),
): void {
  if (!storage) return;
  try {
    storage.setItem(PWA_INSTALLED_KEY, "1");
  } catch {
    // Storage may be unavailable (private mode/quota).
  }
}

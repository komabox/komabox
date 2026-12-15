// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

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

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

export function isPublicAdminPath(pathname: string): boolean {
  return pathname.startsWith("/admin/series/") || pathname.startsWith("/admin/reader/");
}

export function shouldPromptClientAccessToken(pathname: string, hasAdminKey: boolean): boolean {
  return isPublicAdminPath(pathname) || hasAdminKey;
}

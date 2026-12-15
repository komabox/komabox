// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { HealthzResponse } from "../types/api";

export type ReaderIndexerGateMode = "admin" | "headless";

export function isReaderCatalogRoute(pathname: string): boolean {
  const normalized = pathname.replace(/\/+$/, "").toLowerCase() || "/";
  return normalized === "/" || normalized === "/browse";
}

export function indexerConfiguredFromHealthz(
  healthz: Pick<HealthzResponse, "indexerConfigured"> | null | undefined,
): boolean {
  return healthz?.indexerConfigured !== false;
}

export function shouldShowIndexerSetupGate(
  pathname: string,
  indexerConfigured: boolean,
): boolean {
  return isReaderCatalogRoute(pathname) && !indexerConfigured;
}

export function readerIndexerGateMode(adminEnabled: boolean | undefined): ReaderIndexerGateMode {
  return adminEnabled ? "admin" : "headless";
}

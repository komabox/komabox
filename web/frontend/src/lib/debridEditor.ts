// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import type { DebridServiceView } from "../types/api";

export type CredentialDraft = Record<string, string>;

export function buildCredentialPayload(
  service: Pick<DebridServiceView, "fields">,
  draft: CredentialDraft,
): Record<string, string> {
  const credentials: Record<string, string> = {};
  for (const field of service.fields) {
    const raw = draft[field.key];
    if (typeof raw === "string" && raw.trim() !== "") {
      credentials[field.key] = raw.trim();
    }
  }
  return credentials;
}

export function hasCredentialDraft(
  service: Pick<DebridServiceView, "fields">,
  draft: CredentialDraft,
): boolean {
  return Object.keys(buildCredentialPayload(service, draft)).length > 0;
}

export function clearedCredentialPayload(
  service: Pick<DebridServiceView, "fields">,
): Record<string, string> {
  const cleared: Record<string, string> = {};
  for (const field of service.fields) {
    cleared[field.key] = "";
  }
  return cleared;
}

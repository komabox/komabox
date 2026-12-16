// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  DUISection,
  SourceStateManager,
} from "@paperback/types";
import {
  ACCESS_TOKEN_LABEL,
  ACCESS_TOKEN_REQUIRED_CODE,
  ACCESS_TOKEN_REQUIRED_MESSAGE,
  CATEGORY_LABEL,
  CATEGORY_OPTIONS,
  DOWNSCALE_IMAGES_LABEL,
  EXAMPLE_SERVER_URL,
  INVALID_ACCESS_TOKEN_MESSAGE,
  MISSING_SERVER_URL_MESSAGE,
  SERVER_CONFIGURATION_TITLE,
  SERVER_URL_LABEL,
  UNCACHED_POLICY_LABEL,
  UNCACHED_POLICY_OPTIONS,
  UNCACHED_POLICY_SUMMARY,
} from "./messages";

export const DEFAULT_SERVER_URL = "";
export const DEFAULT_CATEGORY = "default";
export const DEFAULT_UNCACHED_POLICY = "default";

export function authErrorMessage(body: string): string {
  try {
    const parsed = JSON.parse(body) as { code?: string };
    return parsed.code === ACCESS_TOKEN_REQUIRED_CODE
      ? ACCESS_TOKEN_REQUIRED_MESSAGE
      : INVALID_ACCESS_TOKEN_MESSAGE;
  } catch {
    return INVALID_ACCESS_TOKEN_MESSAGE;
  }
}

export function requireServerUrl(prefs: KomaboxPrefs): string {
  if (!prefs.serverUrl) {
    throw new Error(MISSING_SERVER_URL_MESSAGE);
  }
  return prefs.serverUrl;
}

export interface KomaboxPrefs {
  serverUrl: string;
  apiToken: string;
  category: string;
  uncachedPolicy: string;
  downscale: boolean;
}

const CATEGORY_LABELS = new Map(CATEGORY_OPTIONS.map(({ id, label }) => [id, label]));
const UNCACHED_LABELS = new Map(UNCACHED_POLICY_OPTIONS.map(({ id, label }) => [id, label]));

export async function loadPrefs(
  stateManager: SourceStateManager,
): Promise<KomaboxPrefs> {
  const rawUrl = ((await stateManager.retrieve("serverUrl")) as string | undefined) ?? "";
  const serverUrl =
    rawUrl.trim().replace(/\/+$/, "") || DEFAULT_SERVER_URL.trim().replace(/\/+$/, "");
  const apiToken = (((await stateManager.retrieve("apiToken")) as string | undefined) ?? "").trim();
  const category = (((await stateManager.retrieve("category")) as string | undefined) ?? DEFAULT_CATEGORY).trim() || DEFAULT_CATEGORY;
  const uncachedPolicy = (((await stateManager.retrieve("uncachedPolicy")) as string | undefined) ?? DEFAULT_UNCACHED_POLICY).trim() || DEFAULT_UNCACHED_POLICY;
  const downscale = (await stateManager.retrieve("downscale")) === true;
  return { serverUrl, apiToken, category, uncachedPolicy, downscale };
}

export function createSettingsSection(
  stateManager: SourceStateManager,
): DUISection {
  return App.createDUISection({
    id: "server",
    header: SERVER_CONFIGURATION_TITLE,
    footer: `Set your Server URL (for example ${EXAMPLE_SERVER_URL}). ${UNCACHED_POLICY_SUMMARY}`,
    isHidden: false,
    rows: async () => [
      App.createDUIInputField({
        id: "serverUrl",
        label: SERVER_URL_LABEL,
        value: App.createDUIBinding({
          get: async () =>
            ((await stateManager.retrieve("serverUrl")) as string | undefined) ??
            DEFAULT_SERVER_URL,
          set: async (newValue: string) => {
            await stateManager.store("serverUrl", newValue ?? "");
          },
        }),
      }),
      App.createDUIInputField({
        id: "apiToken",
        label: ACCESS_TOKEN_LABEL,
        value: App.createDUIBinding({
          get: async () =>
            ((await stateManager.retrieve("apiToken")) as string | undefined) ??
            "",
          set: async (newValue: string) => {
            await stateManager.store("apiToken", newValue ?? "");
          },
        }),
      }),
      App.createDUISelect({
        id: "category",
        label: CATEGORY_LABEL,
        options: CATEGORY_OPTIONS.map(({ id }) => id),
        allowsMultiselect: false,
        value: App.createDUIBinding({
          get: async () => [(await loadPrefs(stateManager)).category],
          set: async (newValue: string[]) => {
            await stateManager.store("category", newValue?.[0] ?? DEFAULT_CATEGORY);
          },
        }),
        labelResolver: async (option: string) => CATEGORY_LABELS.get(option) ?? option,
      }),
      App.createDUISelect({
        id: "uncachedPolicy",
        label: UNCACHED_POLICY_LABEL,
        options: UNCACHED_POLICY_OPTIONS.map(({ id }) => id),
        allowsMultiselect: false,
        value: App.createDUIBinding({
          get: async () => [(await loadPrefs(stateManager)).uncachedPolicy],
          set: async (newValue: string[]) => {
            await stateManager.store("uncachedPolicy", newValue?.[0] ?? DEFAULT_UNCACHED_POLICY);
          },
        }),
        labelResolver: async (option: string) => UNCACHED_LABELS.get(option) ?? option,
      }),
      App.createDUISwitch({
        id: "downscale",
        label: DOWNSCALE_IMAGES_LABEL,
        value: App.createDUIBinding({
          get: async () => (await loadPrefs(stateManager)).downscale,
          set: async (newValue: unknown) => {
            await stateManager.store("downscale", newValue === true);
          },
        }),
      }),
    ],
  });
}

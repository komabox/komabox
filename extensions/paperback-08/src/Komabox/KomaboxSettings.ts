// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  DUISection,
  SourceStateManager,
} from "@paperback/types";

export const DEFAULT_SERVER_URL = "http://localhost:4511";
export const DEFAULT_CATEGORY = "default";
export const DEFAULT_UNCACHED_POLICY = "default";

export interface KomaboxPrefs {
  serverUrl: string;
  apiToken: string;
  category: string;
  uncachedPolicy: string;
  downscale: boolean;
}

const CATEGORY_LABELS: Record<string, string> = {
  default: "Default",
  "3_0": "All Literature",
  "3_1": "English",
  "3_2": "Non-English",
  "3_3": "Raw",
};

const UNCACHED_LABELS: Record<string, string> = {
  default: "Default",
  p2p: "P2P Fallback",
  debrid: "Debrid-Only",
  hide: "Hide Uncached",
};

export async function loadPrefs(
  stateManager: SourceStateManager,
): Promise<KomaboxPrefs> {
  const rawUrl = ((await stateManager.retrieve("serverUrl")) as string | undefined) ?? DEFAULT_SERVER_URL;
  const serverUrl = rawUrl.trim().replace(/\/+$/, "") || DEFAULT_SERVER_URL;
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
    header: "Server Configuration",
    footer: "Default uses Admin Settings; P2P fallback streams locally; Debrid-only queues on Debrid; Hide shows cached/local only.",
    isHidden: false,
    rows: async () => [
      App.createDUIInputField({
        id: "serverUrl",
        label: "Server URL",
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
        label: "Access Token (Optional)",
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
        label: "Category",
        options: Object.keys(CATEGORY_LABELS),
        allowsMultiselect: false,
        value: App.createDUIBinding({
          get: async () => [(await loadPrefs(stateManager)).category],
          set: async (newValue: string[]) => {
            await stateManager.store("category", newValue?.[0] ?? DEFAULT_CATEGORY);
          },
        }),
        labelResolver: async (option: string) => CATEGORY_LABELS[option] ?? option,
      }),
      App.createDUISelect({
        id: "uncachedPolicy",
        label: "Uncached Torrent Policy",
        options: Object.keys(UNCACHED_LABELS),
        allowsMultiselect: false,
        value: App.createDUIBinding({
          get: async () => [(await loadPrefs(stateManager)).uncachedPolicy],
          set: async (newValue: string[]) => {
            await stateManager.store("uncachedPolicy", newValue?.[0] ?? DEFAULT_UNCACHED_POLICY);
          },
        }),
        labelResolver: async (option: string) => UNCACHED_LABELS[option] ?? option,
      }),
      App.createDUISwitch({
        id: "downscale",
        label: "Downscale Images",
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

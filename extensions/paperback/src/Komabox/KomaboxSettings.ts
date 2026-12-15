// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import {
  Form,
  FormSectionElement,
  InputRow,
  Section,
  SelectRow,
  ToggleRow,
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

export function loadPrefs(): KomaboxPrefs {
  const rawUrl = (Application.getState("serverUrl") as string | undefined) ?? DEFAULT_SERVER_URL;
  const serverUrl = rawUrl.trim().replace(/\/+$/, "") || DEFAULT_SERVER_URL;
  const apiToken = ((Application.getState("apiToken") as string | undefined) ?? "").trim();
  const category = ((Application.getState("category") as string | undefined) ?? DEFAULT_CATEGORY).trim() || DEFAULT_CATEGORY;
  const uncachedPolicy = ((Application.getState("uncachedPolicy") as string | undefined) ?? DEFAULT_UNCACHED_POLICY).trim() || DEFAULT_UNCACHED_POLICY;
  const downscale = (Application.getState("downscale") as boolean | undefined) === true;
  return { serverUrl, apiToken, category, uncachedPolicy, downscale };
}

export class KomaboxSettingsForm extends Form {
  override getSections(): FormSectionElement[] {
    const prefs = loadPrefs();
    return [
      Section("server", [
        InputRow("serverUrl", {
          title: "Server URL",
          value: prefs.serverUrl,
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onServerUrlChange"),
        }),
        InputRow("apiToken", {
          title: "Access Token (Optional)",
          value: prefs.apiToken,
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onApiTokenChange"),
        }),
        SelectRow("category", {
          title: "Category",
          value: [prefs.category],
          minItemCount: 1,
          maxItemCount: 1,
          options: [
            { id: "default", title: "Default" },
            { id: "3_0", title: "All Literature" },
            { id: "3_1", title: "English" },
            { id: "3_2", title: "Non-English" },
            { id: "3_3", title: "Raw" },
          ],
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onCategoryChange"),
        }),
        SelectRow("uncachedPolicy", {
          title: "Uncached Torrent Policy",
          subtitle: "Default uses Admin Settings; P2P fallback streams locally; Debrid-only queues on Debrid; Hide shows cached/local only",
          value: [prefs.uncachedPolicy],
          minItemCount: 1,
          maxItemCount: 1,
          options: [
            { id: "default", title: "Default" },
            { id: "p2p", title: "P2P Fallback" },
            { id: "debrid", title: "Debrid-Only" },
            { id: "hide", title: "Hide Uncached" },
          ],
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onUncachedChange"),
        }),
        ToggleRow("downscale", {
          title: "Downscale Images",
          value: prefs.downscale,
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onDownscaleChange"),
        }),
      ]),
    ];
  }

  async onServerUrlChange(value: string): Promise<void> {
    Application.setState(value.trim(), "serverUrl");
  }
  async onApiTokenChange(value: string): Promise<void> {
    Application.setState(value.trim(), "apiToken");
  }
  async onCategoryChange(values: string[]): Promise<void> {
    Application.setState(values[0] ?? DEFAULT_CATEGORY, "category");
  }
  async onUncachedChange(values: string[]): Promise<void> {
    Application.setState(values[0] ?? DEFAULT_UNCACHED_POLICY, "uncachedPolicy");
  }
  async onDownscaleChange(value: boolean): Promise<void> {
    Application.setState(value, "downscale");
  }
}

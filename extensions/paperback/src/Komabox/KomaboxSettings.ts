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

export function loadPrefs(): KomaboxPrefs {
  const rawUrl = (Application.getState("serverUrl") as string | undefined) ?? "";
  const serverUrl =
    rawUrl.trim().replace(/\/+$/, "") || DEFAULT_SERVER_URL.trim().replace(/\/+$/, "");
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
      Section(
        {
          id: "server",
          header: SERVER_CONFIGURATION_TITLE,
          footer: `Set your Server URL (for example ${EXAMPLE_SERVER_URL}).`,
        },
        [
          InputRow("serverUrl", {
            title: SERVER_URL_LABEL,
            value: prefs.serverUrl,
            onValueChange: Application.Selector(this as KomaboxSettingsForm, "onServerUrlChange"),
          }),
          InputRow("apiToken", {
            title: ACCESS_TOKEN_LABEL,
            value: prefs.apiToken,
            onValueChange: Application.Selector(this as KomaboxSettingsForm, "onApiTokenChange"),
          }),
          SelectRow("category", {
            title: CATEGORY_LABEL,
            value: [prefs.category],
            minItemCount: 1,
            maxItemCount: 1,
            options: CATEGORY_OPTIONS.map(({ id, label }) => ({ id, title: label })),
            onValueChange: Application.Selector(this as KomaboxSettingsForm, "onCategoryChange"),
          }),
          SelectRow("uncachedPolicy", {
            title: UNCACHED_POLICY_LABEL,
            subtitle: UNCACHED_POLICY_SUMMARY,
            value: [prefs.uncachedPolicy],
            minItemCount: 1,
            maxItemCount: 1,
            options: UNCACHED_POLICY_OPTIONS.map(({ id, label }) => ({ id, title: label })),
            onValueChange: Application.Selector(this as KomaboxSettingsForm, "onUncachedChange"),
          }),
          ToggleRow("downscale", {
            title: DOWNSCALE_IMAGES_LABEL,
            value: prefs.downscale,
            onValueChange: Application.Selector(this as KomaboxSettingsForm, "onDownscaleChange"),
          }),
        ],
      ),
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

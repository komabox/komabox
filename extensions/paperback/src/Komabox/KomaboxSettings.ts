import {
  Form,
  FormSectionElement,
  InputRow,
  Section,
  SelectRow,
} from "@paperback/types";

export const DEFAULT_SERVER_URL = "http://localhost:8080";
export const DEFAULT_CATEGORY = "3_1";
export const DEFAULT_UNCACHED_POLICY = "p2p";
export const DEFAULT_BROWSE_ORDER = "seeders";

export interface KomaboxPrefs {
  serverUrl: string;
  apiToken: string;
  category: string;
  uncachedPolicy: string;
  browseOrder: string;
}

export function loadPrefs(): KomaboxPrefs {
  const rawUrl = (Application.getState("serverUrl") as string | undefined) ?? DEFAULT_SERVER_URL;
  const serverUrl = rawUrl.trim().replace(/\/+$/, "") || DEFAULT_SERVER_URL;
  const apiToken = ((Application.getState("apiToken") as string | undefined) ?? "").trim();
  const category = ((Application.getState("category") as string | undefined) ?? DEFAULT_CATEGORY).trim() || DEFAULT_CATEGORY;
  const uncachedPolicy = ((Application.getState("uncachedPolicy") as string | undefined) ?? DEFAULT_UNCACHED_POLICY).trim() || DEFAULT_UNCACHED_POLICY;
  const browseOrder = ((Application.getState("browseOrder") as string | undefined) ?? DEFAULT_BROWSE_ORDER).trim() || DEFAULT_BROWSE_ORDER;
  return { serverUrl, apiToken, category, uncachedPolicy, browseOrder };
}

export class KomaboxSettingsForm extends Form {
  override getSections(): FormSectionElement[] {
    const prefs = loadPrefs();
    return [
      Section("server", [
        InputRow("serverUrl", {
          title: "Komabox Server URL",
          value: prefs.serverUrl,
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onServerUrlChange"),
        }),
        InputRow("apiToken", {
          title: "API Token (Optional)",
          value: prefs.apiToken,
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onApiTokenChange"),
        }),
        SelectRow("category", {
          title: "Nyaa Category",
          value: [prefs.category],
          minItemCount: 1,
          maxItemCount: 1,
          options: [
            { id: "3_0", title: "All Literature (3_0)" },
            { id: "3_1", title: "English (3_1)" },
            { id: "3_2", title: "Non-English (3_2)" },
            { id: "3_3", title: "Raw (3_3)" },
          ],
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onCategoryChange"),
        }),
        SelectRow("uncachedPolicy", {
          title: "Uncached Torrent Policy",
          subtitle: "P2P fallback streams locally; Debrid-only queues on Debrid; Hide shows cached/local only",
          value: [prefs.uncachedPolicy],
          minItemCount: 1,
          maxItemCount: 1,
          options: [
            { id: "p2p", title: "P2P Fallback" },
            { id: "debrid", title: "Debrid-Only" },
            { id: "hide", title: "Hide Uncached" },
          ],
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onUncachedChange"),
        }),
        SelectRow("browseOrder", {
          title: "Default Browse Order",
          value: [prefs.browseOrder],
          minItemCount: 1,
          maxItemCount: 1,
          options: [
            { id: "seeders", title: "Popular First (Seeders)" },
            { id: "latest", title: "Latest First" },
          ],
          onValueChange: Application.Selector(this as KomaboxSettingsForm, "onBrowseOrderChange"),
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
  async onBrowseOrderChange(values: string[]): Promise<void> {
    Application.setState(values[0] ?? DEFAULT_BROWSE_ORDER, "browseOrder");
  }
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useRef, useState } from "react";
import {
  ChevronDown,
  Cloud,
  ExternalLink,
  Eye,
  EyeOff,
  Save,
  Settings2,
  Trash2,
} from "lucide-react";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import type { AdminSettings } from "../types/api";

interface DebridServiceDefinition {
  id: "torbox";
  name: string;
  shortName: string;
  description: string;
  keyUrl: string;
  keyPlaceholder: string;
}

const DEBRID_SERVICES: DebridServiceDefinition[] = [
  {
    id: "torbox",
    name: "TorBox",
    shortName: "TB",
    description:
      "Cloud torrent caching and direct CDN streaming via the TorBox v1 API. Cached torrents stream instantly without local P2P downloads.",
    keyUrl: "https://torbox.app/settings",
    keyPlaceholder: "Paste your TorBox API Key",
  },
];

export function ServicesPage() {
  const { refreshOverview, notify, confirm } = useApp();
  const [settings, setSettings] = useState<AdminSettings | null>(null);
  const [loading, setLoading] = useState(true);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [showKey, setShowKey] = useState(false);
  const [saving, setSaving] = useState(false);
  const keyInputRef = useRef<HTMLInputElement | null>(null);

  const loadSettings = useCallback(async () => {
    try {
      const s = await apiJSON<AdminSettings>("/admin/api/settings");
      setSettings(s);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to load service settings", "error");
    } finally {
      setLoading(false);
    }
  }, [notify]);

  useEffect(() => {
    void loadSettings();
  }, [loadSettings]);

  const hasKey = Boolean(settings?.hasTorboxApiKey);
  const enabled = Boolean(settings?.torboxEnabled);
  const isActive = hasKey && enabled;

  const activeCount = isActive ? 1 : 0;

  const handleToggleEnabled = async (service: DebridServiceDefinition) => {
    if (!hasKey) {
      setExpandedId(service.id);
      setTimeout(() => keyInputRef.current?.focus(), 0);
      notify(`Enter your ${service.name} API key to enable it`, "info");
      return;
    }

    const nextEnabled = !enabled;
    setSaving(true);
    try {
      const updated = await apiJSON<AdminSettings>("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify({ torboxEnabled: nextEnabled }),
      });
      setSettings(updated);
      notify(`${service.name} ${nextEnabled ? "enabled" : "disabled"}`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update service state", "error");
    } finally {
      setSaving(false);
    }
  };

  const handleSaveCredentials = async (e: React.FormEvent, service: DebridServiceDefinition) => {
    e.preventDefault();
    const trimmed = apiKeyDraft.trim();
    if (!trimmed) {
      notify(`Enter a ${service.name} API key first`, "error");
      return;
    }

    setSaving(true);
    try {
      const updated = await apiJSON<AdminSettings>("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify({
          torboxApiKey: trimmed,
          torboxEnabled: true,
        }),
      });
      setSettings(updated);
      setApiKeyDraft("");
      setShowKey(false);
      notify(`${service.name} credentials saved & enabled`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save credentials", "error");
    } finally {
      setSaving(false);
    }
  };

  const handleRemoveKey = async (service: DebridServiceDefinition) => {
    const ok = await confirm({
      title: `Remove ${service.name} API Key`,
      message: `This will remove your saved ${service.name} API key and disable ${service.name} caching until a new key is added.`,
      confirmLabel: "Remove Key",
      danger: true,
    });
    if (!ok) return;

    setSaving(true);
    try {
      const updated = await apiJSON<AdminSettings>("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify({ torboxApiKey: "" }),
      });
      setSettings(updated);
      setApiKeyDraft("");
      notify(`${service.name} API key removed`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to remove API key", "error");
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-slate-100">Services</h2>
          <p className="text-xs text-slate-400">
            Configure debrid providers and credentials used for cached torrent streaming
          </p>
        </div>
        <span
          className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${
            activeCount > 0
              ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
              : "border-slate-700 bg-slate-900 text-slate-400"
          }`}
        >
          <span
            className={`h-1.5 w-1.5 rounded-full ${
              activeCount > 0 ? "bg-emerald-400" : "bg-slate-500"
            }`}
          />
          {activeCount} active
        </span>
      </div>

      <section className="space-y-3">
        <div className="flex items-center justify-between">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
            Debrid Providers
          </h3>
        </div>

        <div className="space-y-3">
          {DEBRID_SERVICES.map((service) => {
            const expanded = expandedId === service.id;
            const statusLabel = isActive
              ? "Enabled"
              : hasKey
                ? "Disabled"
                : "Not configured";
            const statusClass = isActive
              ? "border-emerald-500/30 bg-emerald-500/15 text-emerald-300"
              : hasKey
                ? "border-amber-500/30 bg-amber-500/15 text-amber-300"
                : "border-slate-700 bg-slate-800/80 text-slate-400";

            return (
              <div
                key={service.id}
                className={`rounded-xl border bg-slate-900/80 transition-colors ${
                  isActive ? "border-indigo-500/40" : "border-slate-800"
                }`}
              >
                {/* Card Header */}
                <div className="flex flex-wrap items-center justify-between gap-4 p-4">
                  <div className="flex min-w-0 flex-1 items-start gap-3.5">
                    <div
                      className={`flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border text-xs font-bold ${
                        isActive
                          ? "border-indigo-500/40 bg-indigo-500/15 text-indigo-300"
                          : "border-slate-700 bg-slate-950 text-slate-400"
                      }`}
                    >
                      <Cloud className="h-5 w-5" />
                    </div>
                    <div className="min-w-0 space-y-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-semibold text-slate-100">
                          {service.name}
                        </span>
                        <span
                          className={`inline-flex items-center rounded-full border px-2 py-0.5 text-[11px] font-medium ${statusClass}`}
                        >
                          {loading ? "Loading..." : statusLabel}
                        </span>
                        {hasKey && settings?.torboxApiKeyMasked && (
                          <span className="rounded bg-slate-950 px-1.5 py-0.5 font-mono text-[11px] text-slate-400">
                            {settings.torboxApiKeyMasked}
                          </span>
                        )}
                      </div>
                      <p className="text-xs leading-relaxed text-slate-400">
                        {service.description}
                      </p>
                    </div>
                  </div>

                  {/* Card Actions */}
                  <div className="flex items-center gap-3">
                    <button
                      type="button"
                      onClick={() => setExpandedId(expanded ? null : service.id)}
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                        expanded
                          ? "border-indigo-500/40 bg-indigo-500/15 text-indigo-200"
                          : "border-slate-700 bg-slate-800 text-slate-200 hover:border-slate-500"
                      }`}
                    >
                      <Settings2 className="h-3.5 w-3.5" />
                      Configure
                      <ChevronDown
                        className={`h-3.5 w-3.5 transition-transform ${
                          expanded ? "rotate-180" : ""
                        }`}
                      />
                    </button>

                    <button
                      type="button"
                      role="switch"
                      aria-checked={isActive}
                      aria-label={`Toggle ${service.name}`}
                      disabled={saving || loading}
                      onClick={() => void handleToggleEnabled(service)}
                      className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border transition-colors disabled:opacity-50 ${
                        isActive
                          ? "border-indigo-500 bg-indigo-600"
                          : "border-slate-700 bg-slate-800"
                      }`}
                    >
                      <span
                        className={`inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform ${
                          isActive ? "translate-x-5" : "translate-x-1"
                        }`}
                      />
                    </button>
                  </div>
                </div>

                {/* Expandable Configuration Drawer */}
                {expanded && (
                  <form
                    onSubmit={(e) => void handleSaveCredentials(e, service)}
                    className="space-y-4 border-t border-slate-800 bg-slate-950/50 p-4"
                  >
                    <div className="space-y-1.5">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <label
                          htmlFor={`${service.id}-api-key`}
                          className="text-xs font-medium text-slate-300"
                        >
                          {service.name} API Key
                        </label>
                        <a
                          href={service.keyUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="inline-flex items-center gap-1 text-[11px] text-indigo-400 hover:text-indigo-300"
                        >
                          Get API Key
                          <ExternalLink className="h-3 w-3" />
                        </a>
                      </div>

                      <div className="relative flex items-center">
                        <input
                          ref={keyInputRef}
                          id={`${service.id}-api-key`}
                          type={showKey ? "text" : "password"}
                          value={apiKeyDraft}
                          onChange={(e) => setApiKeyDraft(e.target.value)}
                          placeholder={
                            hasKey && settings?.torboxApiKeyMasked
                              ? `Configured (${settings.torboxApiKeyMasked}) — enter new key to replace`
                              : service.keyPlaceholder
                          }
                          className="w-full rounded-lg border border-slate-700 bg-slate-950 py-2 pl-3 pr-10 text-sm text-slate-100 outline-none focus:border-indigo-500"
                        />
                        <button
                          type="button"
                          onClick={() => setShowKey((prev) => !prev)}
                          aria-label={showKey ? "Hide API key" : "Show API key"}
                          className="absolute right-2.5 rounded p-1 text-slate-400 hover:text-slate-200"
                        >
                          {showKey ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                        </button>
                      </div>
                      <p className="text-[11px] text-slate-500">
                        Stored in SQLite runtime settings and hot-reloaded immediately without restarting Komabox.
                      </p>
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        {hasKey && (
                          <button
                            type="button"
                            disabled={saving}
                            onClick={() => void handleRemoveKey(service)}
                            className="inline-flex items-center gap-1.5 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-1.5 text-xs font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                            Remove Key
                          </button>
                        )}
                      </div>
                      <div className="flex items-center gap-2">
                        <button
                          type="button"
                          onClick={() => {
                            setExpandedId(null);
                            setApiKeyDraft("");
                            setShowKey(false);
                          }}
                          className="rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 hover:border-slate-500"
                        >
                          Close
                        </button>
                        <button
                          type="submit"
                          disabled={saving || !apiKeyDraft.trim()}
                          className="inline-flex items-center gap-1.5 rounded-lg bg-indigo-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-indigo-500 disabled:opacity-50"
                        >
                          <Save className="h-3.5 w-3.5" />
                          {saving ? "Saving..." : "Save Credentials"}
                        </button>
                      </div>
                    </div>
                  </form>
                )}
              </div>
            );
          })}
        </div>
      </section>
    </div>
  );
}

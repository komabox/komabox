// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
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
import type { DebridServiceView, ServicesResponse } from "../types/api";

export function ServicesPage() {
  const { refreshOverview, notify, confirm } = useApp();
  const [services, setServices] = useState<DebridServiceView[]>([]);
  const [loading, setLoading] = useState(true);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [drafts, setDrafts] = useState<Record<string, Record<string, string>>>({});
  const [visibleSecrets, setVisibleSecrets] = useState<Record<string, boolean>>({});
  const [failedLogos, setFailedLogos] = useState<Record<string, boolean>>({});
  const [busyId, setBusyId] = useState<string | null>(null);

  const loadServices = useCallback(async () => {
    try {
      const res = await apiJSON<ServicesResponse>("/admin/api/services");
      setServices(res.services || []);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to load services", "error");
    } finally {
      setLoading(false);
    }
  }, [notify]);

  useEffect(() => {
    void loadServices();
  }, [loadServices]);

  const activeCount = services.filter((s) => s.active).length;

  const setFieldDraft = (serviceId: string, fieldKey: string, value: string) => {
    setDrafts((prev) => ({
      ...prev,
      [serviceId]: {
        ...(prev[serviceId] || {}),
        [fieldKey]: value,
      },
    }));
  };

  const clearDraft = (serviceId: string) => {
    setDrafts((prev) => {
      const next = { ...prev };
      delete next[serviceId];
      return next;
    });
  };

  const handleToggleEnabled = async (service: DebridServiceView) => {
    if (!service.configured) {
      setExpandedId(service.id);
      notify(`Configure ${service.name} credentials to enable it`, "info");
      return;
    }

    const nextEnabled = !service.enabled;
    setBusyId(service.id);
    try {
      const res = await apiJSON<ServicesResponse>(
        `/admin/api/services/${encodeURIComponent(service.id)}`,
        {
          method: "PUT",
          body: JSON.stringify({ enabled: nextEnabled }),
        },
      );
      setServices(res.services || []);
      notify(`${service.name} ${nextEnabled ? "enabled" : "disabled"}`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update service", "error");
    } finally {
      setBusyId(null);
    }
  };

  const handleSaveCredentials = async (e: React.FormEvent, service: DebridServiceView) => {
    e.preventDefault();
    const serviceDraft = drafts[service.id] || {};
    const credentials: Record<string, string> = {};
    for (const field of service.fields) {
      const raw = serviceDraft[field.key];
      if (typeof raw === "string" && raw.trim() !== "") {
        credentials[field.key] = raw.trim();
      }
    }
    if (Object.keys(credentials).length === 0) {
      notify(`Enter ${service.name} credentials first`, "error");
      return;
    }

    setBusyId(service.id);
    try {
      const res = await apiJSON<ServicesResponse>(
        `/admin/api/services/${encodeURIComponent(service.id)}`,
        {
          method: "PUT",
          body: JSON.stringify({
            enabled: true,
            credentials,
          }),
        },
      );
      setServices(res.services || []);
      clearDraft(service.id);
      notify(`${service.name} credentials saved & enabled`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save credentials", "error");
    } finally {
      setBusyId(null);
    }
  };

  const handleRemoveCredentials = async (service: DebridServiceView) => {
    const ok = await confirm({
      title: `Remove ${service.name} Credentials`,
      message: `This will remove your saved ${service.name} credentials and disable ${service.name} caching until reconfigured.`,
      confirmLabel: "Remove Credentials",
      danger: true,
    });
    if (!ok) return;

    const cleared: Record<string, string> = {};
    for (const field of service.fields) {
      cleared[field.key] = "";
    }

    setBusyId(service.id);
    try {
      const res = await apiJSON<ServicesResponse>(
        `/admin/api/services/${encodeURIComponent(service.id)}`,
        {
          method: "PUT",
          body: JSON.stringify({
            enabled: false,
            credentials: cleared,
          }),
        },
      );
      setServices(res.services || []);
      clearDraft(service.id);
      notify(`${service.name} credentials removed`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to remove credentials", "error");
    } finally {
      setBusyId(null);
    }
  };

  const handleMove = async (index: number, delta: -1 | 1) => {
    const target = index + delta;
    if (target < 0 || target >= services.length) return;
    const nextOrder = services.map((s) => s.id);
    const [moved] = nextOrder.splice(index, 1);
    nextOrder.splice(target, 0, moved);

    setBusyId(moved);
    try {
      const res = await apiJSON<ServicesResponse>("/admin/api/services/order", {
        method: "PUT",
        body: JSON.stringify({ order: nextOrder }),
      });
      setServices(res.services || []);
      notify("Updated provider priority order", "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to reorder services", "error");
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-xl font-bold text-neutral-100">Services</h2>
          <p className="text-xs text-neutral-400">
            Configure debrid providers and priority order used for cached torrent streaming
          </p>
        </div>
        <span
          className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${
            activeCount > 0
              ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
              : "border-neutral-700 bg-neutral-900 text-neutral-400"
          }`}
        >
          <span
            className={`h-1.5 w-1.5 rounded-full ${
              activeCount > 0 ? "bg-emerald-400" : "bg-neutral-500"
            }`}
          />
          {activeCount} active
        </span>
      </div>

      <section className="space-y-3">
        <div className="flex items-center justify-between">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-400">
            Debrid Providers
          </h3>
          {services.length > 1 && (
            <span className="text-[11px] text-neutral-500">
              Higher providers take priority when resolving streams
            </span>
          )}
        </div>

        {loading && services.length === 0 ? (
          <div className="rounded-xl border border-neutral-800 bg-neutral-900/80 p-4 text-sm text-neutral-400">
            Loading services...
          </div>
        ) : (
          <div className="space-y-3">
            {services.map((service, idx) => {
              const expanded = expandedId === service.id;
              const isBusy = busyId === service.id;
              const serviceDraft = drafts[service.id] || {};
              const hasDraftValue = service.fields.some(
                (f) => (serviceDraft[f.key] || "").trim() !== "",
              );
              const primaryMasked = Object.values(service.maskedCredentials || {})[0];
              const statusLabel = service.active
                ? "Enabled"
                : service.configured
                  ? "Disabled"
                  : "Not configured";
              const statusClass = service.active
                ? "border-emerald-500/30 bg-emerald-500/15 text-emerald-300"
                : service.configured
                  ? "border-amber-500/30 bg-amber-500/15 text-amber-300"
                  : "border-neutral-700 bg-neutral-800/80 text-neutral-400";

              return (
                <div
                  key={service.id}
                  className={`rounded-xl border bg-neutral-900/80 transition-colors ${
                    service.active ? "border-brand-500/40" : "border-neutral-800"
                  }`}
                >
                  {/* Card Header */}
                  <div className="flex flex-wrap items-center justify-between gap-4 p-4">
                    <div className="flex min-w-0 flex-1 items-start gap-3.5">
                      <div
                        className={`flex h-10 w-10 shrink-0 items-center justify-center overflow-hidden rounded-lg border p-1.5 text-xs font-bold ${
                          service.active
                            ? "border-brand-500/40 bg-brand-500/15 text-brand-300"
                            : "border-neutral-700 bg-neutral-950 text-neutral-400"
                        }`}
                      >
                        {service.logoUrl && !failedLogos[service.id] ? (
                          <img
                            src={service.logoUrl}
                            alt={`${service.name} logo`}
                            className="h-full w-full object-contain"
                            onError={() =>
                              setFailedLogos((prev) => ({ ...prev, [service.id]: true }))
                            }
                          />
                        ) : (
                          <Cloud className="h-5 w-5" />
                        )}
                      </div>
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-sm font-semibold text-neutral-100">
                            {service.name}
                          </span>
                          <span
                            className={`inline-flex items-center rounded-full border px-2 py-0.5 text-[11px] font-medium ${statusClass}`}
                          >
                            {statusLabel}
                          </span>
                          {primaryMasked && (
                            <span className="rounded bg-neutral-950 px-1.5 py-0.5 font-mono text-[11px] text-neutral-400">
                              {primaryMasked}
                            </span>
                          )}
                        </div>
                        <p className="text-xs leading-relaxed text-neutral-400">
                          {service.description}
                        </p>
                      </div>
                    </div>

                    {/* Card Actions */}
                    <div className="flex items-center gap-2.5">
                      {services.length > 1 && (
                        <div className="flex items-center gap-1">
                          <button
                            type="button"
                            disabled={isBusy || idx === 0}
                            onClick={() => void handleMove(idx, -1)}
                            aria-label={`Move ${service.name} up`}
                            className="rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-300 hover:border-neutral-500 disabled:opacity-30"
                          >
                            <ArrowUp className="h-3.5 w-3.5" />
                          </button>
                          <button
                            type="button"
                            disabled={isBusy || idx === services.length - 1}
                            onClick={() => void handleMove(idx, 1)}
                            aria-label={`Move ${service.name} down`}
                            className="rounded-md border border-neutral-700 bg-neutral-800 p-1.5 text-neutral-300 hover:border-neutral-500 disabled:opacity-30"
                          >
                            <ArrowDown className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      )}

                      <button
                        type="button"
                        onClick={() => setExpandedId(expanded ? null : service.id)}
                        className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                          expanded
                            ? "border-brand-500/40 bg-brand-500/15 text-brand-200"
                            : "border-neutral-700 bg-neutral-800 text-neutral-200 hover:border-neutral-500"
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
                        aria-checked={service.active}
                        aria-label={`Toggle ${service.name}`}
                        disabled={isBusy}
                        onClick={() => void handleToggleEnabled(service)}
                        className={`relative inline-flex h-6 w-11 shrink-0 cursor-pointer items-center rounded-full border transition-colors disabled:opacity-50 ${
                          service.active
                            ? "border-brand-500 bg-brand-600"
                            : "border-neutral-700 bg-neutral-800"
                        }`}
                      >
                        <span
                          className={`inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform ${
                            service.active ? "translate-x-5" : "translate-x-1"
                          }`}
                        />
                      </button>
                    </div>
                  </div>

                  {/* Expandable Configuration Drawer */}
                  {expanded && (
                    <form
                      onSubmit={(e) => void handleSaveCredentials(e, service)}
                      className="space-y-4 border-t border-neutral-800 bg-neutral-950/50 p-4"
                    >
                      <div className="space-y-3">
                        {service.fields.map((field, fieldIdx) => {
                          const visKey = `${service.id}:${field.key}`;
                          const isShown = Boolean(visibleSecrets[visKey]);
                          const maskedVal = service.maskedCredentials?.[field.key];
                          const draftVal = serviceDraft[field.key] || "";

                          return (
                            <div key={field.key} className="space-y-1.5">
                              <div className="flex flex-wrap items-center justify-between gap-2">
                                <label
                                  htmlFor={visKey}
                                  className="text-xs font-medium text-neutral-300"
                                >
                                  {service.name} {field.label}
                                </label>
                                {fieldIdx === 0 && service.keyUrl && (
                                  <a
                                    href={service.keyUrl}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="inline-flex items-center gap-1 text-[11px] text-brand-400 hover:text-brand-300"
                                  >
                                    Get {field.label}
                                    <ExternalLink className="h-3 w-3" />
                                  </a>
                                )}
                              </div>

                              <div className="relative flex items-center">
                                <input
                                  id={visKey}
                                  type={field.secret && !isShown ? "password" : "text"}
                                  value={draftVal}
                                  onChange={(e) =>
                                    setFieldDraft(service.id, field.key, e.target.value)
                                  }
                                  placeholder={
                                    maskedVal
                                      ? `Configured (${maskedVal}) — enter new value to replace`
                                      : field.placeholder
                                  }
                                  className="w-full rounded-lg border border-neutral-700 bg-neutral-950 py-2 pl-3 pr-10 text-sm text-neutral-100 outline-none focus:border-brand-500"
                                />
                                {field.secret && (
                                  <button
                                    type="button"
                                    onClick={() =>
                                      setVisibleSecrets((prev) => ({
                                        ...prev,
                                        [visKey]: !prev[visKey],
                                      }))
                                    }
                                    aria-label={isShown ? `Hide ${field.label}` : `Show ${field.label}`}
                                    className="absolute right-2.5 rounded p-1 text-neutral-400 hover:text-neutral-200"
                                  >
                                    {isShown ? (
                                      <EyeOff className="h-4 w-4" />
                                    ) : (
                                      <Eye className="h-4 w-4" />
                                    )}
                                  </button>
                                )}
                              </div>
                            </div>
                          );
                        })}

                        <p className="text-[11px] text-neutral-500">
                          Stored in SQLite runtime settings and hot-reloaded immediately without restarting Komabox.
                        </p>
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div>
                          {service.configured && (
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() => void handleRemoveCredentials(service)}
                              className="inline-flex items-center gap-1.5 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-1.5 text-xs font-medium text-red-300 hover:bg-red-500/20 disabled:opacity-50"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                              Remove Credentials
                            </button>
                          )}
                        </div>
                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={() => {
                              setExpandedId(null);
                              clearDraft(service.id);
                            }}
                            className="rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs text-neutral-200 hover:border-neutral-500"
                          >
                            Close
                          </button>
                          <button
                            type="submit"
                            disabled={isBusy || !hasDraftValue}
                            className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3.5 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-50"
                          >
                            <Save className="h-3.5 w-3.5" />
                            {isBusy ? "Saving..." : "Save Credentials"}
                          </button>
                        </div>
                      </div>
                    </form>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );
}

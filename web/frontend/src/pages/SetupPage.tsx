// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  Check,
  CheckCircle2,
  Cloud,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  Filter,
  Globe,
  KeyRound,
  Loader2,
  Save,
  Sparkles,
} from "lucide-react";
import { IndexerUrlField } from "../components/IndexerUrlField";
import { DeleteUncachedProbeToggle } from "../components/DeleteUncachedProbeToggle";
import { OnDemandHideWarning } from "../components/OnDemandHideWarning";
import {
  UntestedProviderBadge,
  UntestedProviderDialog,
} from "../components/UntestedProviderDialog";
import { useApp } from "../context/AppContext";
import { apiJSON } from "../lib/api";
import { useDocumentTitle } from "../lib/documentTitle";
import { copyToClipboard } from "../lib/clipboard";
import { formatRepoLabel, getRepoDirectAdd } from "../lib/repos";
import {
  CATEGORY_LABELS,
  CATEGORY_OPTIONS,
  SETTINGS_COPY,
  UNCACHED_POLICY_LABELS,
  UNCACHED_POLICY_OPTIONS,
} from "../lib/settingsCopy";
import type { AdminSettings, DebridServiceView, ServicesResponse, ServiceTestResult } from "../types/api";

interface SetupForm {
  nyaaUrl: string;
  defaultCategory: string;
  storageLimitGiB: string;
  defaultUncachedPolicy: string;
  hideUncachedTorrents: boolean;
  dedupReleases: boolean;
  hideChapters: boolean;
  deleteUncachedProbe: boolean;
}

const STEPS = [
  { id: 0, label: "Indexer", icon: Globe },
  { id: 1, label: "Streaming", icon: Filter },
  { id: 2, label: "Debrid", icon: Cloud },
  { id: 3, label: "All Set", icon: Sparkles },
] as const;

export function SetupPage() {
  const { overview, authRequired, authRevision, openTokenModal, refreshOverview, notify } = useApp();
  const navigate = useNavigate();
  useDocumentTitle("Setup", "Komabox Admin");

  const [step, setStep] = useState(0);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [skipping, setSkipping] = useState(false);
  const [p2pDisabled, setP2pDisabled] = useState(false);

  const [form, setForm] = useState<SetupForm>({
    nyaaUrl: "",
    defaultCategory: "3_1",
    storageLimitGiB: "0",
    defaultUncachedPolicy: "p2p",
    hideUncachedTorrents: true,
    dedupReleases: true,
    hideChapters: true,
    deleteUncachedProbe: true,
  });

  // Debrid services state for Step 3
  const [services, setServices] = useState<DebridServiceView[]>([]);
  const [expandedServiceId, setExpandedServiceId] = useState<string | null>(null);
  const [serviceDrafts, setServiceDrafts] = useState<Record<string, Record<string, string>>>({});
  const [visibleSecrets, setVisibleSecrets] = useState<Record<string, boolean>>({});
  const [busyServiceId, setBusyServiceId] = useState<string | null>(null);
  const [testingServiceId, setTestingServiceId] = useState<string | null>(null);
  const [serviceTests, setServiceTests] = useState<Record<string, ServiceTestResult | undefined>>({});
  const [untestedDialogService, setUntestedDialogService] = useState<DebridServiceView | null>(null);

  const loadInitialData = useCallback(async () => {
    setLoading(true);
    try {
      const [settings, svcRes] = await Promise.all([
        apiJSON<AdminSettings>("/admin/api/settings"),
        apiJSON<ServicesResponse>("/admin/api/services"),
      ]);
      const storageGiB = (settings.storageLimitBytes || 0) / (1024 * 1024 * 1024);
      const isP2PDisabled = Boolean(settings.p2pDisabled);
      setP2pDisabled(isP2PDisabled);
      const initialPolicy =
        isP2PDisabled && (!settings.defaultUncachedPolicy || settings.defaultUncachedPolicy === "p2p")
          ? "debrid"
          : settings.defaultUncachedPolicy || "p2p";
      setForm({
        nyaaUrl: settings.nyaaUrl || "",
        defaultCategory: settings.defaultCategory || "3_1",
        storageLimitGiB: storageGiB > 0 ? Number(storageGiB.toFixed(1)).toString() : "0",
        defaultUncachedPolicy: initialPolicy,
        hideUncachedTorrents: settings.hideUncachedTorrents ?? true,
        dedupReleases: settings.dedupReleases ?? true,
        hideChapters: settings.hideChapters ?? true,
        deleteUncachedProbe: settings.deleteUncachedProbe ?? true,
      });
      setServices(svcRes.services || []);
    } catch {
      // Auth modal or error banner handles unauthorized/disconnected states.
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadInitialData();
  }, [loadInitialData, authRevision]);

  const activeDebridServices = services.filter((s) => s.active);
  const cacheCheckServices = services.filter((s) => s.supportsCacheCheck);
  const probeServices = services.filter((s) => !s.supportsCacheCheck);

  const renderDebridServiceCard = (svc: DebridServiceView) => {
    const expanded = expandedServiceId === svc.id;
    const busy = busyServiceId === svc.id;
    const draft = serviceDrafts[svc.id] || {};
    return (
      <div
        key={svc.id}
        className={`rounded-xl border transition-colors ${
          svc.active
            ? "border-emerald-500/40 bg-emerald-950/20"
            : "border-neutral-800 bg-neutral-950/60"
        }`}
      >
        <div className="flex flex-wrap items-center justify-between gap-3 p-3.5">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-sm font-semibold text-neutral-100">{svc.name}</span>
              {svc.active && (
                <span className="rounded-full border border-emerald-500/30 bg-emerald-500/15 px-2 py-0.5 text-[10px] font-medium text-emerald-300">
                  Active
                </span>
              )}
              {svc.untested && (
                <UntestedProviderBadge onClick={() => setUntestedDialogService(svc)} />
              )}
            </div>
            <p className="mt-0.5 text-xs text-neutral-400">{svc.description}</p>
          </div>
          <div className="flex items-center gap-2">
            {svc.configured && (
              <button
                type="button"
                disabled={busy}
                onClick={() => void handleToggleService(svc)}
                className="rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
              >
                {svc.enabled ? "Disable" : "Enable"}
              </button>
            )}
            <button
              type="button"
              onClick={() => setExpandedServiceId(expanded ? null : svc.id)}
              className="rounded-lg border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
            >
              {expanded ? "Close" : svc.configured ? "Edit Key" : "Configure"}
            </button>
          </div>
        </div>

        {expanded && (
          <form
            onSubmit={(e) => void handleSaveService(e, svc)}
            className="space-y-3 border-t border-neutral-800/80 p-3.5"
          >
            {svc.fields.map((field) => {
              const secretKey = `${svc.id}:${field.key}`;
              const revealed = Boolean(visibleSecrets[secretKey]);
              const masked = svc.maskedCredentials?.[field.key];
              return (
                <label key={field.key} className="flex flex-col gap-1 text-xs text-neutral-400">
                  <span className="flex items-center justify-between gap-2">
                    <span>{field.label}</span>
                    {masked && (
                      <span className="font-mono text-[11px] text-neutral-500">
                        Saved: {masked}
                      </span>
                    )}
                  </span>
                  <div className="relative">
                    <input
                      type={field.secret && !revealed ? "password" : "text"}
                      value={draft[field.key] ?? ""}
                      onChange={(e) => setFieldDraft(svc.id, field.key, e.target.value)}
                      placeholder={field.placeholder}
                      className="w-full rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2 pr-9 text-sm text-neutral-100 outline-none focus:border-brand-500"
                    />
                    {field.secret && (
                      <button
                        type="button"
                        onClick={() =>
                          setVisibleSecrets((prev) => ({
                            ...prev,
                            [secretKey]: !prev[secretKey],
                          }))
                        }
                        className="absolute right-2.5 top-1/2 -translate-y-1/2 text-neutral-400 hover:text-neutral-200"
                        aria-label={revealed ? "Hide secret" : "Show secret"}
                      >
                        {revealed ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                      </button>
                    )}
                  </div>
                </label>
              );
            })}

            {serviceTests[svc.id] && (
              <div
                className={`flex items-start gap-1.5 rounded-lg border px-2.5 py-2 text-xs ${
                  serviceTests[svc.id]?.ok
                    ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
                    : "border-red-500/30 bg-red-500/10 text-red-300"
                }`}
              >
                {serviceTests[svc.id]?.ok ? (
                  <>
                    <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      API verified
                      {typeof serviceTests[svc.id]?.latencyMs === "number"
                        ? ` (${serviceTests[svc.id]?.latencyMs} ms)`
                        : ""}
                    </span>
                  </>
                ) : (
                  <>
                    <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span className="break-words">
                      {serviceTests[svc.id]?.error || "Verification failed"}
                    </span>
                  </>
                )}
              </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
              {svc.keyUrl ? (
                <a
                  href={svc.keyUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1 text-xs text-brand-400 hover:text-brand-300"
                >
                  Get API key <ExternalLink className="h-3 w-3" />
                </a>
              ) : (
                <span />
              )}
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  disabled={
                    testingServiceId === svc.id ||
                    busy ||
                    (!svc.configured &&
                      !Object.values(draft).some((v) => v.trim() !== ""))
                  }
                  onClick={() => void handleVerifyService(svc)}
                  className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3 py-1.5 text-xs font-medium text-neutral-200 hover:border-neutral-500 disabled:opacity-50"
                >
                  {testingServiceId === svc.id ? (
                    <>
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      Checking...
                    </>
                  ) : (
                    "Verify"
                  )}
                </button>
                <button
                  type="submit"
                  disabled={busy}
                  className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
                >
                  <Save className="h-3.5 w-3.5" />
                  {busy ? "Saving..." : "Save & Enable"}
                </button>
              </div>
            </div>
          </form>
        )}
      </div>
    );
  };

  const setFieldDraft = (serviceId: string, fieldKey: string, value: string) => {
    setServiceDrafts((prev) => ({
      ...prev,
      [serviceId]: {
        ...(prev[serviceId] || {}),
        [fieldKey]: value,
      },
    }));
    setServiceTests((prev) => {
      if (!prev[serviceId]) return prev;
      const next = { ...prev };
      delete next[serviceId];
      return next;
    });
  };

  const handleVerifyService = async (service: DebridServiceView) => {
    const draft = serviceDrafts[service.id] || {};
    const credentials: Record<string, string> = {};
    for (const field of service.fields) {
      const raw = draft[field.key];
      if (typeof raw === "string" && raw.trim() !== "") {
        credentials[field.key] = raw.trim();
      }
    }
    if (!service.configured && Object.keys(credentials).length === 0) {
      setServiceTests((prev) => ({
        ...prev,
        [service.id]: {
          ok: false,
          provider: service.id,
          error: `Enter ${service.name} credentials first`,
        },
      }));
      return;
    }

    setTestingServiceId(service.id);
    setServiceTests((prev) => {
      const next = { ...prev };
      delete next[service.id];
      return next;
    });
    try {
      const res = await apiJSON<ServiceTestResult>(
        `/admin/api/services/${encodeURIComponent(service.id)}/test`,
        {
          method: "POST",
          body: JSON.stringify({ credentials }),
        },
      );
      setServiceTests((prev) => ({ ...prev, [service.id]: res }));
    } catch (err) {
      setServiceTests((prev) => ({
        ...prev,
        [service.id]: {
          ok: false,
          provider: service.id,
          error: err instanceof Error ? err.message : "Verification failed",
        },
      }));
    } finally {
      setTestingServiceId(null);
    }
  };

  const handleSaveService = async (e: React.FormEvent, service: DebridServiceView) => {
    e.preventDefault();
    const draft = serviceDrafts[service.id] || {};
    const credentials: Record<string, string> = {};
    for (const field of service.fields) {
      const raw = draft[field.key];
      if (typeof raw === "string" && raw.trim() !== "") {
        credentials[field.key] = raw.trim();
      }
    }
    if (Object.keys(credentials).length === 0) {
      notify(`Enter ${service.name} credentials first`, "error");
      return;
    }

    setBusyServiceId(service.id);
    try {
      const res = await apiJSON<ServicesResponse>(
        `/admin/api/services/${encodeURIComponent(service.id)}`,
        {
          method: "PUT",
          body: JSON.stringify({ enabled: true, credentials }),
        },
      );
      setServices(res.services || []);
      setServiceDrafts((prev) => {
        const next = { ...prev };
        delete next[service.id];
        return next;
      });
      setExpandedServiceId(null);
      notify(`${service.name} saved & enabled`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save service", "error");
    } finally {
      setBusyServiceId(null);
    }
  };

  const handleToggleService = async (service: DebridServiceView) => {
    if (!service.configured) {
      setExpandedServiceId(service.id);
      return;
    }
    setBusyServiceId(service.id);
    try {
      const res = await apiJSON<ServicesResponse>(
        `/admin/api/services/${encodeURIComponent(service.id)}`,
        {
          method: "PUT",
          body: JSON.stringify({ enabled: !service.enabled }),
        },
      );
      setServices(res.services || []);
      notify(`${service.name} ${!service.enabled ? "enabled" : "disabled"}`, "success");
      await refreshOverview();
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to update service", "error");
    } finally {
      setBusyServiceId(null);
    }
  };

  const handleCompleteSetup = async () => {
    setSaving(true);
    try {
      const storageGiB = Math.max(0, Number(form.storageLimitGiB || 0));
      await apiJSON("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify({
          nyaaUrl: form.nyaaUrl.trim(),
          defaultCategory: form.defaultCategory,
          storageLimitBytes: Math.round(storageGiB * 1024 * 1024 * 1024),
          defaultUncachedPolicy: form.defaultUncachedPolicy,
          hideUncachedTorrents: form.hideUncachedTorrents,
          dedupReleases: form.dedupReleases,
          hideChapters: form.hideChapters,
          deleteUncachedProbe: form.deleteUncachedProbe,
          setupCompleted: true,
        }),
      });
      await refreshOverview();
      notify("Setup saved", "success");
      setStep(3);
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to save setup", "error");
    } finally {
      setSaving(false);
    }
  };

  const handleSkipSetup = async () => {
    setSkipping(true);
    try {
      await apiJSON("/admin/api/settings", {
        method: "PUT",
        body: JSON.stringify({ setupCompleted: true }),
      });
      await refreshOverview();
      navigate("/admin", { replace: true });
    } catch (err) {
      notify(err instanceof Error ? err.message : "Failed to skip setup", "error");
    } finally {
      setSkipping(false);
    }
  };

  const repos = overview?.repos || {};

  if (authRequired) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-neutral-950 p-4 text-neutral-100">
        <div className="w-full max-w-md rounded-2xl border border-neutral-800 bg-neutral-900/90 p-6 text-center shadow-2xl space-y-4">
          <img src="/favicon.svg" alt="Komabox" className="mx-auto h-12 w-12" />
          <div>
            <h1 className="text-xl font-bold text-neutral-100">Welcome to Komabox</h1>
            <p className="mt-1 text-sm text-neutral-400">
              Admin authentication is enabled. Enter your admin key to continue first-time setup.
            </p>
          </div>
          <button
            type="button"
            onClick={openTokenModal}
            className="inline-flex items-center gap-2 rounded-lg bg-brand-600 px-4 py-2 text-sm font-medium text-white hover:bg-brand-500"
          >
            <KeyRound className="h-4 w-4" />
            Enter Admin Token
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="min-h-screen bg-neutral-950 px-4 py-8 text-neutral-100 sm:py-12">
      <div className="mx-auto w-full max-w-2xl space-y-6">
        {/* Header */}
        <div className="flex items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <img src="/favicon.svg" alt="Komabox" className="h-10 w-10 shrink-0" />
            <div>
              <h1 className="text-xl font-bold tracking-tight text-neutral-100">
                Komabox Setup
              </h1>
              <p className="text-xs text-neutral-400">
                Configure your indexer, streaming preferences, and reader apps
              </p>
            </div>
          </div>
          {step < 3 && (
            <button
              type="button"
              onClick={handleSkipSetup}
              disabled={skipping}
              className="text-xs text-neutral-400 hover:text-neutral-200 disabled:opacity-50"
            >
              {skipping ? "Skipping..." : "Skip setup"}
            </button>
          )}
        </div>

        {/* Step Indicator */}
        <nav aria-label="Setup steps" className="grid grid-cols-4 gap-2">
          {STEPS.map((s) => {
            const Icon = s.icon;
            const isActive = step === s.id;
            const isCompleted = step > s.id;
            const canClick = s.id < step && step < 3;
            return (
              <button
                key={s.id}
                type="button"
                disabled={!canClick}
                onClick={() => {
                  if (canClick) setStep(s.id);
                }}
                className={`flex flex-col items-center justify-center gap-1.5 rounded-xl border px-2 py-2 text-center transition-colors sm:flex-row sm:justify-start sm:gap-2 sm:px-3 sm:py-2.5 sm:text-left ${
                  isActive
                    ? "border-brand-500/60 bg-brand-500/15 text-white"
                    : isCompleted
                      ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-200 hover:border-emerald-500/50"
                      : "border-neutral-800 bg-neutral-900/60 text-neutral-500"
                } ${canClick ? "cursor-pointer" : "cursor-default"}`}
              >
                <span
                  className={`flex h-6 w-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold ${
                    isActive
                      ? "bg-brand-500 text-white"
                      : isCompleted
                        ? "bg-emerald-500/20 text-emerald-300"
                        : "bg-neutral-800 text-neutral-500"
                  }`}
                >
                  {isCompleted ? <Check className="h-3.5 w-3.5" /> : <Icon className="h-3.5 w-3.5" />}
                </span>
                <span className="text-[11px] font-medium leading-tight sm:text-xs">{s.label}</span>
              </button>
            );
          })}
        </nav>

        {/* Main Card */}
        <div className="rounded-2xl border border-neutral-800 bg-neutral-900/80 p-5 shadow-xl sm:p-6">
          {loading ? (
            <div className="py-12 text-center text-sm text-neutral-400">
              Loading configuration...
            </div>
          ) : (
            <>
              {/* Step 1: Indexer & Defaults */}
              {step === 0 && (
                <div className="space-y-5">
                  <div>
                    <h2 className="text-base font-semibold text-neutral-100">
                      Indexer &amp; Defaults
                    </h2>
                    <p className="mt-0.5 text-xs text-neutral-400">
                      Point Komabox at a Nyaa-compatible mirror and pick your default catalog
                      category and local disk budget.
                    </p>
                  </div>

                  <div className="space-y-4">
                    <IndexerUrlField
                      value={form.nyaaUrl}
                      onChange={(nyaaUrl) => setForm({ ...form, nyaaUrl })}
                      autoFocus
                    />

                    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                      <label className="flex flex-col gap-1.5 text-xs font-medium text-neutral-300">
                        {SETTINGS_COPY.defaultCategory.label}
                        <select
                          value={form.defaultCategory}
                          onChange={(e) => setForm({ ...form, defaultCategory: e.target.value })}
                          className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2.5 text-sm font-normal text-neutral-100 outline-none focus:border-brand-500"
                        >
                          {CATEGORY_OPTIONS.map((opt) => (
                            <option key={opt.value} value={opt.value}>
                              {opt.label}
                            </option>
                          ))}
                        </select>
                        <span className="text-[11px] font-normal text-neutral-500">
                          {SETTINGS_COPY.defaultCategory.description}
                        </span>
                      </label>

                      <label className="flex flex-col gap-1.5 text-xs font-medium text-neutral-300">
                        {SETTINGS_COPY.storageLimit.label}
                        <input
                          type="number"
                          step="0.5"
                          min="0"
                          value={form.storageLimitGiB}
                          onChange={(e) => setForm({ ...form, storageLimitGiB: e.target.value })}
                          className="rounded-lg border border-neutral-700 bg-neutral-950 px-3 py-2.5 text-sm font-normal text-neutral-100 outline-none focus:border-brand-500"
                        />
                        <span className="text-[11px] font-normal text-neutral-500">
                          {SETTINGS_COPY.storageLimit.description}
                        </span>
                      </label>
                    </div>
                  </div>
                </div>
              )}

              {/* Step 2: Streaming & Client Filtering */}
              {step === 1 && (
                <div className="space-y-5">
                  <div>
                    <h2 className="text-base font-semibold text-neutral-100">
                      {SETTINGS_COPY.streamingSection.title}
                    </h2>
                    <p className="mt-0.5 text-xs text-neutral-400">
                      {SETTINGS_COPY.streamingSection.description}
                    </p>
                  </div>

                  {/* Uncached Policy */}
                  <div className="space-y-2">
                    <div className="text-xs font-medium text-neutral-300">
                      {SETTINGS_COPY.defaultUncachedPolicy.label}
                    </div>
                    <div className="space-y-2">
                      {(p2pDisabled
                        ? UNCACHED_POLICY_OPTIONS.filter((opt) => opt.value !== "p2p")
                        : UNCACHED_POLICY_OPTIONS
                      ).map((opt) => {
                        const selected = form.defaultUncachedPolicy === opt.value;
                        const isRecommended = p2pDisabled ? opt.value === "debrid" : opt.recommended;
                        return (
                          <label
                            key={opt.value}
                            className={`flex cursor-pointer items-start gap-3 rounded-xl border p-3.5 transition-colors ${
                              selected
                                ? "border-brand-500/60 bg-brand-500/10"
                                : "border-neutral-800 bg-neutral-950/60 hover:border-neutral-700"
                            }`}
                          >
                            <input
                              type="radio"
                              name="defaultUncachedPolicy"
                              value={opt.value}
                              checked={selected}
                              onChange={() =>
                                setForm({ ...form, defaultUncachedPolicy: opt.value })
                              }
                              className="mt-0.5 h-4 w-4 accent-brand-500"
                            />
                            <div className="min-w-0 flex-1">
                              <div className="flex items-center gap-2">
                                <span className="text-sm font-medium text-neutral-100">
                                  {opt.label}
                                </span>
                                {isRecommended && (
                                  <span className="rounded-full border border-brand-500/40 bg-brand-500/15 px-2 py-0.5 text-[10px] font-medium text-brand-300">
                                    Recommended
                                  </span>
                                )}
                              </div>
                              <p className="mt-0.5 text-xs text-neutral-400">{opt.description}</p>
                            </div>
                          </label>
                        );
                      })}
                    </div>
                  </div>

                  {/* Three Client Filtering Toggles */}
                  <div className="space-y-2 border-t border-neutral-800/80 pt-4">
                    <div className="text-xs font-medium text-neutral-300">Client Filtering</div>
                    <div className="space-y-2.5">
                      <label className="flex cursor-pointer items-start justify-between gap-4 rounded-xl border border-neutral-800 bg-neutral-950/60 p-3.5 hover:border-neutral-700">
                        <div>
                          <div className="text-sm font-medium text-neutral-100">
                            {SETTINGS_COPY.hideUncachedTorrents.label}
                          </div>
                          <p className="mt-0.5 text-xs text-neutral-400">
                            {SETTINGS_COPY.hideUncachedTorrents.description}
                          </p>
                        </div>
                        <input
                          type="checkbox"
                          checked={form.hideUncachedTorrents}
                          onChange={(e) =>
                            setForm({ ...form, hideUncachedTorrents: e.target.checked })
                          }
                          className="mt-1 h-4 w-4 shrink-0 rounded border-neutral-600 bg-neutral-900 accent-brand-500"
                        />
                      </label>

                      <label className="flex cursor-pointer items-start justify-between gap-4 rounded-xl border border-neutral-800 bg-neutral-950/60 p-3.5 hover:border-neutral-700">
                        <div>
                          <div className="text-sm font-medium text-neutral-100">
                            {SETTINGS_COPY.dedupReleases.label}
                          </div>
                          <p className="mt-0.5 text-xs text-neutral-400">
                            {SETTINGS_COPY.dedupReleases.description}
                          </p>
                        </div>
                        <input
                          type="checkbox"
                          checked={form.dedupReleases}
                          onChange={(e) => setForm({ ...form, dedupReleases: e.target.checked })}
                          className="mt-1 h-4 w-4 shrink-0 rounded border-neutral-600 bg-neutral-900 accent-brand-500"
                        />
                      </label>

                      <label className="flex cursor-pointer items-start justify-between gap-4 rounded-xl border border-neutral-800 bg-neutral-950/60 p-3.5 hover:border-neutral-700">
                        <div>
                          <div className="text-sm font-medium text-neutral-100">
                            {SETTINGS_COPY.hideChapters.label}
                          </div>
                          <p className="mt-0.5 text-xs text-neutral-400">
                            {SETTINGS_COPY.hideChapters.description}
                          </p>
                        </div>
                        <input
                          type="checkbox"
                          checked={form.hideChapters}
                          onChange={(e) => setForm({ ...form, hideChapters: e.target.checked })}
                          className="mt-1 h-4 w-4 shrink-0 rounded border-neutral-600 bg-neutral-900 accent-brand-500"
                        />
                      </label>
                    </div>
                  </div>
                </div>
              )}

              {/* Step 3: Optional Debrid Setup */}
              {step === 2 && (
                <div className="space-y-5">
                  <div>
                    <h2 className="text-base font-semibold text-neutral-100">
                      Debrid Services{" "}
                      <span className="text-xs font-normal text-neutral-400">(Optional)</span>
                    </h2>
                    <p className="mt-0.5 text-xs text-neutral-400">
                      {p2pDisabled
                        ? "Connect one or more Debrid providers for streaming (embedded P2P BitTorrent is disabled)."
                        : "Connect one or more Debrid providers for instant cached streaming, or finish now to use embedded BitTorrent only."}
                    </p>
                  </div>

                  {form.defaultUncachedPolicy === "debrid" && activeDebridServices.length === 0 && (
                    <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-200">
                      You selected <strong>Debrid-Only</strong> policy. Configure at least one
                      Debrid provider below (or later under <strong>Services</strong>) to stream
                      releases.
                    </div>
                  )}

                  {cacheCheckServices.length > 0 && (
                    <section className="space-y-2.5">
                      <div className="space-y-0.5">
                        <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-400">
                          {SETTINGS_COPY.debridCacheCheckGroup.title}
                        </h3>
                        <p className="text-[11px] text-neutral-500">
                          {SETTINGS_COPY.debridCacheCheckGroup.description}
                        </p>
                      </div>
                      <div className="space-y-2.5">
                        {cacheCheckServices.map(renderDebridServiceCard)}
                      </div>
                    </section>
                  )}

                  {probeServices.length > 0 && (
                    <section className="space-y-2.5 border-t border-neutral-800/80 pt-4">
                      <div className="space-y-0.5">
                        <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-400">
                          {SETTINGS_COPY.debridProbeGroup.title}
                        </h3>
                        <p className="text-[11px] text-neutral-500">
                          {SETTINGS_COPY.debridProbeGroup.description}
                        </p>
                      </div>
                      {form.defaultUncachedPolicy === "hide" && <OnDemandHideWarning />}
                      {form.defaultUncachedPolicy === "p2p" && (
                        <DeleteUncachedProbeToggle
                          checked={form.deleteUncachedProbe}
                          onToggle={() =>
                            setForm({ ...form, deleteUncachedProbe: !form.deleteUncachedProbe })
                          }
                        />
                      )}
                      <div className="space-y-2.5">
                        {probeServices.map(renderDebridServiceCard)}
                      </div>
                    </section>
                  )}
                </div>
              )}

              {/* Step 4: Finish & Client Extensions */}
              {step === 3 && (
                <div className="space-y-5">
                  <div className="flex items-start gap-3">
                    <CheckCircle2 className="mt-0.5 h-6 w-6 shrink-0 text-emerald-400" />
                    <div>
                      <h2 className="text-base font-semibold text-neutral-100">
                        You&apos;re all set!
                      </h2>
                      <p className="mt-0.5 text-xs text-neutral-400">
                        Your settings have been saved. Add Komabox to your favorite reader app
                        below, or jump straight into the dashboard.
                      </p>
                    </div>
                  </div>

                  {/* Quick Summary */}
                  <div className="grid grid-cols-2 gap-2.5 rounded-xl border border-neutral-800 bg-neutral-950/60 p-3.5 text-xs sm:grid-cols-3">
                    <div>
                      <div className="text-neutral-500">Indexer</div>
                      <div className="truncate font-medium text-neutral-200">
                        {form.nyaaUrl.trim() || "Not set"}
                      </div>
                    </div>
                    <div>
                      <div className="text-neutral-500">Default Category</div>
                      <div className="font-medium text-neutral-200">
                        {CATEGORY_LABELS[form.defaultCategory] || form.defaultCategory}
                      </div>
                    </div>
                    <div>
                      <div className="text-neutral-500">Uncached Policy</div>
                      <div className="font-medium text-neutral-200">
                        {UNCACHED_POLICY_LABELS[form.defaultUncachedPolicy] ||
                          form.defaultUncachedPolicy}
                      </div>
                    </div>
                    <div>
                      <div className="text-neutral-500">Storage Limit</div>
                      <div className="font-medium text-neutral-200">
                        {Number(form.storageLimitGiB || 0) > 0
                          ? `${form.storageLimitGiB} GiB`
                          : "Unlimited"}
                      </div>
                    </div>
                    <div className="col-span-2">
                      <div className="text-neutral-500">Debrid</div>
                      <div className="truncate font-medium text-neutral-200">
                        {activeDebridServices.length > 0
                          ? activeDebridServices.map((s) => s.name).join(", ")
                          : "Disabled (P2P only)"}
                      </div>
                    </div>
                  </div>

                  {/* Client Extension Repos */}
                  {Object.keys(repos).length > 0 && (
                    <div className="space-y-2.5">
                      <div>
                        <h3 className="text-xs font-semibold uppercase tracking-wider text-neutral-300">
                          Client Extension Repositories
                        </h3>
                        <p className="text-[11px] text-neutral-500">
                          Add a repository URL in Mihon, Aidoku, or Paperback, then set your
                          Komabox server URL in extension settings.
                        </p>
                      </div>
                      <div className="space-y-2">
                        {Object.entries(repos).map(([name, url]) => {
                          const label = formatRepoLabel(name);
                          const directAdd = getRepoDirectAdd(name, url);
                          return (
                            <div
                              key={name}
                              className="flex flex-col gap-3 rounded-lg border border-neutral-800 bg-neutral-950/70 p-3 sm:flex-row sm:items-center sm:justify-between"
                            >
                              <div className="min-w-0 flex-1">
                                <div className="text-xs font-bold text-neutral-100">{label}</div>
                                <div className="break-all text-xs text-neutral-400">{url}</div>
                              </div>
                              <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                                {directAdd && (
                                  <a
                                    href={directAdd.href}
                                    className={`inline-flex items-center gap-1 rounded-md border px-2.5 py-1 text-xs font-medium ${directAdd.className}`}
                                  >
                                    <ExternalLink className="h-3 w-3" /> {directAdd.label}
                                  </a>
                                )}
                                <button
                                  type="button"
                                  onClick={async () => {
                                    const ok = await copyToClipboard(url);
                                    notify(
                                      ok
                                        ? `Copied ${label} repo URL`
                                        : "Failed to copy to clipboard",
                                      ok ? "success" : "error",
                                    );
                                  }}
                                  className="inline-flex items-center gap-1 rounded-md border border-neutral-700 bg-neutral-800 px-2.5 py-1 text-xs text-neutral-200 hover:border-neutral-500"
                                >
                                  <Copy className="h-3 w-3" /> Copy
                                </button>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  )}
                </div>
              )}

              {/* Footer Actions */}
              <div className="mt-6 flex items-center justify-between gap-3 border-t border-neutral-800/80 pt-4">
                {step > 0 && step < 3 ? (
                  <button
                    type="button"
                    onClick={() => setStep((s) => Math.max(0, s - 1))}
                    className="inline-flex items-center gap-1.5 rounded-lg border border-neutral-700 bg-neutral-800 px-3.5 py-2 text-xs font-medium text-neutral-200 hover:bg-neutral-700"
                  >
                    <ArrowLeft className="h-3.5 w-3.5" />
                    Back
                  </button>
                ) : (
                  <span />
                )}

                {step < 2 && (
                  <button
                    type="button"
                    onClick={() => setStep((s) => s + 1)}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-4 py-2 text-xs font-medium text-white hover:bg-brand-500"
                  >
                    Next
                    <ArrowRight className="h-3.5 w-3.5" />
                  </button>
                )}

                {step === 2 && (
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => void handleCompleteSetup()}
                    className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-4 py-2 text-xs font-medium text-white hover:bg-brand-500 disabled:opacity-60"
                  >
                    <Check className="h-3.5 w-3.5" />
                    {saving ? "Saving..." : "Save & Finish"}
                  </button>
                )}

                {step === 3 && (
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => navigate("/admin/settings", { replace: true })}
                      className="rounded-lg border border-neutral-700 bg-neutral-800 px-3.5 py-2 text-xs font-medium text-neutral-200 hover:bg-neutral-700"
                    >
                      Open Settings
                    </button>
                    <button
                      type="button"
                      onClick={() => navigate("/admin", { replace: true })}
                      className="inline-flex items-center gap-1.5 rounded-lg bg-brand-600 px-4 py-2 text-xs font-medium text-white hover:bg-brand-500"
                    >
                      Go to Dashboard
                      <ArrowRight className="h-3.5 w-3.5" />
                    </button>
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      </div>

      <UntestedProviderDialog
        service={untestedDialogService}
        onClose={() => setUntestedDialogService(null)}
      />
    </div>
  );
}

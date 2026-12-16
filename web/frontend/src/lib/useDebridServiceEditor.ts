// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useState } from "react";
import {
  buildCredentialPayload,
  clearedCredentialPayload,
  moveServiceInOrder,
} from "./debridEditor.ts";
import { adminApi } from "./transport.ts";
import type { DebridServiceView, ServiceTestResult } from "../types/api";

type NotifyFn = (message: string, tone?: "info" | "success" | "error") => void;
type ConfirmFn = (opts: {
  title: string;
  message: string;
  confirmLabel?: string;
  danger?: boolean;
}) => Promise<boolean>;

export interface UseDebridServiceEditorOptions {
  notify: NotifyFn;
  confirm: ConfirmFn;
  refreshOverview: () => Promise<boolean>;
}

export function useDebridServiceEditor({
  notify,
  confirm,
  refreshOverview,
}: UseDebridServiceEditorOptions) {
  const [services, setServices] = useState<DebridServiceView[]>([]);
  const [loading, setLoading] = useState(true);
  const [expandedId, setExpandedId] = useState<string | null>(null);
  const [drafts, setDrafts] = useState<Record<string, Record<string, string>>>({});
  const [visibleSecrets, setVisibleSecrets] = useState<Record<string, boolean>>({});
  const [failedLogos, setFailedLogos] = useState<Record<string, boolean>>({});
  const [busyId, setBusyId] = useState<string | null>(null);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResults, setTestResults] = useState<
    Record<string, ServiceTestResult | undefined>
  >({});
  const [untestedDialogService, setUntestedDialogService] = useState<DebridServiceView | null>(
    null,
  );

  const loadServices = useCallback(
    async (options: { silent?: boolean } = {}): Promise<DebridServiceView[]> => {
      try {
        const res = await adminApi.listServices();
        const list = res.services || [];
        setServices(list);
        return list;
      } catch (err) {
        if (!options.silent) {
          notify(err instanceof Error ? err.message : "Failed to load services", "error");
        }
        return [];
      } finally {
        setLoading(false);
      }
    },
    [notify],
  );

  const clearDraft = useCallback((serviceId: string) => {
    setDrafts((prev) => {
      const next = { ...prev };
      delete next[serviceId];
      return next;
    });
  }, []);

  const clearTestResult = useCallback((serviceId: string) => {
    setTestResults((prev) => {
      if (!prev[serviceId]) return prev;
      const next = { ...prev };
      delete next[serviceId];
      return next;
    });
  }, []);

  const setFieldDraft = useCallback((serviceId: string, fieldKey: string, value: string) => {
    setDrafts((prev) => ({
      ...prev,
      [serviceId]: {
        ...(prev[serviceId] || {}),
        [fieldKey]: value,
      },
    }));
    clearTestResult(serviceId);
  }, [clearTestResult]);

  const toggleSecret = useCallback((serviceId: string, fieldKey: string) => {
    const key = `${serviceId}:${fieldKey}`;
    setVisibleSecrets((prev) => ({ ...prev, [key]: !prev[key] }));
  }, []);

  const markLogoFailed = useCallback((serviceId: string) => {
    setFailedLogos((prev) => ({ ...prev, [serviceId]: true }));
  }, []);

  const verifyService = useCallback(
    async (service: DebridServiceView) => {
      const draft = drafts[service.id] || {};
      const credentials = buildCredentialPayload(service, draft);
      if (!service.configured && Object.keys(credentials).length === 0) {
        setTestResults((prev) => ({
          ...prev,
          [service.id]: {
            ok: false,
            provider: service.id,
            error: `Enter ${service.name} credentials first`,
          },
        }));
        return;
      }
      setTestingId(service.id);
      setTestResults((prev) => {
        const next = { ...prev };
        delete next[service.id];
        return next;
      });
      try {
        const res = await adminApi.testService(service.id, credentials);
        setTestResults((prev) => ({ ...prev, [service.id]: res }));
      } catch (err) {
        setTestResults((prev) => ({
          ...prev,
          [service.id]: {
            ok: false,
            provider: service.id,
            error: err instanceof Error ? err.message : "Verification failed",
          },
        }));
      } finally {
        setTestingId(null);
      }
    },
    [drafts],
  );

  const saveCredentials = useCallback(
    async (
      service: DebridServiceView,
      options: { collapse?: boolean; successMessage?: string } = {},
    ): Promise<boolean> => {
      const draft = drafts[service.id] || {};
      const credentials = buildCredentialPayload(service, draft);
      if (Object.keys(credentials).length === 0) {
        notify(`Enter ${service.name} credentials first`, "error");
        return false;
      }
      setBusyId(service.id);
      try {
        const res = await adminApi.updateService(service.id, { enabled: true, credentials });
        setServices(res.services || []);
        clearDraft(service.id);
        clearTestResult(service.id);
        if (options.collapse) setExpandedId(null);
        notify(
          options.successMessage ?? `${service.name} credentials saved & enabled`,
          "success",
        );
        await refreshOverview();
        return true;
      } catch (err) {
        notify(err instanceof Error ? err.message : "Failed to save credentials", "error");
        return false;
      } finally {
        setBusyId(null);
      }
    },
    [clearDraft, clearTestResult, drafts, notify, refreshOverview],
  );

  const toggleEnabled = useCallback(
    async (service: DebridServiceView) => {
      if (!service.configured) {
        setExpandedId(service.id);
        notify(`Configure ${service.name} credentials to enable it`, "info");
        return;
      }
      const nextEnabled = !service.enabled;
      setBusyId(service.id);
      try {
        const res = await adminApi.updateService(service.id, { enabled: nextEnabled });
        setServices(res.services || []);
        notify(`${service.name} ${nextEnabled ? "enabled" : "disabled"}`, "success");
        await refreshOverview();
      } catch (err) {
        notify(err instanceof Error ? err.message : "Failed to update service", "error");
      } finally {
        setBusyId(null);
      }
    },
    [notify, refreshOverview],
  );

  const removeCredentials = useCallback(
    async (service: DebridServiceView) => {
      const ok = await confirm({
        title: `Remove ${service.name} Credentials`,
        message: `This will remove your saved ${service.name} credentials and disable ${service.name} caching until reconfigured.`,
        confirmLabel: "Remove Credentials",
        danger: true,
      });
      if (!ok) return;
      setBusyId(service.id);
      try {
        const res = await adminApi.updateService(service.id, {
          enabled: false,
          credentials: clearedCredentialPayload(service),
        });
        setServices(res.services || []);
        clearDraft(service.id);
        clearTestResult(service.id);
        notify(`${service.name} credentials removed`, "success");
        await refreshOverview();
      } catch (err) {
        notify(err instanceof Error ? err.message : "Failed to remove credentials", "error");
      } finally {
        setBusyId(null);
      }
    },
    [clearDraft, clearTestResult, confirm, notify, refreshOverview],
  );

  const reorderGroup = useCallback(
    async (group: DebridServiceView[], groupIdx: number, delta: -1 | 1) => {
      const targetIdx = groupIdx + delta;
      if (targetIdx < 0 || targetIdx >= group.length) return;
      const movedId = group[groupIdx].id;
      const targetId = group[targetIdx].id;
      const nextOrder = moveServiceInOrder(
        services.map((service) => service.id),
        movedId,
        targetId,
        delta,
      );
      if (!nextOrder) return;
      setBusyId(movedId);
      try {
        const res = await adminApi.reorderServices(nextOrder);
        setServices(res.services || []);
        notify("Updated provider priority order", "success");
        await refreshOverview();
      } catch (err) {
        notify(err instanceof Error ? err.message : "Failed to reorder services", "error");
      } finally {
        setBusyId(null);
      }
    },
    [notify, refreshOverview, services],
  );

  return {
    services,
    loading,
    expandedId,
    setExpandedId,
    drafts,
    visibleSecrets,
    failedLogos,
    busyId,
    testingId,
    testResults,
    untestedDialogService,
    setUntestedDialogService,
    loadServices,
    clearDraft,
    setFieldDraft,
    toggleSecret,
    markLogoFailed,
    verifyService,
    saveCredentials,
    toggleEnabled,
    removeCredentials,
    reorderGroup,
  };
}

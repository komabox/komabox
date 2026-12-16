// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useState } from "react";

export function isStandaloneMode(
  mediaMatches: (query: string) => boolean,
  iosStandalone = false,
): boolean {
  return iosStandalone || mediaMatches("(display-mode: standalone)");
}

export function isIosDevice(userAgent: string, maxTouchPoints: number): boolean {
  if (/iPhone|iPad|iPod/i.test(userAgent)) return true;
  return maxTouchPoints > 1 && /Macintosh/i.test(userAgent);
}

const STANDALONE_QUERY = "(display-mode: standalone)";

interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

let deferredPrompt: BeforeInstallPromptEvent | null = null;
const promptListeners = new Set<() => void>();

function notifyPromptListeners(): void {
  for (const listener of promptListeners) listener();
}

// Capture the event as early as possible (module load, before React mounts).
// Otherwise a prompt fired early in page load is lost and the explicit
// Install button never appears.
if (typeof window !== "undefined") {
  window.addEventListener("beforeinstallprompt", (event) => {
    event.preventDefault();
    deferredPrompt = event as BeforeInstallPromptEvent;
    notifyPromptListeners();
  });
  window.addEventListener("appinstalled", () => {
    deferredPrompt = null;
    notifyPromptListeners();
  });
}

function currentInstalledState(): boolean {
  const nav = window.navigator as Navigator & { standalone?: boolean };
  return isStandaloneMode(
    (query) => window.matchMedia(query).matches,
    Boolean(nav.standalone),
  );
}

export interface PwaInstallState {
  installed: boolean;
  canPrompt: boolean;
  promptInstall: () => Promise<boolean>;
}

export function usePwaInstall(): PwaInstallState {
  const [installed, setInstalled] = useState(currentInstalledState);
  const [canPrompt, setCanPrompt] = useState(() => deferredPrompt !== null);

  useEffect(() => {
    const syncPrompt = () => setCanPrompt(deferredPrompt !== null);
    const onAppInstalled = () => {
      setCanPrompt(false);
      setInstalled(currentInstalledState());
    };

    promptListeners.add(syncPrompt);
    window.addEventListener("appinstalled", onAppInstalled);
    syncPrompt();

    const media = window.matchMedia(STANDALONE_QUERY);
    const onMediaChange = () => setInstalled(currentInstalledState());
    media.addEventListener?.("change", onMediaChange);

    return () => {
      promptListeners.delete(syncPrompt);
      window.removeEventListener("appinstalled", onAppInstalled);
      media.removeEventListener?.("change", onMediaChange);
    };
  }, []);

  const promptInstall = useCallback(async () => {
    const event = deferredPrompt;
    if (!event) return false;
    deferredPrompt = null;
    notifyPromptListeners();
    try {
      await event.prompt();
      const choice = await event.userChoice;
      if (choice.outcome === "accepted") {
        setInstalled(currentInstalledState());
        return true;
      }
      return false;
    } catch {
      return false;
    }
  }, []);

  return { installed, canPrompt, promptInstall };
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useRef, useState } from "react";
import { hasStoredPwaInstalled, isStandaloneMode, markPwaInstalled } from "./pwa";

interface BeforeInstallPromptEvent extends Event {
  prompt(): Promise<void>;
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>;
}

function currentInstalledState(): boolean {
  if (hasStoredPwaInstalled()) return true;
  const nav = window.navigator as Navigator & { standalone?: boolean };
  return isStandaloneMode((query) => window.matchMedia(query).matches, Boolean(nav.standalone));
}

export interface PwaInstallState {
  installed: boolean;
  canPrompt: boolean;
  promptInstall: () => Promise<boolean>;
}

export function usePwaInstall(): PwaInstallState {
  const [installed, setInstalled] = useState(currentInstalledState);
  const [canPrompt, setCanPrompt] = useState(false);
  const promptRef = useRef<BeforeInstallPromptEvent | null>(null);

  useEffect(() => {
    const onBeforeInstallPrompt = (event: Event) => {
      event.preventDefault();
      promptRef.current = event as BeforeInstallPromptEvent;
      setCanPrompt(true);
    };
    const onAppInstalled = () => {
      markPwaInstalled();
      promptRef.current = null;
      setCanPrompt(false);
      setInstalled(true);
    };

    window.addEventListener("beforeinstallprompt", onBeforeInstallPrompt);
    window.addEventListener("appinstalled", onAppInstalled);

    const media = window.matchMedia("(display-mode: standalone)");
    const onMediaChange = () => {
      if (currentInstalledState()) setInstalled(true);
    };
    media.addEventListener?.("change", onMediaChange);

    return () => {
      window.removeEventListener("beforeinstallprompt", onBeforeInstallPrompt);
      window.removeEventListener("appinstalled", onAppInstalled);
      media.removeEventListener?.("change", onMediaChange);
    };
  }, []);

  const promptInstall = useCallback(async () => {
    const event = promptRef.current;
    if (!event) return false;
    promptRef.current = null;
    setCanPrompt(false);
    try {
      await event.prompt();
      const choice = await event.userChoice;
      if (choice.outcome === "accepted") {
        markPwaInstalled();
        setInstalled(true);
        return true;
      }
      return false;
    } catch {
      return false;
    }
  }, []);

  return { installed, canPrompt, promptInstall };
}

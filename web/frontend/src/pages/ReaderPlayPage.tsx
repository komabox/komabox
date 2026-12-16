// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useCallback, useEffect, useRef, useState } from "react";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { ReaderHost } from "../lib/useReaderHost";

export function ReaderPlayPage() {
  const { accessToken } = useReaderAuth();
  const [toast, setToast] = useState<string | null>(null);
  const toastTimer = useRef<number | null>(null);
  const notifyUser = useCallback((message: string) => {
    setToast(message);
    if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => {
      toastTimer.current = null;
      setToast(null);
    }, 3200);
  }, []);

  useEffect(
    () => () => {
      if (toastTimer.current !== null) window.clearTimeout(toastTimer.current);
    },
    [],
  );

  return (
    <ReaderHost
      mode="public"
      apiToken={accessToken}
      accessTokenOnly
      resumeFromProgress
      onNotify={(message) => notifyUser(message)}
      renderOverlay={() =>
        toast ? (
          <div
            role="status"
            className="pointer-events-none absolute bottom-6 left-1/2 z-50 max-w-[calc(100%-2rem)] -translate-x-1/2 rounded-lg border border-neutral-700 bg-neutral-900/95 px-4 py-2 text-xs text-neutral-100 shadow-xl"
          >
            {toast}
          </div>
        ) : null
      }
    />
  );
}

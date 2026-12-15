// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { TokenDialog } from "./TokenDialog";

export function ReaderTokenGate() {
  const { gateMessage, saveToken } = useReaderAuth();
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const trimmed = draft.trim();

  const handleSubmit = async () => {
    setBusy(true);
    setError(null);
    const result = await saveToken(trimmed);
    if (result === "valid") return;
    setError(
      result === "invalid"
        ? "Invalid access token. Check the token and try again."
        : "Could not verify the access token. Check your connection and try again.",
    );
    setBusy(false);
  };

  return (
    <TokenDialog
      title="Access Token Required"
      description={gateMessage || "Enter the Komabox access token to continue."}
      placeholder="Client access token..."
      value={draft}
      onChange={(next) => {
        setDraft(next);
        setError(null);
      }}
      onSubmit={handleSubmit}
      submitLabel="Unlock"
      submitDisabled={!trimmed}
      busy={busy}
      error={error}
    />
  );
}

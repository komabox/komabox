// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import { useState } from "react";
import { useReaderAuth } from "../context/ReaderAuthContext";
import { TokenDialog } from "./TokenDialog";

export function ReaderTokenGate() {
  const { gateMessage, canDismissGate, saveToken, closeTokenGate } = useReaderAuth();
  const [draft, setDraft] = useState("");
  const trimmed = draft.trim();

  return (
    <TokenDialog
      title="Client Access Token Required"
      description={gateMessage || "Enter the Komabox access token to continue."}
      placeholder="Client access token..."
      value={draft}
      onChange={setDraft}
      onClose={canDismissGate ? closeTokenGate : undefined}
      submitLabel="Unlock"
      submitDisabled={!trimmed}
      onSubmit={() => {
        if (!trimmed) return;
        saveToken(trimmed);
      }}
    />
  );
}

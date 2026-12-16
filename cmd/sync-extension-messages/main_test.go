// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import "testing"

func TestGeneratedExtensionMessagesInSync(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := syncMessages(root, true); err != nil {
		t.Fatal(err)
	}
}

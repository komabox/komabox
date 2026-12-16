// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

import test from "node:test";
import assert from "node:assert/strict";
import { isLoopbackUrl } from "../src/lib/repos.ts";

test("isLoopbackUrl detects localhost, loopback IPs, and IPv6 loopback", () => {
  assert.equal(isLoopbackUrl("http://localhost:4511"), true);
  assert.equal(isLoopbackUrl("http://127.0.0.1:4511"), true);
  assert.equal(isLoopbackUrl("http://[::1]:4511"), true);
});

test("isLoopbackUrl rejects LAN hosts, public hosts, and invalid input", () => {
  assert.equal(isLoopbackUrl("http://192.168.1.10:4511"), false);
  assert.equal(isLoopbackUrl("https://komabox.example.test"), false);
  assert.equal(isLoopbackUrl("not a url"), false);
  assert.equal(isLoopbackUrl(""), false);
});

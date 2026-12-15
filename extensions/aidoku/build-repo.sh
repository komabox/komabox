#!/usr/bin/env bash
# Copyright 2026 The Komabox Authors
# SPDX-License-Identifier: AGPL-3.0-or-later
set -euo pipefail

AIX_NAME="all.komabox-v1.aix"

rm -rf /tmp/aidoku-build /tmp/aidoku-pkg
cp -r /workspace /tmp/aidoku-build
cd /tmp/aidoku-build

DEFAULT_URL="${EXTENSION_DEFAULT_URL:-}"
DEFAULT_URL="${DEFAULT_URL%/}"
if [ -n "$DEFAULT_URL" ]; then
  sed -i "s|const DEFAULT_BASE_URL: &str = \"\";|const DEFAULT_BASE_URL: \&str = \"${DEFAULT_URL}\";|" src/lib.rs
  sed -i "/\"key\": \"server_url\"/,/}/ s|\"default\": \"\"|\"default\": \"${DEFAULT_URL}\"|" res/settings.json
  sed -i "s|http://localhost:4511|${DEFAULT_URL}|g" res/source.json
fi

cargo build --release --target wasm32-unknown-unknown

WASM_FILE="target/wasm32-unknown-unknown/release/aidoku_komabox.wasm"
if [ ! -f "$WASM_FILE" ]; then
  echo "error: compiled wasm not found at $WASM_FILE" >&2
  exit 1
fi

mkdir -p /tmp/aidoku-pkg/Payload
cp "$WASM_FILE" /tmp/aidoku-pkg/Payload/main.wasm
cp res/* /tmp/aidoku-pkg/Payload/

(cd /tmp/aidoku-pkg && zip -qr "/tmp/aidoku-pkg/${AIX_NAME}" Payload)
aidoku verify "/tmp/aidoku-pkg/${AIX_NAME}"

mkdir -p /out
aidoku build "/tmp/aidoku-pkg/${AIX_NAME}" -o /out

echo "Built Aidoku .aix and store index in /out"

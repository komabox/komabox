#!/usr/bin/env bash
# Copyright 2026 The Komabox Authors
# SPDX-License-Identifier: AGPL-3.0-or-later
set -euo pipefail

rm -rf /tmp/paperback-build
cp -r /workspace /tmp/paperback-build
cd /tmp/paperback-build

DEFAULT_URL="${EXTENSION_DEFAULT_URL:-}"
DEFAULT_URL="${DEFAULT_URL%/}"
if [ -n "$DEFAULT_URL" ]; then
  sed -i "s|export const DEFAULT_SERVER_URL = \"\";|export const DEFAULT_SERVER_URL = \"${DEFAULT_URL}\";|" src/Komabox/KomaboxSettings.ts
fi

npm install --no-audit --no-fund
./node_modules/.bin/tsc --noEmit
./node_modules/.bin/paperback-cli bundle

if [ ! -d bundles ]; then
  echo "error: bundles directory not found after paperback-cli bundle" >&2
  exit 1
fi

mkdir -p /out
cp -r bundles/* /out/

echo "Built Paperback 0.9 repository artifacts in /out"

#!/usr/bin/env bash
# Copyright 2026 The Komabox Authors
# SPDX-License-Identifier: AGPL-3.0-or-later
set -euo pipefail

rm -rf /tmp/paperback-08-build
cp -r /workspace /tmp/paperback-08-build
cd /tmp/paperback-08-build

DEFAULT_URL="${EXTENSION_DEFAULT_URL:-}"
DEFAULT_URL="${DEFAULT_URL%/}"
if [ -n "$DEFAULT_URL" ]; then
  sed -i "s|http://localhost:4511|${DEFAULT_URL}|g" src/Komabox/KomaboxSettings.ts
fi

npm install --no-audit --no-fund
./node_modules/.bin/tsc --noEmit
./node_modules/.bin/paperback bundle

if [ ! -d bundles ]; then
  echo "error: bundles directory not found after paperback bundle" >&2
  exit 1
fi

mkdir -p /out
cp -r bundles/* /out/

echo "Built Paperback 0.8 repository artifacts in /out"

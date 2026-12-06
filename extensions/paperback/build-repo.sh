#!/usr/bin/env bash
set -euo pipefail

rm -rf /tmp/paperback-build
cp -r /workspace /tmp/paperback-build
cd /tmp/paperback-build

DEFAULT_URL="${EXTENSION_DEFAULT_URL%/}"
if [ -n "$DEFAULT_URL" ]; then
  sed -i "s|http://localhost:8080|${DEFAULT_URL}|g" src/Komabox/KomaboxSettings.ts
fi

npm install --no-audit --no-fund
npx paperback bundle

mkdir -p /out
if [ -d builds ]; then
  cp -r builds/* /out/
elif [ -d dist ]; then
  cp -r dist/* /out/
fi

echo "Built Paperback 0.9 repository artifacts in /out"

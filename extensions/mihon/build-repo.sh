#!/usr/bin/env bash
# Copyright 2026 The Komabox Authors
# SPDX-License-Identifier: AGPL-3.0-or-later
set -euo pipefail

PKG="eu.kanade.tachiyomi.extension.all.komabox"
VERSION_CODE=106001
VERSION_NAME="1.6.1"
EXT_LIB="1.6"
APK_NAME="tachiyomi-all.komabox-v${VERSION_NAME}.apk"
KEYSTORE="/secrets/mihon.jks"
ALIAS="${KEYSTORE_ALIAS:-komabox}"
PASS="${KEYSTORE_PASS:-komabox-dev-pass}"

rm -rf /tmp/mihon-build
cp -r /workspace /tmp/mihon-build
cd /tmp/mihon-build

DEFAULT_URL="${EXTENSION_DEFAULT_URL:-}"
DEFAULT_URL="${DEFAULT_URL%/}"
if [ -n "$DEFAULT_URL" ]; then
  sed -i "s|http://10.0.2.2:8080|${DEFAULT_URL}|g" \
    src/main/kotlin/eu/kanade/tachiyomi/extension/all/komabox/Komabox.kt
fi

gradle --no-daemon assembleRelease

mkdir -p /secrets /out/apk /out/icon

if [ ! -f "$KEYSTORE" ]; then
  keytool -genkeypair -v \
    -keystore "$KEYSTORE" \
    -storepass "$PASS" \
    -keypass "$PASS" \
    -alias "$ALIAS" \
    -keyalg RSA -keysize 2048 -validity 10000 \
    -dname "CN=Komabox, OU=Extension, O=Komabox, L=Local, ST=Local, C=US"
fi

UNSIGNED_APK=$(find build/outputs/apk/release -name '*-unsigned.apk' | head -n 1)
if [ -z "$UNSIGNED_APK" ]; then
  echo "error: unsigned release APK not found" >&2
  exit 1
fi
ALIGNED_APK="/tmp/aligned.apk"
SIGNED_APK="/out/apk/${APK_NAME}"

rm -f /out/apk/*.apk /out/apk/*.apk.idsig
zipalign -f -p 4 "$UNSIGNED_APK" "$ALIGNED_APK"
apksigner sign \
  --v4-signing-enabled false \
  --ks "$KEYSTORE" \
  --ks-key-alias "$ALIAS" \
  --ks-pass "pass:${PASS}" \
  --key-pass "pass:${PASS}" \
  --out "$SIGNED_APK" \
  "$ALIGNED_APK"

FINGERPRINT=$(keytool -list -v -keystore "$KEYSTORE" -storepass "$PASS" -alias "$ALIAS" \
  | awk -F'SHA256: ' '/SHA256:/{print $2; exit}' \
  | tr -d ':' \
  | tr '[:upper:]' '[:lower:]')

BASE_URL="${DEFAULT_URL:-http://10.0.2.2:8080}"

python3 /tmp/mihon-build/generate-store.py \
  "$PKG" "$APK_NAME" "$VERSION_CODE" "$VERSION_NAME" "$EXT_LIB" "$FINGERPRINT" "$BASE_URL"

echo "Built Mihon APK and store metadata in /out (fingerprint: ${FINGERPRINT})"

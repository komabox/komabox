#!/usr/bin/env bash
# Copyright 2026 The Komabox Authors
# SPDX-License-Identifier: AGPL-3.0-or-later
set -euo pipefail

PKG="eu.kanade.tachiyomi.extension.all.komabox"
VERSION_CODE=106001
VERSION_NAME="1.6.1"
EXT_LIB="1.6"
APK_NAME="tachiyomi-all.komabox-v${VERSION_NAME}.apk"
JAR_NAME="tachiyomi-all.komabox-v${VERSION_NAME}.jar"
KEYSTORE="/secrets/mihon.jks"
ALIAS="${KEYSTORE_ALIAS:-komabox}"
PASS="${KEYSTORE_PASS:-komabox-dev-pass}"

rm -rf /tmp/mihon-build
cp -r /workspace /tmp/mihon-build
cd /tmp/mihon-build

DEFAULT_URL="${EXTENSION_DEFAULT_URL:-}"
DEFAULT_URL="${DEFAULT_URL%/}"
if [ -n "$DEFAULT_URL" ]; then
  sed -i "s|private const val DEFAULT_BASE_URL = \"\"|private const val DEFAULT_BASE_URL = \"${DEFAULT_URL}\"|" \
    src/main/kotlin/eu/kanade/tachiyomi/extension/all/komabox/Komabox.kt
fi

gradle --no-daemon assembleRelease

mkdir -p /secrets /out/apk /out/jar /out/icon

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

UNSIGNED_JAR="/tmp/unsigned.jar"
SIGNED_JAR="/out/jar/${JAR_NAME}"

MERGED_MANIFEST=$(find build/intermediates/merged_manifest/release -name 'AndroidManifest.xml' | head -n 1)
if [ -z "$MERGED_MANIFEST" ]; then
  echo "error: merged release AndroidManifest.xml not found" >&2
  exit 1
fi

python3 - "$MERGED_MANIFEST" "$UNSIGNED_APK" "$UNSIGNED_JAR" <<'PY'
import sys, zipfile
from pathlib import Path

manifest_path = Path(sys.argv[1])
apk_path = Path(sys.argv[2])
out_path = Path(sys.argv[3])

written = set()
with zipfile.ZipFile(out_path, "w", compression=zipfile.ZIP_DEFLATED) as jar:
    jar.write(manifest_path, "AndroidManifest.xml")
    written.add("AndroidManifest.xml")

    class_roots = [
        Path("build/tmp/kotlin-classes/release"),
        *sorted(Path("build/intermediates/javac/release").glob("*/classes")),
    ]
    for root in class_roots:
        if not root.is_dir():
            continue
        for f in sorted(root.rglob("*.class")):
            rel = f.relative_to(root).as_posix()
            if rel not in written:
                jar.write(f, rel)
                written.add(rel)

    with zipfile.ZipFile(apk_path, "r") as apk:
        for info in sorted(apk.infolist(), key=lambda i: i.filename):
            name = info.filename
            if name.endswith("/") or name in written:
                continue
            if name.startswith("res/") or name.startswith("assets/") or name == "resources.arsc":
                jar.writestr(name, apk.read(name))
                written.add(name)
PY

rm -f /out/jar/*.jar /out/jar/*.jar.idsig
apksigner sign \
  --v1-signing-enabled true \
  --v2-signing-enabled false \
  --v3-signing-enabled false \
  --v4-signing-enabled false \
  --min-sdk-version 26 \
  --ks "$KEYSTORE" \
  --ks-key-alias "$ALIAS" \
  --ks-pass "pass:${PASS}" \
  --key-pass "pass:${PASS}" \
  --out "$SIGNED_JAR" \
  "$UNSIGNED_JAR"

FINGERPRINT=$(keytool -list -v -keystore "$KEYSTORE" -storepass "$PASS" -alias "$ALIAS" \
  | awk -F'SHA256: ' '/SHA256:/{print $2; exit}' \
  | tr -d ':' \
  | tr '[:upper:]' '[:lower:]')

BASE_URL="${DEFAULT_URL:-http://10.0.2.2:4511}"

python3 /tmp/mihon-build/generate-store.py \
  "$PKG" "$APK_NAME" "$VERSION_CODE" "$VERSION_NAME" "$EXT_LIB" "$FINGERPRINT" "$BASE_URL" \
  --jar-name "$JAR_NAME"

echo "Built Mihon APK, JVM JAR, and store metadata in /out (fingerprint: ${FINGERPRINT})"

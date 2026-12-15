# Building Client Extensions

Komabox includes thin client extensions for **Mihon**, **Aidoku**, **Paperback** under `extensions/`. Each extension is built in an isolated Docker Compose profile and outputs a self-hosted repository into `./repo/{client}/`, which Komabox serves automatically at `/repo/{client}`.

## Optional: Pre-fill Default Server URL

By default, freshly built extensions leave the Server URL unset and show a clear message asking the user to open extension settings and enter their Komabox server URL. Before building, you can set `EXTENSION_DEFAULT_URL` in `.env` (for example, `http://192.168.1.10:4511` or `https://komabox.example.com`) so freshly installed extensions default to your Komabox server:

```dotenv
EXTENSION_DEFAULT_URL=http://192.168.1.10:4511
```

- If left blank, extensions have no configured server URL and fail fast with setup instructions instead of pointing at localhost.
- All clients allow changing the Komabox Server URL and optional Access Token directly in extension settings after installation.
- Komabox dynamically substitutes `__BASE_URL__` in served `.json` repo indexes from the incoming request (`Host` and `X-Forwarded-Proto`). For Mihon's binary `index.pb`, `EXTENSION_DEFAULT_URL` is baked in at build time.

## Build with Docker Compose

Run any builder on demand, or build everything alongside the server:

```sh
# Mihon APK + repo (./repo/mihon/)
docker compose --profile mihon run --rm --build mihon-builder

# Aidoku WASM .aix + repo (./repo/aidoku/)
docker compose --profile aidoku run --rm --build aidoku-builder

# Paperback 0.9 bundle + repo (./repo/paperback/)
docker compose --profile paperback run --rm --build paperback-builder

# Paperback 0.8 bundle + repo (./repo/paperback-08/)
docker compose --profile paperback-08 run --rm --build paperback-08-builder

# Start the server and build all extensions
docker compose --profile all up --build -d
```

> [!NOTE]
> The repository's `compose.yml` mounts `./repo` at `/repo:ro` (or reads `KOMABOX_REPO_DIR`, default `./repo`, when run locally), so newly built artifacts are served immediately without restarting Komabox. If you started from the minimal Quick Start `compose.yml` in [README.md](README.md), add `- ./repo:/repo:ro` under `volumes:` to serve self-hosted extensions.

## Extension Details

### Mihon (`extensions/mihon`)

- **Stack**: Kotlin `HttpSource` + `ConfigurableSource` targeting `extensions-lib` `1.6` (Gradle + Android SDK).
- **Platform**: `deploy/compose.mihon.yml` pins `platform: linux/amd64` for the Android SDK build tools (works via emulation on Apple Silicon/ARM hosts).
- **Signing keystore**: `build-repo.sh` signs the release APK using `./secrets/mihon.jks` (auto-generated on first run with alias `komabox` and password `komabox-dev-pass`). Keep `./secrets/mihon.jks` intact across rebuilds so Android/Mihon accepts extension updates without uninstalling.
- **Output**: `./repo/mihon/` (`apk/`, `jar/`, `icon/`, `index.min.json`, `index.json`, `index.pb`, `repo.json`).

### Aidoku (`extensions/aidoku`)

- **Stack**: `#![no_std]` Rust compiled to `wasm32-unknown-unknown`, verified and packaged with `aidoku-cli`.
- **Output**: `./repo/aidoku/` (`all.komabox-v1.aix`, `index.json`, icons).

### Paperback 0.9 (`extensions/paperback`)

- **Stack**: TypeScript targeting Paperback 0.9 (`@paperback/types` and `@paperback/toolchain`), bundled with `paperback-cli bundle`.
- **Output**: `./repo/paperback/` (`versioning.json` and compiled JS bundles).

### Paperback 0.8 (`extensions/paperback-08`)

- **Stack**: TypeScript targeting Paperback 0.8 (`@paperback/types` and `@paperback/toolchain` `0.8.7`), bundled with `paperback bundle`.
- **Output**: `./repo/paperback-08/` (`versioning.json` and compiled JS bundles).

## Build Locally (without Docker)

The `build-repo.sh` scripts are written for the Docker builder containers (`/workspace`, `/out`, `/secrets`). To build directly from source on your host, run the commands below from the repository root; Komabox serves `./repo/{client}/` automatically (override with `KOMABOX_REPO_DIR`).

### Mihon

**Prerequisites:**
- **JDK 21** (includes `keytool`)
- **Gradle 8.14+**
- **Android SDK** with `platforms;android-36` and `build-tools;36.0.0` (`ANDROID_HOME` set, and `$ANDROID_HOME/build-tools/36.0.0` on `PATH` for `zipalign` and `apksigner`)
- **Python 3**

**Build & package:**

```sh
# 1. Build unsigned release APK
(cd extensions/mihon && gradle --no-daemon assembleRelease)

# 2. Create a local dev keystore once (skip if secrets/mihon.jks already exists)
mkdir -p secrets repo/mihon/apk repo/mihon/icon
keytool -genkeypair -v \
  -keystore secrets/mihon.jks \
  -storepass komabox-dev-pass -keypass komabox-dev-pass \
  -alias komabox -keyalg RSA -keysize 2048 -validity 10000 \
  -dname "CN=Komabox, OU=Extension, O=Komabox, L=Local, ST=Local, C=US"

# 3. Align and sign the APK
APK_NAME="tachiyomi-all.komabox-v1.6.1.apk"
UNSIGNED_APK=$(find extensions/mihon/build/outputs/apk/release -name '*-unsigned.apk' | head -n 1)
zipalign -f -p 4 "$UNSIGNED_APK" /tmp/aligned.apk
apksigner sign --v4-signing-enabled false \
  --ks secrets/mihon.jks --ks-key-alias komabox \
  --ks-pass pass:komabox-dev-pass --key-pass pass:komabox-dev-pass \
  --out "repo/mihon/apk/${APK_NAME}" /tmp/aligned.apk

# 4. Generate store metadata and icon into repo/mihon/
FINGERPRINT=$(keytool -list -v -keystore secrets/mihon.jks -storepass komabox-dev-pass -alias komabox \
  | awk -F'SHA256: ' '/SHA256:/{print $2; exit}' | tr -d ':' | tr '[:upper:]' '[:lower:]')
python3 extensions/mihon/generate-store.py \
  eu.kanade.tachiyomi.extension.all.komabox "$APK_NAME" 106001 1.6.1 1.6 \
  "$FINGERPRINT" "${EXTENSION_DEFAULT_URL:-http://10.0.2.2:4511}" \
  --out-dir repo/mihon
```

### Aidoku

**Prerequisites:**
- **Rust** (`rustup` + `cargo`) with the `wasm32-unknown-unknown` target
- **`aidoku-cli`**
- **`zip`**

One-time toolchain setup:

```sh
rustup target add wasm32-unknown-unknown
cargo install --git https://github.com/Aidoku/aidoku-rs aidoku-cli
```

**Build & package:**

```sh
(cd extensions/aidoku && cargo build --release --target wasm32-unknown-unknown)
rm -rf /tmp/aidoku-pkg && mkdir -p /tmp/aidoku-pkg/Payload
cp extensions/aidoku/target/wasm32-unknown-unknown/release/aidoku_komabox.wasm /tmp/aidoku-pkg/Payload/main.wasm
cp extensions/aidoku/res/* /tmp/aidoku-pkg/Payload/
(cd /tmp/aidoku-pkg && zip -qr all.komabox-v1.aix Payload)
aidoku verify /tmp/aidoku-pkg/all.komabox-v1.aix
mkdir -p repo/aidoku
aidoku build /tmp/aidoku-pkg/all.komabox-v1.aix -o repo/aidoku
```

### Paperback 0.9

**Prerequisites:**
- **Node.js 22+** with **npm**

**Build & package:**

```sh
npm --prefix extensions/paperback install
npm --prefix extensions/paperback run typecheck
npm --prefix extensions/paperback run build
mkdir -p repo/paperback
cp -r extensions/paperback/bundles/* repo/paperback/
```

### Paperback 0.8

**Prerequisites:**
- **Node.js 22+** with **npm**

**Build & package:**

```sh
npm --prefix extensions/paperback-08 install
npm --prefix extensions/paperback-08 run typecheck
npm --prefix extensions/paperback-08 run build
mkdir -p repo/paperback-08
cp -r extensions/paperback-08/bundles/* repo/paperback-08/
```

## Repository URLs

Once built, add the corresponding repository URL in your reader app (also shown in the Web Admin Dashboard under **Settings & Extensions**):

| Client | Repository URL |
| --- | --- |
| **Mihon** | `http://<your-komabox-host>/repo/mihon/index.min.json` |
| **Aidoku** | `http://<your-komabox-host>/repo/aidoku/index.json` |
| **Paperback 0.9** | `http://<your-komabox-host>/repo/paperback/versioning.json` |
| **Paperback 0.8** | `http://<your-komabox-host>/repo/paperback-08/versioning.json` |

## Rebuilding

Re-run the relevant `docker compose --profile <client> run --rm --build <client>-builder` command after editing extension source code or changing `EXTENSION_DEFAULT_URL`. Docker volumes cache Gradle, Cargo, and npm dependencies between runs.

Both `repo/` and `secrets/` are ignored by `.gitignore` and should never be committed.

# Komabox

Self-hosted manga torrent aggregation and streaming server written in Go, supporting **TorBox Debrid** (HTTP `Range` streaming) and **embedded P2P BitTorrent** (selective per-file & piece-prioritized streaming), exposed to **Mihon**, **Aidoku**, and **Paperback 0.9** with an embedded Web Admin Dashboard. The torrent indexer is configurable, so Komabox works with any compatible mirror.

## Features

- **Configurable Indexer Discovery**: Nyaa-compatible HTML scraper (`3_0`–`3_3`, `id` / `seeders` / `leechers` / `downloads`) with RSS fallback, lazy `.torrent` bencode inspection (splits multi-volume batches immediately without downloading payloads), and AniList GraphQL enrichment + manual mapping overrides. Searches query the configured mirror's torrent titles directly (use romaji, Japanese, or foreign keywords for Raw/Non-English releases, or browse without a query), while AniList matching and cached release grouping cover English, Romaji, Native, and Synonym titles.
- **Debrid & Selective P2P Streaming**: Provider-agnostic `DebridClient` (`TorBox` v1) + `anacrolix/torrent` with tail-piece prioritization for `.cbz`/`.zip`, pure-Go `.cbr`/`.rar` (`rardecode/v2`), loose image directories, and a 6s grace window with live PNG status placeholders.
- **Unified Torrent Storage**: One managed `torrents/` library with real-disk quota accounting. Storage limit `0` means unlimited (nothing auto-deleted); otherwise least-recently-used unpinned torrents are evicted. Pin any torrent to exempt it, adopted folders/`.torrent` files are added via explicit Rescan & Adopt, and a separate bounded Debrid RAR cache lives under `data/debrid`.
- **Embedded Web Admin UI**: React SPA at `/` with Downloads & Queue, Catalog Browse & Reader, API Explorer, Mappings, Storage & Cache, and Settings & Extensions (runtime-configurable indexer mirror, TorBox API key, P2P limits, uncached policy, and Home browse order).
- **Modular Extension Builders**: Isolated Docker Compose profiles for Mihon (`--profile mihon`), Aidoku (`--profile aidoku`), Paperback 0.9 (`--profile paperback`), or `--profile all`. Self-hosted `/repo/{client}` routes auto-detect the request scheme/host (including `X-Forwarded-Proto`), and all clients allow editing the server URL directly in extension settings.

## Quick Start

```sh
cp .env.example .env
docker compose up --build -d
```

`.env` only holds bootstrap settings (`KOMABOX_PORT`, optional `KOMABOX_ADMIN_KEY`, optional `KOMABOX_ACCESS_TOKEN`, optional non-Docker `KOMABOX_TORRENT_DIR`, and Docker `PUID`/`PGID`). Runtime settings (TorBox API key, Nyaa mirror, storage limits, P2P limits, Home browse order, etc.) are configured in the Web Admin Dashboard under **Settings & Extensions**.

> [!NOTE]
> In Linux, you may run into permission issue for the torrent directory if you want to access it. If so, set `PUID`/`PGID` in `.env` (default `65532`) to your host `id -u` / `id -g` and ensure `./torrents` and `komabox_data` are owned by the same UID.

Build extension repositories on demand (optionally set `EXTENSION_DEFAULT_URL` in `.env` first to pre-fill your Komabox Server URL in the built extensions):

```sh
# Mihon APK + repo (./repo/mihon/)
docker compose --profile mihon run --rm --build mihon-builder

# Aidoku WASM .aix + repo (./repo/aidoku/)
docker compose --profile aidoku run --rm --build aidoku-builder

# Paperback 0.9 bundle (./repo/paperback/)
docker compose --profile paperback run --rm --build paperback-builder

# Build all extensions alongside the server
docker compose --profile all up --build -d
```

## Run Locally (without Docker)

### Prerequisites

- **Go 1.27+**
- **Node.js 26+** with **pnpm** (only needed to build the embedded dashboard)
- Optional: a TorBox API key for Debrid playback

The Go server embeds the compiled dashboard from `web/dist` (`//go:embed`), so a fresh checkout must build the frontend before `go build`/`go run`.

### 1. Configure environment

The local server reads environment variables directly and **does not load `.env` automatically** (`.env` is for Docker Compose). Either export variables yourself or source the file:

```sh
cp .env.example .env

# Option A: one-off environment
KOMABOX_ADMIN_KEY=change-me CGO_ENABLED=0 go run ./cmd/server

# Option B: export everything in .env for this shell
set -a
source .env
set +a
CGO_ENABLED=0 go run ./cmd/server
```

Useful local variables:

| Variable | Default | Notes |
| --- | --- | --- |
| `KOMABOX_ADDR` | `:8080` | HTTP listen address. `KOMABOX_PORT` is Docker-only. |
| `KOMABOX_DATA_DIR` | `./data` | SQLite DB, bolt piece-completion DB, and Debrid RAR cache. |
| `KOMABOX_DB_PATH` | `./data/komabox.db` | Override the SQLite path independently. |
| `KOMABOX_TORRENT_DIR` | `./torrents` | Single managed torrent library. |
| `KOMABOX_REPO_DIR` | `./repo` | Generated extension repositories served at `/repo/...`. |
| `KOMABOX_ADMIN_KEY` | unset | Protects `/admin/api/*` and the dashboard. Falls back to `KOMABOX_ACCESS_TOKEN` if unset. |
| `KOMABOX_ACCESS_TOKEN` | unset | Protects `/api/v1/*`; the admin key is also accepted. |
| `KOMABOX_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |

Docker-only values in `.env` (`PUID`, `PGID`, `KOMABOX_PORT`, `EXTENSION_DEFAULT_URL`) are ignored by the local server.

### 2. Build the embedded dashboard

```sh
pnpm --dir web/frontend install
pnpm --dir web/frontend build
```

This writes `web/dist`, which is embedded into the Go binary. Re-run it after frontend changes.

For active UI development, run Vite separately instead of rebuilding each time:

```sh
# Terminal 1: Go API server
CGO_ENABLED=0 go run ./cmd/server

# Terminal 2: Vite dev server (proxies /api, /admin, /healthz, /repo to :8080)
pnpm --dir web/frontend dev
```

Open the Vite URL (usually `http://localhost:5173`) for the live UI, or `http://localhost:8080` for the built dashboard served by Go.

### 3. Run the server

```sh
CGO_ENABLED=0 go run ./cmd/server
```

Komabox creates `data/` and `torrents/` automatically. Then:

1. Open `http://localhost:8080`.
2. Enter the admin key if you set one.
3. Configure TorBox, the Nyaa mirror, storage limit, and seeding/P2P settings under **Settings & Extensions**.
4. Add existing files to `torrents/` and use **Storage → Rescan & Adopt** to register them, or start reading from Browse to download on demand.

### 4. Reset local state

Stop the server, then delete runtime state as needed:

```sh
rm -rf data/       # SQLite DB, bolt piece-completion DB, and Debrid cache
rm -rf torrents/   # only if you want to delete the torrent library
```

You do **not** need the Docker `chown` step for local runs.

### 5. Tests and build

```sh
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go build ./...
```

## Responsible Use

Komabox is a self-hosted tool. It does not host, bundle, or distribute any manga, torrents, or other copyrighted content — it only indexes and streams files that you point it at.

- **You are responsible for the content you index and access.** Use Komabox only for material you have the right to download, stream, or archive.
- Respect the terms of service of any indexer, tracker, or Debrid provider you configure.
- Do not operate a public instance that indexes or serves content you do not have rights to.
- You choose which indexer mirror to configure; no content source is bundled with this project.

## License

Licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0-or-later)**. See [LICENSE](LICENSE) for the full text.

Copyright 2026 The Komabox Authors

The Komabox name and logo are not licensed for use by third parties except as permitted under Section 7(e) of the GNU Affero General Public License v3.0.

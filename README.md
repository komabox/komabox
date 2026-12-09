<p align="center">
  <img src="assets/logo.svg" alt="Komabox" width="96" height="96" />
</p>

# Komabox

Self-hosted manga torrent aggregation and streaming server written in Go, supporting **multi-provider Debrid** (TorBox, Premiumize, Real-Debrid, AllDebrid, Debrid-Link; HTTP `Range` streaming) and **embedded P2P BitTorrent** (selective per-file & piece-prioritized streaming), exposed to **Mihon**, **Aidoku**, and **Paperback 0.9** with an embedded Web Admin Dashboard. The torrent indexer is configurable, so Komabox works with any compatible mirror.

## Features

- **Configurable Indexer Discovery**: Nyaa-compatible HTML scraper (`3_0`–`3_3`, `id` / `seeders` / `leechers` / `downloads`) with RSS fallback, lazy `.torrent` bencode inspection (splits multi-volume batches immediately without downloading payloads), and AniList GraphQL enrichment + manual mapping overrides. Searches query the configured mirror's torrent titles directly (use romaji, Japanese, or foreign keywords for Raw/Non-English releases, or browse without a query), while AniList matching and cached release grouping cover English, Romaji, Native, and Synonym titles.
- **Debrid & Selective P2P Streaming**: Priority-ordered multi-provider `DebridClient` (`TorBox`, `Premiumize`, `Real-Debrid`, `AllDebrid`, `Debrid-Link`) + `anacrolix/torrent` with tail-piece prioritization for `.cbz`/`.zip`, pure-Go `.cbr`/`.rar` (`rardecode/v2`), loose image directories, and a 6s grace window with live PNG status placeholders.
- **Unified Torrent Storage**: One managed `torrents/` library with real-disk quota accounting. Storage limit `0` means unlimited (nothing auto-deleted); otherwise least-recently-used unpinned torrents are evicted. Pin any torrent to exempt it, adopted folders/`.torrent` files are added via explicit Rescan & Adopt, and a separate bounded Debrid RAR cache lives under `data/debrid`.
- **Embedded Web Admin UI**: React SPA at `/` with Downloads & Queue, Catalog Browse & Reader, API Explorer, Mappings, Storage & Cache, Live Logs Viewer (filtering, request tracing, SSE streaming, export), **Services** (Debrid providers & priority order), and **Settings & Extensions** (runtime-configurable indexer mirror, P2P limits, uncached policy, log level/format, and Home browse order).
- **Modular Extension Builders**: Isolated Docker Compose profiles for Mihon (`--profile mihon`), Aidoku (`--profile aidoku`), Paperback 0.9 (`--profile paperback`), or `--profile all`. Self-hosted `/repo/{client}` routes auto-detect the request scheme/host (including `X-Forwarded-Proto`), and all clients allow editing the server URL directly in extension settings.

## Supported Debrid Providers

| Provider | Cache Check | Status |
| --- | --- | --- |
| **TorBox** | Bulk cache check | Tested |
| **Premiumize** | Bulk cache check | Untested |
| **Real-Debrid** | On-demand probe | Untested |
| **AllDebrid** | On-demand probe | Untested |
| **Debrid-Link** | On-demand probe | Untested |

- **On-demand probe providers** do not offer a bulk cache-check API. Komabox checks availability when you open a release and follows your **Uncached Policy** if uncached (deletes the probe and falls back to P2P by default, or keeps it queued on the provider in **Debrid-Only** mode).
- **Untested providers** were implemented from their official API documentation without a live account. If you already have an account, please report whether a provider works (or any issues you encounter) on [GitHub Issues](https://github.com/komabox/komabox/issues), or support live testing via [Ko-fi](https://ko-fi.com/erid3) with a note mentioning the provider.

## Quick Start

### Launch Server with Docker Compose
```sh
cp .env.example .env
# edit .env if desired, then run:
docker compose up --build -d
```

Then open `http://localhost:8080` in your browser. The default access key and admin key is unset, so you can set one in `.env` or leave it blank for no authentication.

Runtime settings are configured in the Web Admin Dashboard: Debrid providers under **Services**, and the Nyaa mirror, storage limits, P2P limits, and Home browse order under **Settings & Extensions**.

> [!NOTE]
> In Linux, you may run into permission issue for the torrent directory if you want to access it. If so, set `PUID`/`PGID` in `.env` (default `65532`) to your host `id -u` / `id -g` and ensure `./torrents` and `komabox_data` are owned by the same UID.

### Install Client Extensions

Add the pre-built GitHub Pages repository URL for your reader app, then open the Komabox extension's settings in the app and set your **Komabox Server URL** (and optional **Access Token** if configured):

| Client | Repository URL |
| --- | --- |
| **Mihon** | `https://komabox.github.io/komabox/mihon/index.min.json` |
| **Aidoku** | `https://komabox.github.io/komabox/aidoku/index.json` |
| **Paperback** | `https://komabox.github.io/komabox/paperback/versioning.json` |

Prefer to build and self-host the extensions yourself via Docker Compose?

```sh
# Build all extensions alongside the server (or use --profile mihon|aidoku|paperback)
docker compose --profile all up --build -d
```

See [EXTENSION.md](EXTENSION.md) for individual builder commands, pre-filling `EXTENSION_DEFAULT_URL`, signing keystores, and self-hosted `/repo/{client}` URLs.

## Run Locally (without Docker)

### Prerequisites

- **Go 1.27+**
- **Node.js 22.12+** (to build the embedded dashboard)

The Go server embeds the compiled dashboard from `web/dist`, so a fresh checkout must build the frontend before `go build`/`go run`.

### 1. Configure environment

The local server reads environment variables directly and **does not load `.env` automatically**. Either export variables yourself or source the file:

```sh
cp .env.example .env

set -a; source .env; set +a
CGO_ENABLED=0 go run ./cmd/server
```

Useful local variables:

| Variable | Default | Notes |
| --- | --- | --- |
| `KOMABOX_PORT` | `8080` | HTTP listen port (set `KOMABOX_ADDR` to override the full bind address, e.g. `127.0.0.1:8080`). |
| `KOMABOX_TORRENT_DIR` | `./torrents` | Single managed torrent library. |
| `KOMABOX_ADMIN_KEY` | unset | Protects `/admin/api/*` and the dashboard. |
| `KOMABOX_ACCESS_TOKEN` | unset | Protects `/api/v1/*` (and admin if `KOMABOX_ADMIN_KEY` is unset). |
| `KOMABOX_LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn`, `error`, `fatal`, or `silent` (also adjustable at runtime in the dashboard). |
| `KOMABOX_LOG_FORMAT` | `text` | Console output format: `text` (human-readable) or `json` (structured). |
| `KOMABOX_LOG_SENSITIVE_INFO` | `false` | When `false`, API keys, tokens, and credentials are automatically redacted from console and viewer logs. |
| `KOMABOX_LOG_VIEWER_MAX_MB` | `20` | Disk budget (MiB) for rolling structured logs under `data/logs` feeding the dashboard **Logs** page (`0` disables the viewer). |

Docker-only values in `.env` (`PUID`, `PGID`) are ignored by the local server.

### 2. Build the embedded dashboard

```sh
npm --prefix web/frontend install
npm --prefix web/frontend run build
```

This writes `web/dist`, which is embedded into the Go binary. Re-run it after frontend changes.

For active UI development, run Vite separately instead of rebuilding each time:

```sh
# Terminal 1: Go API server
CGO_ENABLED=0 go run ./cmd/server

# Terminal 2: Vite dev server (proxies /api, /admin, /healthz, /repo to :8080)
npm --prefix web/frontend run dev
```

Open the Vite URL (usually `http://localhost:5173`) for the live UI, or `http://localhost:8080` for the built dashboard served by Go.

### 3. Run the server

```sh
CGO_ENABLED=0 go run ./cmd/server
```

Komabox creates `data/` and `torrents/` automatically. Then:

1. Open `http://localhost:8080`.
2. Enter the admin key if you set one.
3. Configure Debrid providers under **Services**, and the Nyaa mirror, storage limit, and seeding/P2P settings under **Settings & Extensions**.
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

## Support

If you find Komabox useful, consider supporting development on [Ko-fi](https://ko-fi.com/erid3).

## License

Licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0-or-later)**. See [LICENSE](LICENSE) for the full text.

Copyright 2026 The Komabox Authors

The Komabox name and logo are not licensed for use by third parties except as permitted under Section 7(e) of the GNU Affero General Public License v3.0.

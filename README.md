<div align="center">
<a href="https://komabox.github.io/komabox">
  <img src="assets/logo.svg" alt="Komabox" width="96" height="96" />
</a>

# Komabox

**Self-hosted manga streaming & aggregator**

<a href="https://github.com/komabox/komabox/actions/workflows/ci.yml"><img src="https://github.com/komabox/komabox/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
<a href="https://github.com/komabox/komabox/releases"><img src="https://img.shields.io/github/v/release/komabox/komabox" alt="Latest release"></a>
<a href="https://github.com/komabox/komabox/pkgs/container/komabox"><img src="https://img.shields.io/badge/ghcr.io-komabox%2Fkomabox-2496ED?logo=docker&amp;logoColor=white" alt="Docker image"></a>
<br/>
<a href="https://go.dev/"><img src="https://img.shields.io/github/go-mod/go-version/komabox/komabox?logo=go&amp;logoColor=white" alt="Go 1.27+"></a>
<a href="LICENSE"><img src="https://img.shields.io/github/license/komabox/komabox" alt="License"></a>

Read manga directly from **[Nyaa](https://en.wikipedia.org/wiki/Nyaa_Torrents)** on the browser, [Mihon](https://mihon.app/), [Aidoku](https://aidoku.app/), and [Paperback](https://paperback.moe/) <br/>with a self-hosted indexer, debrid services, and BitTorrent.
</div>

## Features

- Stream directly from Debrid providers or embedded BitTorrent without waiting for full downloads
- Official extensions for Mihon, Aidoku, and Paperback (pre-built or self-hosted)
- Built-in web dashboard with a browser reader (built on the open-source [komabox-reader](https://github.com/komabox/reader) library) for downloads, library organization, storage, live logs, and runtime settings
- Nyaa mirror indexing with series matching and grouping enriched with AniList metadata
- Reads `.cbz`, `.zip`, `.cbr`, `.rar`, and loose image folders out of the box
- Managed local storage with disk limits, automatic cleanup, pinning, and existing file adoption
- Optional server-side page downscaling in the browser and client extensions to save bandwidth

## Quick Start

> [!WARNING]
> Komabox is currently in pre-release. There may be breaking changes and bugs between updates. Please report any issues on [GitHub Issues](https://github.com/komabox/komabox/issues), thank you!

### Launch Server with Docker Compose

```yaml
services:
  komabox:
    image: ghcr.io/komabox/komabox:latest
    container_name: komabox
    restart: unless-stopped
    ports:
      - "4511:4511"
    env_file:
      - path: .env
        required: false
    volumes:
      - ./data:/data           # Database, caches, and logs
      - ./torrents:/torrents   # P2P downloads and adopted files
```

Copy [.env.example](.env.example) to `.env`. Then:

- **Recommended**: Admin Dashboard – Set `KOMABOX_ADMIN_KEY` (e.g. `openssl rand -hex 16`) to enable the dashboard. Everything else can be configured in the setup wizard and dashboard, note that dashboard edits take precedence over `.env`.
- **Headless**: `.env` only – Leave the admin key blank to keep the admin dashboard disabled, and set `KOMABOX_NYAA_URL` (plus any optional Debrid API keys or limits).

> [!TIP]
> Set `KOMABOX_PUBLIC_URL` to the accessible URL such as `http://192.168.1.100:4511` or `https://komabox.example.com`. If exposing Komabox to the Internet, set `KOMABOX_ACCESS_TOKEN` to block any unauthorized access to the server.

Then run:

```sh
docker compose up -d
```

On first launch, open the admin dashboard at `http://localhost:4511/admin` to configure the indexer, preferences, and debrid providers. The first-time setup wizard will guide you through the process.

You can start reading manga at `http://localhost:4511` in your browser after you have configured the indexer in admin dashboard or via the `.env` file.

> [!NOTE]
> The container runs as UID/GID `65532` by default. If you hit permission errors on `./data` or `./torrents`, either `chown` them to `65532:65532` or add `user: "<uid>:<gid>"` matching your host `id -u` / `id -g`.

### Install Client Extensions

You may add the pre-built repository by visiting https://komabox.github.io/komabox. You will need to setup the **Server URL** and **Access Token** (if configured) in the extension settings.

Prefer to build and self-host the extensions yourself via Docker Compose? Run `docker compose --profile all up --build -d`.

See [EXTENSION.md](EXTENSION.md) for individual builder commands, pre-filling `KOMABOX_PUBLIC_URL`, signing keystores, and self-hosted `/repo/{client}` URLs.

### Alternative: Standalone Binary

Pre-built server binaries (with the web dashboard embedded) are available on the [Releases](https://github.com/komabox/komabox/releases) page for Linux and macOS on amd64/arm64.

Download `komabox-<os>-<arch>` and `SHA256SUMS`, verify the checksum (`sha256sum -c` on Linux, `shasum -a 256` on macOS), then run it:

```sh
chmod +x komabox-<os>-<arch>
KOMABOX_ADMIN_KEY="$(openssl rand -hex 16)" ./komabox-<os>-<arch>
```

Binaries read configuration from `KOMABOX_*` environment variables (See [.env.example](.env.example)). By default it listens on port `4511` and uses `./data`, `./torrents`, and `./repo` in the current working directory. Open `http://localhost:4511` for the browser reader, or `http://localhost:4511/admin` to access the dashboard.

## Web Reader

From `http://localhost:4511`, you can read streamed releases directly in the browser — no Mihon, Aidoku, Paperback, or extra install needed. If `KOMABOX_ACCESS_TOKEN` is configured, the reader prompts for that access token; the admin dashboard at `/admin` is separate. To hide the public browser reader entirely, set `KOMABOX_BROWSER_READER_DISABLED=true`.

The browser reader (the public page at `/` and the dashboard's **Reader** page) is powered by [komabox-reader](https://github.com/komabox/reader), a standalone React manga reader library (MIT-licensed) that Komabox also maintains. It provides paged and long-strip layouts, RTL progression, gestures, keyboard shortcuts, and settings/progress persistence, and talks to this server through its Komabox adapter (`komabox-reader/komabox`) plus the streaming `/api/v1` endpoints.

Optional page downscaling (WebP, 1080px wide pages and 2160px wide double spreads) can be enabled from the reader's top-right menu on the public web UI or the series actions menu in the admin dashboard; the same toggle is available in each client extension's settings. It is off by default.

The reader lives in a separate repository, so reader UI and behavior changes belong upstream in [komabox/reader](https://github.com/komabox/reader). To iterate on it locally, point Vite at a source checkout in an untracked `web/frontend/.env.local`:

```sh
KOMABOX_READER_SRC=/path/to/reader-checkout
```

Then restart `pnpm --dir web/frontend run dev` to hot-reload the reader source. Production builds always use the published package version pinned in `web/frontend/package.json`.

## Supported Debrid Providers

| Provider | Cache Check | Status |
| --- | --- | --- |
| **TorBox** | ✅ [Yes](https://api-docs.torbox.app/operations/get_torrent_cached_availability) | Tested |
| **Premiumize** | ✅ [Yes](https://www.premiumize.me/api#cache) | Untested |
| **Real-Debrid** | 🚫 [No](https://api.real-debrid.com/) | Untested |
| **AllDebrid** | 🚫 [No](https://docs.alldebrid.com/) | Untested |
| **Debrid-Link** | 🚫 [No](https://debrid-link.com/api_doc/v2/introduction) | Untested |

- **On-demand probe providers** do not offer a bulk cache-check API. Komabox checks availability when you open a release and follows your **Uncached Policy** if uncached (deletes the probe and falls back to P2P by default, or keeps it queued on the provider in **Debrid-Only** mode).
- **Untested providers** were implemented from their official API documentation but not yet tested on a live account. If you already have an account, please report whether a provider works (or any issues you encounter) on [GitHub Issues](https://github.com/komabox/komabox/issues), or give support via [Ko-fi](https://ko-fi.com/erid3) with a note mentioning the provider for me to test out the provider.

> [!TIP]
> Running a Debrid-only or local-library setup without BitTorrent? Set `KOMABOX_P2P_DISABLED=true` in `.env` to disable the embedded P2P client, listening port, DHT, and all torrent traffic completely.

## Adding Your Own Torrents

Already have manga downloaded? Komabox can adopt it into its managed library so you can organize it in Library and stream it to your clients.

1. **Copy your files into the torrent directory** (`./torrents` on the host with Docker Compose, mounted at `/torrents`; or whatever `KOMABOX_TORRENT_DIR` points to). Supported layouts:
   - a `.torrent` file (Komabox reads its metainfo and verifies existing data), or
   - a folder (or single file) of `.cbz` / `.zip` / `.cbr` / `.rar` archives or loose images.
2. Make sure the container user can read/write them (UID/GID `65532` by default; see the permissions note above).
3. Open the Web Admin Dashboard → **Library** and click **Rescan & Adopt**.
4. The entries appear in the library as **pinned**, so they are never auto-evicted. Use **Library** to unpin, match with AniList, override volume/chapter numbers, or assign its category.
   - Adopted entries default to **Uncategorized** and are hidden from Series pages until you assign a category.

Notes:
- The `.torrent` file is optional. Place it next to its payload (same folder name as in the torrent) and Komabox will verify the data, seed it, and track the exact torrent. Without it, the files are adopted as a plain local entry that is only served, not verified or seeded.
- Adoption is explicit: on startup Komabox only prunes stale records and never adopts automatically, so you must run Rescan & Adopt after adding files.
- If adopted files later go missing, they are re-verified from disk (presence and expected size). Pinned records are kept as `missing` so they can be re-downloaded.

## Run Locally (without Docker)

### Prerequisites

- **Go 1.27+**
- **Node.js 22.12+** and **pnpm** (for the web dashboard)

The Go server embeds the compiled dashboard from `web/dist` (which is gitignored), so a fresh checkout must build the frontend first before running `go test`, `go build`, or `go run`.

### 1. Configure environment

Copy `.env.example` to `.env` and set `KOMABOX_ADMIN_KEY` (for the Web Admin Dashboard) **or** `KOMABOX_NYAA_URL` (for headless `.env`-only mode with `/admin` disabled).

The local server does not load `.env` automatically, so export variables yourself or source the file before running the server:

```sh
cp .env.example .env
# Edit .env to set KOMABOX_ADMIN_KEY or KOMABOX_NYAA_URL
set -a; source .env; set +a
```

### 2. Build the embedded dashboard

```sh
pnpm --dir web/frontend install --frozen-lockfile
pnpm --dir web/frontend run build
```

This writes `web/dist`, which is embedded into the Go binary. Re-run it after frontend changes.

### 3. Run the server

```sh
CGO_ENABLED=0 go run ./cmd/server
```

For active UI development, keep the Go server running and start Vite in a second terminal (proxies `/api`, `/admin`, `/healthz`, and `/repo` to `:4511`):

```sh
pnpm --dir web/frontend run dev
```

Open the Vite URL (usually `http://localhost:5173`) for the live UI, or `http://localhost:4511` for the built reader page served by Go (dashboard at `/admin`).

Komabox creates `data/` and `torrents/` automatically. Then:

1. If using the dashboard, open `http://localhost:4511/admin` and enter your `KOMABOX_ADMIN_KEY`; first-time setup redirects to the setup wizard.
2. Configure Debrid providers under **Services**, and the Nyaa mirror, storage limit, and seeding/P2P settings under **Settings & Extensions** (or define any of them directly in `.env`).
3. Add existing files to `torrents/` and use **Library → Rescan & Adopt** to register them, or start reading from Browse to download on demand.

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

Komabox is a self-hosted tool and ships with no content or indexer. It queries the mirror you configure, then downloads, caches, and streams what it finds there; BitTorrent seeding is on by default.

- **You are responsible for the content you index and access.** Use Komabox only for material you have the right to download, stream, or archive.
- Respect the terms of service of any indexer, tracker, or Debrid provider you configure.
- Do not operate a public instance that serves content you do not have rights to.

## Support

If you find Komabox useful, consider supporting development on [Ko-fi](https://ko-fi.com/erid3).

## License

Licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0-or-later)**. See [LICENSE](LICENSE) for the full text.

Copyright 2026 The Komabox Authors

The Komabox name and logo are not licensed for use by third parties except as permitted under Section 7(e) of the GNU Affero General Public License v3.0.

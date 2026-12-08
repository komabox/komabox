# Komabox

Self-hosted Nyaa-first manga torrent aggregation and streaming server written in Go, supporting **TorBox Debrid** (HTTP `Range` streaming) and **embedded P2P BitTorrent** (selective per-file & piece-prioritized streaming), exposed to **Mihon**, **Aidoku**, and **Paperback 0.9** with an embedded Web Admin Dashboard.

## Features

- **Nyaa-first Discovery**: HTML scraper (`3_0`–`3_3`, `id` / `seeders` / `leechers` / `downloads`) with RSS fallback, lazy `.torrent` bencode inspection (splits multi-volume batches immediately without downloading payloads), and AniList GraphQL enrichment + manual mapping overrides. Searches query Nyaa torrent titles directly (use romaji, Japanese, or foreign keywords for Raw/Non-English releases, or browse without a query), while AniList matching and cached release grouping cover English, Romaji, Native, and Synonym titles.
- **Debrid & Selective P2P Streaming**: Provider-agnostic `DebridClient` (`TorBox` v1) + `anacrolix/torrent` with tail-piece prioritization for `.cbz`/`.zip`, pure-Go `.cbr`/`.rar` (`rardecode/v2`), loose image directories, and a 6s grace window with live PNG status placeholders.
- **Unified Torrent Storage**: One managed `torrents/` library with real-disk quota accounting. Storage limit `0` means unlimited (nothing auto-deleted); otherwise least-recently-used unpinned torrents are evicted. Pin any torrent to exempt it, adopted folders/`.torrent` files are added via explicit Rescan & Adopt, and a separate bounded Debrid RAR cache lives under `data/debrid`.
- **Embedded Web Admin UI**: React SPA at `/` with Downloads & Queue, Catalog Browse & Reader, API Explorer, Mappings, Storage & Cache, and Settings & Extensions (runtime-configurable Nyaa mirror, TorBox API key, P2P limits, uncached policy, and Home browse order).
- **Modular Extension Builders**: Isolated Docker Compose profiles for Mihon (`--profile mihon`), Aidoku (`--profile aidoku`), Paperback 0.9 (`--profile paperback`), or `--profile all`. Self-hosted `/repo/{client}` routes auto-detect the request scheme/host (including `X-Forwarded-Proto`), and all clients allow editing the server URL directly in extension settings.

## Quick Start

```sh
cp .env.example .env
docker compose up --build -d
```

`.env` only holds bootstrap settings (`KOMABOX_PORT`, optional `KOMABOX_ADMIN_KEY`, optional `KOMABOX_API_TOKEN`, optional non-Docker `KOMABOX_TORRENT_DIR`, and Docker `PUID`/`PGID`). Runtime settings (TorBox API key, Nyaa mirror, storage limits, P2P limits, Home browse order, etc.) are configured in the Web Admin Dashboard under **Settings & Extensions**.

The host-visible torrent library is `./torrents` (mounted at `/torrents`). Set `PUID`/`PGID` in `.env` to your `id -u` / `id -g` so downloaded files are owned by your host user; the `komabox-init` service applies ownership before Komabox starts.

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

## Local Development & Tests

```sh
CGO_ENABLED=0 go test -count=1 ./...
CGO_ENABLED=0 go run ./cmd/server
```

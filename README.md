# Komabox

Self-hosted Nyaa-first manga torrent aggregation and streaming server written in Go, supporting **TorBox Debrid** (HTTP `Range` streaming) and **embedded P2P BitTorrent** (selective per-file & piece-prioritized streaming), exposed to **Mihon**, **Aidoku**, and **Paperback 0.9** with an embedded 4-view Web Admin Dashboard.

## Features

- **Nyaa-first Discovery**: HTML scraper (`3_0`–`3_3`, `id` / `seeders` / `leechers` / `downloads`) with RSS fallback, lazy `.torrent` bencode inspection (splits multi-volume batches immediately without downloading payloads), and AniList GraphQL enrichment + manual mapping overrides.
- **Debrid & Selective P2P Streaming**: Provider-agnostic `DebridClient` (`TorBox` v1) + `anacrolix/torrent` with tail-piece prioritization for `.cbz`/`.zip`, pure-Go `.cbr`/`.rar` (`rardecode/v2`), loose image directories, and a 6s grace window with live PNG status placeholders.
- **Permanent Storage & Cache Tiers**: Optional `KOMABOX_PERMANENT_DIR` downloads directly to a standard torrent-client layout without auto-eviction and scans/adopts existing folders; otherwise falls back to a disk-quota LRU cache with Pin support.
- **Embedded Web Admin UI**: 4-view dashboard at `/` (Downloads & Queue, Catalog & Mappings, Storage & Cache, Settings & Extensions).
- **Modular Extension Builders**: Isolated Docker Compose profiles for Mihon (`--profile mihon`), Aidoku (`--profile aidoku`), Paperback 0.9 (`--profile paperback`), or `--profile all`.

## Quick Start

```sh
cp .env.example .env
docker compose up --build -d
```

Build extension repositories on demand:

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

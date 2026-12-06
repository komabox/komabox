# Komabox

Self-hosted Nyaa-first manga torrent aggregation and streaming server written in Go, supporting Debrid and selective P2P BitTorrent streaming for Mihon, Aidoku, and Paperback 0.9.

## Status

Phase 1 (Foundation & Storage) initialized:
- Configuration loader (`internal/config`) with environment and SQLite runtime overrides, including optional Permanent Storage (`KOMABOX_PERMANENT_DIR`)
- Pure-Go SQLite WAL store & schema (`internal/store`) with cache vs. permanent P2P storage tier tracking
- Nyaa HTML/RSS client, `.torrent` bencode metainfo parser, and release title parser (`internal/nyaa`)
- Core server entrypoint (`cmd/server`) with `/healthz`
- Multi-stage static Docker build (`Dockerfile`, `compose.yml`)

## Configuration

Copy `.env.example` to `.env` and adjust settings as needed:

```sh
cp .env.example .env
```

## Build & Run

Using Docker Compose:

```sh
docker compose up --build -d
curl http://localhost:8080/healthz
```

Or locally with Go:

```sh
go test ./...
go run ./cmd/server
```

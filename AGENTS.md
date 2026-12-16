# AGENTS.md

Guidance for coding agents working in the **Komabox** repository (`github.com/komabox/komabox`).

## Architecture Overview

Komabox is a self-hosted **manga torrent aggregation and streaming server** written in pure **Go (`go 1.27.0`, `CGO_ENABLED=0`)** with multi-provider Debrid (`TorBox`, `Real-Debrid`, `AllDebrid`, `Premiumize`, `Debrid-Link`) and embedded P2P BitTorrent (`anacrolix/torrent`) streaming, exposed via thin client extensions for **Mihon**, **Aidoku**, **Paperback 0.9**, and **Paperback 0.8** plus an embedded Web Admin Dashboard.

- **Go Backend (`cmd/server`, `internal/`, `web/`):**
  - `cmd/server` — Main HTTP server (`net/http` mux), SQLite store initialization, startup stale-record prune, P2P maintenance loop, and graceful shutdown.
  - `internal/config` — Bootstrap `KOMABOX_*` environment config (`KOMABOX_PORT`, `KOMABOX_TORRENT_DIR`, `KOMABOX_ADMIN_KEY`, `KOMABOX_ACCESS_TOKEN`, `KOMABOX_LOG_*`, container paths) + hardcoded provider/default values + SQLite `settings` runtime overrides. `config.Bootstrap` is immutable env config; `config.Runtime` is the single owner/writer of runtime settings (table-driven specs in `settings.go`, atomic validated patches via `Update`, `null` resets to the env default, `UpdateDebridServices`, and `Subscribe` change notifications). Legacy `torbox_*` / `dedup_volumes` keys are migrated once at startup. `internal/reload` wires subsystems (log manager, Nyaa client, Debrid Manager, transfer/storage/P2P, stream) to `Runtime` subscriptions.
  - `internal/logging` — Module-scoped structured logging (`logging.Module`), `text`/`json` console formatting, automatic credential/token redaction (`KOMABOX_LOG_SENSITIVE_INFO=false`), per-request correlation IDs (`X-Request-ID`), bounded ring buffer + two-file rolling NDJSON store under `DataDir/logs` (`KOMABOX_LOG_VIEWER_MAX_MB`), and live SSE subscriber fan-out.
  - `internal/store` — Pure-Go SQLite (`modernc.org/sqlite`, WAL mode, `busy_timeout(5000)`, `foreign_keys(ON)`, `SetMaxOpenConns(1)`) managing `torrents`, `torrent_files`, `nyaa_query_cache`, `metadata_cache`, `title_mappings`, `torrent_mappings`, `release_overrides`, `debrid_cache`, `p2p_torrents`, and `settings`. Split by domain inside package `store`: `store.go` (open/migrate/shared helpers), `torrents.go`, `mappings.go`, `p2p.go`, `debrid.go`, and `settings.go` (settings KV, snapshot `GetCacheStats`, cache purge).
  - `internal/nyaa` — HTML search/browse scraper (`golang.org/x/net/html`, categories `3_0`–`3_3`, sorts `id`/`seeders`/`leechers`/`downloads`) with automatic RSS fallback, pure-Go `.torrent` bencode metainfo decoder (`DecodeMetainfo`), and release title parser (`ParseTitle`, `NormalizeTitle`).
  - `internal/metadata` — `MetadataEnricher` interface, AniList GraphQL client (`SearchManga`, `GetMangaByID`, `MatchTitle`), and Dice + token-overlap title matcher.
  - `internal/catalog` — Query caching (`10m`), unified Series Resolver (`al:<id>` via `title_mappings`/`torrent_mappings` + lazy AniList enrichment, or `nyaa:<slug>` fallback), Library listing/grouping with display-title/category/torrent-match overrides, catalog-owned AniList metadata write-through (`7d`/`30d` TTL), lazy `.torrent` file-list expansion with per-release volume/chapter overrides, availability ranking, and `DebridChecker`.
  - `internal/debrid` — `DebridClient` interface, provider registry/clients (`TorBox`, `Real-Debrid`, `AllDebrid`, `Premiumize`, `Debrid-Link`), API verification, and multi-provider `Manager` with SQLite `debrid_cache` (`15m`) plus coalesced, policy-aware `Resolve`.
  - `internal/storage` — Local Torrent Storage over `TorrentDir`: path confinement, `.part` partial recovery, completion checks, explicit `ScanStorage` adoption (`.torrent` files and folders), `PruneMissing` startup cleanup, `AnalyzeStorage`/`CleanupStorageIssues`, pin-based retention, and real-disk storage-limit LRU eviction (decoupled from BitTorrent via an optional `TransferController` seam).
  - `internal/p2p` — Embedded `anacrolix/torrent` P2P Swarm manager backed by `internal/storage`, selective per-file priorities, tail/head piece-prioritized `.cbz`/`.zip` `io.ReaderAt`, and single global seeding policy.
  - `internal/transfer` — Policy-aware local download coordinator over `internal/debrid`, `internal/p2p`, `internal/storage`, `internal/nyaa`, and `internal/store`, owning metainfo hydration, Debrid-to-local HTTPS download workers, per-`infoHash` single-writer exclusivity, and unified `catalog.LocalChecker` availability/status reporting.
  - `internal/archive` — Unified `PageArchive` over local/P2P/HTTP-Range `.cbz`/`.zip` (`1 MiB` block LRU + in-flight dedup), pure-Go `.cbr`/`.rar` (`nwaples/rardecode/v2`), naturally sorted loose image directories, and an in-memory archive LRU cache.
  - `internal/placeholder` — Pure-Go `720x1080` PNG status page renderer for active transfers.
  - `internal/stream` — Coordinates local fast path, Debrid, P2P fallback, `6s` async grace window, live PNG placeholder fallback, per-request LRU touch, and the bounded internal Debrid RAR cache under `DataDir/debrid`.
  - `internal/api` — `net/http` router, optional `KOMABOX_ADMIN_KEY` (admin-only) and `KOMABOX_ACCESS_TOKEN` (client API) auth middlewares, `/api/v1/*`, `/admin/api/*` (settings and Debrid service handlers only call `config.Runtime`; hot-reload fans out through `internal/reload` subscribers), and `/repo/{client}/{path...}` host with request-derived `__BASE_URL__` substitution (`Host` + `X-Forwarded-Proto`).
  - `web` — Embedded (`//go:embed all:dist`) React SPA Web Admin Dashboard (`Home`, `Library`, `Browse`, `Indexer`, `Downloads`, `Storage`, `Services`, `Logs`, `Explorer`, `Series`, `Reader`, `Setup`, `Settings & Extensions`), built with `pnpm` from `web/frontend`; the Reader page renders the external [`komabox-reader`](https://github.com/komabox/reader) library rather than in-repo reader code.

- **Client Extensions (`extensions/`) & Docker Builders (`deploy/`):**
  - `extensions/mihon` — Kotlin `HttpSource` + `ConfigurableSource` targeting `extensions-lib` `1.6` (`deploy/compose.mihon.yml`).
  - `extensions/aidoku` — `#![no_std]` Rust/WASM (`aidoku-rs`) `Source` + `ListingProvider` (`deploy/compose.aidoku.yml`).
  - `extensions/paperback` — TypeScript targeting Paperback 0.9 (`@paperback/types` / `@paperback/toolchain` `1.0.0-alpha.64`, `deploy/compose.paperback.yml`).
  - `extensions/paperback-08` — TypeScript targeting Paperback 0.8 (`@paperback/types` / `@paperback/toolchain` `0.8.7`, `deploy/compose.paperback.yml`).

## Common Commands

- **Build embedded web dashboard (required before first local Go build/test):**
  ```sh
  pnpm --dir web/frontend install --frozen-lockfile
  pnpm --dir web/frontend run build
  ```
- **Run all Go unit tests & build (pure Go, no CGo needed):**
  ```sh
  CGO_ENABLED=0 go test -count=1 ./...
  CGO_ENABLED=0 go build ./...
  ```
- **Run server locally:**
  ```sh
  CGO_ENABLED=0 go run ./cmd/server
  ```
- **Docker Compose:**
  ```sh
  docker compose up --build -d
  docker compose --profile mihon run --rm --build mihon-builder
  docker compose --profile aidoku run --rm --build aidoku-builder
  docker compose --profile paperback run --rm --build paperback-builder
  docker compose --profile paperback-08 run --rm --build paperback-08-builder
  docker compose --profile all up --build -d
  ```

## Critical Conventions & Pitfalls

### Go Backend & Tests
- **Pure-Go (`CGO_ENABLED=0`)**: All Go dependencies (`modernc.org/sqlite`, `anacrolix/torrent`, `nwaples/rardecode/v2`) run with `CGO_ENABLED=0`. Keep `CGO_ENABLED=0` in `Dockerfile` and local test/build commands.
- **No real manga names or torrent links in code/tests**: Always use synthetic placeholders (e.g., `"Sample Series"`, `"Test Anthology"`, `"https://mirror.example.test"`, synthetic hex hashes) in tests, fixtures, and examples.
- **In-memory HTTP mocks in unit tests**: Prefer `http.RoundTripper` stubs over binding loopback TCP ports (`httptest.NewServer`) so unit tests run cleanly in restricted/sandboxed environments.

### Unified Storage, Grouping & Streaming
- **Single Torrent Library (`KOMABOX_TORRENT_DIR`, default `./torrents`)**:
  - All P2P downloads live in one managed directory. `StorageLimitBytes` (`0` = unlimited) counts actual on-disk bytes of unpinned torrent roots; least-recently-accessed unpinned torrents are evicted when over the limit.
  - In Docker Compose the host `./data` and `./torrents` directories are bind-mounted at `/data` and `/torrents`.
  - **Pinned torrents are never auto-evicted or auto-deleted.** Adopted entries start pinned; unpinning makes them ordinary cache entries. Explicit Remove & Delete deletes files inside `TorrentDir` for pinned and unpinned alike.
  - Startup only prunes stale records; adoption is explicit via Rescan & Adopt. Missing files are re-verified from disk (presence + expected size), and pinned records are kept as `missing` for re-download.
  - Debrid RAR cache lives in `DataDir/debrid`, with its own `DebridCacheLimitBytes`; it is never scanned, listed, seeded, or counted against the torrent limit.
- **Title Mappings**: Automatic AniList matching must never overwrite rows where `manual_override = 1`. `title_mappings.display_title` is a fallback display title for unmatched series only; matched series keep the canonical AniList title. Manual override/custom cover for a matched `al:<id>` series resolves from any mapping row tied to that AniList ID, not just the canonical title key.
- **Per-Torrent Matches**: `torrent_mappings` overrides a single torrent/adopted directory to an AniList ID; `anilist_id = 0` means explicitly unmatched. Precedence is torrent override → series title mapping → automatic matching. Resetting deletes the override and falls back to the series mapping.
- **Library Organizer & Categories**: `/admin/library` replaces the old Catalog & Mappings page; `/admin/mappings` redirects to Library preserving query params. Torrent category `""` means Uncategorized; valid categories are `""`, `3_1` (English), `3_2` (Non-English), `3_3` (Raw). Synthetic adopted entries default to Uncategorized, and uncategorized torrents are hidden from Series release listings regardless of the active category filter; Library shows a warning callout for them. Changing category carries the title mapping if the parser's normalized key changes and deletes the old mapping when unused. Library edits/categories must remain resettable from the All mappings scope.
- **Release Number Overrides**: `release_overrides` stores explicit volume/chapter overrides per release unit (`file:<index>` for archives, `dir:<path>` for loose-image folders) separately from parser-derived `torrent_files` columns. Unset fields fall back to parsed values; an explicit empty string removes that number, and volume-only releases keep `chapter_number = -1`.
- **Partial P2P Transfers**: `completed` means selected files are complete/seeding stopped, not necessarily the whole torrent. Treat `completed`/`seeding` with `bytesDone < size` as **Partial** in the UI and keep them visible in Downloads & Queue; fully complete local entries belong in Library.
- **Volume-only Releases**: Keep `chapterNumber = -1` (`chapter_number = -1f` in Mihon, `None` in Aidoku) on volume-only releases so `Vol. 1` never collides with `Ch. 1` in tracker sync.
- **Placeholders**: Return `Cache-Control: no-store` for placeholder PNG responses so clients reload real pages once the download becomes ready.

### Client Extensions
- **Mihon (`extensions/mihon`)**:
  - Keep `kotlin.stdlib.default.dependency=false` in `gradle.properties` and keep `kotlin-stdlib-jdk8`, `extensions-lib`, `injekt`, `okhttp`, `kotlinx-coroutines-core`, and `preference-ktx` as `compileOnly` in `build.gradle.kts` to prevent `LinkageError` in Mihon's classloader.
  - Keep `android:usesCleartextTraffic="true"` and `extensions-lib` `1.6` metadata in `AndroidManifest.xml`, and `platform: linux/amd64` in `deploy/compose.mihon.yml` for Android SDK `x86_64` binaries.
  - Keep `DEFAULT_BASE_URL = ""` in `Komabox.kt`; `build-repo.sh` injects optional `KOMABOX_PUBLIC_URL` into it. The UI hint example is `http://192.168.1.10:4511`, and missing/unreachable URL messages are shared copy across all four extensions.
  - `internal/api/repo.go` replaces `__BASE_URL__` dynamically in `.json` files, while `index.pb` bakes optional `KOMABOX_PUBLIC_URL` at build time.
  - Keep Java/Kotlin target on **Java 11** (`JavaVersion.VERSION_11` / `JvmTarget.JVM_11`) and keep `build-repo.sh` publishing the V1-signed JVM `.jar` alongside the `.apk` (`jarUrl` in `index.json` and field `501` in `index.pb`) so JVM-based clients (Tachimanga / Suwayomi) load bytecode directly without `dex2jar`.
  - `build-repo.sh` auto-generates `secrets/mihon.jks` with default `komabox` / `komabox-dev-pass` when missing (no keystore env vars needed in `.env.example`).
- **Aidoku (`extensions/aidoku`)**:
  - Must remain `#![no_std]` for `wasm32-unknown-unknown`. Keep `DEFAULT_BASE_URL = ""` in `src/lib.rs` and a blank `server_url` default in `res/settings.json`; `build-repo.sh` injects `KOMABOX_PUBLIC_URL` into them when set. Keep `http://localhost:4511` in `res/source.json` for `build-repo.sh` `sed` substitution.
- **Paperback 0.9 (`extensions/paperback`)**:
  - Uses `node:26-bookworm-slim` and `@paperback/types` / `@paperback/toolchain` `1.0.0-alpha.64`. Keep `typescript` on `^5.7.0` (do **not** bump to TypeScript `7.0.x`, which removed the programmatic Node.js compiler API used by JS/TS bundler toolchains).
  - Keep `DEFAULT_SERVER_URL = ""` in `src/Komabox/KomaboxSettings.ts`; `build-repo.sh` injects `KOMABOX_PUBLIC_URL` into it when set.
- **Paperback 0.8 (`extensions/paperback-08`)**:
  - Uses `node:22-bookworm-slim` and `@paperback/types` / `@paperback/toolchain` `0.8.7` with `typescript` `^5.7.0`. Keep `DEFAULT_SERVER_URL = ""` in `src/Komabox/KomaboxSettings.ts`; `build-repo.sh` injects `KOMABOX_PUBLIC_URL` into it when set.

### Web Frontend & Reader
- `web/frontend/src/lib/session.ts` is the pure-TypeScript Session & Server Capabilities module: it owns admin/access token state and verification, centralized auth error copy, the typed unauthorized event channel preserving backend 401 `code`, the cached/deduped `/healthz` capabilities snapshot (invalidated on auth changes and settings/services mutations), and reader token/indexer gates. `AppContext` and `ReaderAuthContext` are thin React adapters; pages read shared capabilities from them instead of fetching `/healthz` directly.
- The Reader Host lives in `web/frontend/src/lib/useReaderHost.tsx` (shared hook + `<ReaderHost>` surface) and `readerHost.ts` (pure path/route/ordering helpers). Admin `ReaderPage` and public `ReaderPlayPage` are thin chrome wrappers. Shared catalog/series engines live in `catalogQuery.ts` and `seriesData.ts`, with pure release grouping in `releaseGrouping.ts`; frontend tests run with `pnpm test` (`node --test tests/*.test.ts`) and are type-checked by `tsc -b`.
- `web/frontend/src/lib/transport.ts` is the typed client/admin transport seam (`clientApi` / `adminApi`, path builders, scoped cache invalidation). Shared admin editors live in `lib/settingsForm.ts`, `lib/useDebridServiceEditor.ts` + `components/DebridCredentialFields.tsx`, and `components/AniListMatchPicker.tsx`. Canonical category/sort/uncached labels are generated into `web/frontend/src/lib/sharedMessages.generated.ts` from `extensions/shared/messages.json` by `cmd/sync-extension-messages`.
- **The browser reader is the external [`komabox-reader`](https://github.com/komabox/reader) package (MIT, same org), not in-repo code.** `web/frontend/src/pages/ReaderPage.tsx` is only a host: it maps `/api/v1` releases to `ChapterRef`s and delegates rendering to `<Reader>` with `createKomaboxSource`. Fix reader UI/behavior upstream and bump the dependency; do not fork reader internals into this repo.
- Pass reader toolbar destinations as `homeHref` / `bookHref` so the actions render as links. Pair them with `onHome` / `onBook` only when in-app routing requires intercepting the click with `event.preventDefault()` before navigating.
- Keep `komabox-reader` pinned in `web/frontend/package.json` and listed in `web/frontend/pnpm-workspace.yaml` `minimumReleaseAgeExclude` so pnpm installs the fresh release instead of blocking it.
- Keep `import "komabox-reader/styles.css"` in `web/frontend/src/main.tsx`; the `--kx-*` CSS tokens are the only supported reader theming surface.
- Local reader development: set `KOMABOX_READER_SRC=<path-to-reader-checkout>` in an untracked `web/frontend/.env.local`. `vite.config.ts` aliases the package to that checkout's `src/`, allows the extra fs root, and rewrites `__KOMABOX_VERSION__` itself because Vite's top-level `define` does not reach files outside the project root. Production builds always use the published package. Never commit `.env.local`.
- Reader placeholders rely on the host polling `refreshChapter` while `ready: false` plus the server's `Cache-Control: no-store` on placeholder PNGs; keep both sides intact.

### Secrets & Generated Artifacts
- Never commit `.env`, `data/`, `repo/`, `secrets/`, `*.db*`, `*.apk`, or `*.aix` (all ignored by `.gitignore`).
- Do not commit files to git without explicit user confirmation.

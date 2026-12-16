# Komabox Domain Glossary

Shared domain terms used across Komabox's backend modules, web admin/reader UI, client extensions, and architectural reviews.

## Core Content & Catalog

- **Torrent**: A BitTorrent release identified by a 40-character lowercase hex `infoHash` (typically indexed from Nyaa or adopted from local disk), containing one or more files.
- **Release**: A readable unit within a Torrent — either a single archive file (`.cbz`, `.zip`, `.cbr`, `.rar`, identified by `file:<index>`) or a directory of loose images (`dir:<path>`), addressed externally via a signed/encoded `releaseToken`.
- **Series**: A logical manga work grouping one or more Torrents, identified either by canonical AniList metadata (`al:<id>`) or a normalized Nyaa slug fallback (`nyaa:<slug>`).
- **Library**: The set of local (completed or adopted) Torrents managed in `TorrentDir`, organized by Series with optional category, display-title, cover, per-torrent match, and release-number overrides.
- **Title Mapping**: A series-level mapping (`title_mappings`) linking a normalized series title key to an AniList ID, optional fallback display title (for unmatched series), custom cover URL, and `manual_override` lock.
- **Torrent Match**: A per-torrent override (`torrent_mappings`) binding a single `infoHash` to a specific AniList ID (or `0` for explicitly unmatched), taking precedence over Title Mapping and automatic matching.
- **Series Resolver**: The single internal `internal/catalog` resolution path (with local-only and AniList-enriching modes and batch mapping prefetch) applying Torrent Match → Title Mapping → automatic AniList match → `nyaa:<slug>` precedence, canonical matched titles, custom covers, and unmatched fallback presentation across Browse, Search, Import, GetSeries, Library, and torrent resolution.

## Transfers, Streaming & Storage

- **Uncached Policy**: The server-wide rule governing Torrents not currently cached on a Debrid Provider (`p2p`, `debrid`, or `hide`), clamped to `debrid` when P2P is disabled.
- **Debrid Provider**: An external cloud-caching service (`TorBox`, `Real-Debrid`, `AllDebrid`, `Premiumize`, `Debrid-Link`) accessed through the `DebridClient` adapter seam.
- **Debrid Resolution**: The policy-aware, coalesced lookup and optional queuing of a Torrent file on configured Debrid Providers (handling cache checks, probe-on-play providers, uncached probe retention, and download-history recording).
- **Transfer**: A managed local download lifecycle for a Torrent into `TorrentDir`, coordinated by `internal/transfer` under the active Uncached Policy using either a Debrid-to-local HTTPS writer or the P2P Swarm — with strict per-`infoHash` single-writer mutual exclusion.
- **P2P Swarm**: The embedded `anacrolix/torrent` BitTorrent engine (`internal/p2p`) responsible for peer networking, selective per-file piece priorities, piece-prioritized streaming (`reader_at`), and seeding limits.
- **Local Torrent Storage**: The on-disk inventory and filesystem invariant owner (`internal/storage`) for `TorrentDir` — handling path confinement, `.part` file promotion, completion verification, explicit adoption (`Scan`), startup pruning (`PruneMissing`), integrity analysis/cleanup, pin-based retention, and real-disk LRU eviction.
- **Debrid RAR Cache**: The bounded internal disk cache (`DataDir/debrid`) owned by `internal/stream` for full `.cbr`/`.rar` archives fetched from Debrid Providers (which cannot be streamed over HTTP Range requests), including background download progress, LRU eviction, and manual purge.
- **Reader Host**: The frontend integration module (`web/frontend/src/lib/useReaderHost.tsx` + `readerHost.ts`) that translates Komabox `/api/v1` releases and routes for the external `komabox-reader` package — owning reader route state, chapter ordering/navigation, progress flushing, and shared `<Reader>` mounting while admin/public pages stay thin chrome wrappers.
- **Session & Server Capabilities**: The pure-TypeScript `web/frontend/src/lib/session.ts` owner of admin/access token state, token verification and error copy, typed unauthorized events (including backend 401 `code`), the single cached/deduped `/healthz` capabilities snapshot, and reader token/indexer gates.
- **Typed Transport**: The frontend API seam (`web/frontend/src/lib/transport.ts`) with typed `clientApi` and `adminApi` methods, pure URL builders, and descriptor-declared scoped cache invalidation over `apiJSON`.
- **Settings Form Codec**: The pure `lib/settingsForm.ts` converter between `AdminSettings` JSON and the canonical admin/Setup form state, including GiB/KiB/hour rounding and P2P-disabled policy clamping.
- **Debrid Provider Editor**: The shared `useDebridServiceEditor` controller hook plus `DebridCredentialFields` UI used by Setup and Services for credential drafts, secret reveal, verification, save/toggle/remove/reorder flows.
- **AniList Match Picker**: The shared `AniListMatchPicker` search/ID-selection component used by both Library series and per-torrent match editors.
- **Shared Catalog & Series Data**: The frontend query/polling engines in `lib/catalogQuery.ts` and `lib/seriesData.ts` that own URL-synced catalog fetching/cache state and series detail + release fetching/3-second visibility-aware polling for both Admin and Reader surfaces.

## Configuration

- **Bootstrap Config**: The environment-only part of `Config` (`config.Bootstrap`: listen address, paths, `KOMABOX_ADMIN_KEY` / `KOMABOX_ACCESS_TOKEN`, `KOMABOX_P2P_DISABLED`, logging sinks, upstream endpoints) that is fixed for the process lifetime and can never be changed by dashboard settings.
- **Runtime Settings**: The dashboard-editable part of `Config` (indexer URL, defaults, limits, seeding policy, release filters, log level/format, Debrid Provider services) persisted in SQLite `settings` and layered over the env defaults; `null` (or an empty string) resets a setting to its env default.
- **Runtime Owner**: `config.Runtime`, the single writer of Runtime Settings. It validates each patch atomically, persists it in one transaction, and publishes `(old, new)` to subscribers (log manager, Nyaa client, Debrid Manager, transfer/storage/P2P, stream engine) wired by `internal/reload`.

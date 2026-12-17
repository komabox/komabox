// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

export type DiscoverSort = "seeders" | "latest";

export interface HealthzResponse {
  service: string;
  status: string;
  uptimeSec: number;
  nyaaUrl?: string;
  version?: string;
  commit?: string;
  storageLimitBytes: number;
  defaultSort?: string;
  defaultCategory?: string;
  seriesAdminMode?: "admin" | "show" | "hide" | string;
  accessTokenRequired?: boolean;
  adminEnabled?: boolean;
  browserReaderEnabled?: boolean;
  indexerConfigured?: boolean;
}

export interface UpdateCheckResponse {
  currentVersion: string;
  latestVersion?: string;
  updateAvailable: boolean;
  releaseUrl?: string;
}

export interface CacheStats {
  torrentsCount: number;
  metainfoCount: number;
  torrentFilesCount: number;
  nyaaQueryCacheCount: number;
  metadataCacheCount: number;
  debridCacheCount: number;
  titleMappingsCount: number;
  p2pUnpinnedCount: number;
  p2pUnpinnedBytes: number;
  p2pPinnedCount: number;
  p2pPinnedBytes: number;
}

export interface StorageUsage {
  totalBytes: number;
  unpinnedBytes: number;
  pinnedBytes: number;
  untrackedBytes: number;
  debridBytes: number;
}

export type StorageIssueKind = "incomplete" | "unreadable" | "missing" | "size_mismatch";

export interface StorageIssue {
  infoHash: string;
  title: string;
  fileIndex: number;
  path: string;
  kind: StorageIssueKind;
  sizeBytes: number;
  completedBytes?: number;
  detail?: string;
  pinned: boolean;
  external: boolean;
}

export interface StorageAnalysis {
  scannedTorrents: number;
  scannedFiles: number;
  issues: StorageIssue[];
  incompleteCount: number;
  unreadableCount: number;
  missingCount: number;
  sizeMismatchCount: number;
  reclaimableBytes: number;
}

export interface StorageCleanupResult {
  cleanedIssues: number;
  removedFiles: number;
  removedBytes: number;
  skippedProtected: number;
}

export interface AdminOverview {
  service: string;
  uptimeSec: number;
  cacheDir: string;
  storageLimitBytes: number;
  debridCacheLimitBytes: number;
  storage: StorageUsage;
  debridProvider: string;
  debridProviders?: string[];
  p2pDisabled?: boolean;
  setupCompleted?: boolean;
  stats: CacheStats;
  serverUrl?: string;
  repos: Record<string, string>;
}

export interface TorrentFileRecord {
  infoHash: string;
  fileIndex: number;
  path: string;
  size: number;
  modTime?: number;
  parsedVolume: string;
  parsedChapter: string;
  groupName: string;
  normalizedSeries?: string;
  isArchive: boolean;
}

export interface P2PDownload {
  infoHash: string;
  name: string;
  state: string;
  source?: string;
  provider?: string;
  storagePath: string;
  external: boolean;
  pinned: boolean;
  missing: boolean;
  progress: number;
  bytesDone: number;
  totalBytes: number;
  selectedProgress?: number;
  selectedBytesDone?: number;
  selectedTotalBytes?: number;
  bytesUploaded: number;
  downloadRateBps: number;
  uploadRateBps: number;
  peers: number;
  seeders: number;
  lastAccessedAt: number;
  seriesId?: string;
  selectedFiles?: number[];
  files?: TorrentFileRecord[];
}

export interface DebridFile {
  id?: string;
  name: string;
  path: string;
  size: number;
}

export interface DebridTorrent {
  provider?: string;
  id: string;
  hash: string;
  name: string;
  size: number;
  progress: number;
  state: string;
  ready: boolean;
  seriesId?: string;
  files?: DebridFile[];
}

export interface DownloadsResponse {
  p2p: P2PDownload[] | null;
  debrid: DebridTorrent[] | null;
  debridError?: string;
}

export interface SeriesSummary {
  id: string;
  anilistId?: number;
  title: string;
  coverUrl: string;
  status?: string;
  genres?: string[];
  matched: boolean;
  releaseCount: number;
  maxSeeders: number;
  latestAt: number;
}

export interface BrowseResult {
  items: SeriesSummary[];
  page: number;
  hasNextPage: boolean;
  source: string;
}

export interface SeriesDetail {
  id: string;
  anilistId?: number;
  title: string;
  altTitles?: string[];
  coverUrl: string;
  description?: string;
  genres?: string[];
  status?: string;
  matched: boolean;
  normalizedKey: string;
  manualOverride: boolean;
  needsDiscovery?: boolean;
}

export interface ReleaseItem {
  releaseToken: string;
  nyaaId: number;
  infoHash: string;
  fileIndex: number;
  filePath?: string;
  seriesTitle?: string;
  title: string;
  torrentTitle: string;
  group?: string;
  edition?: string;
  volume?: string;
  chapter?: string;
  volumeNumber: number;
  chapterNumber: number;
  category: string;
  size: number;
  torrentSize?: number;
  seeders: number;
  leechers: number;
  completed: number;
  publishedAt: number;
  availability: "local" | "debrid_cached" | "downloading" | "p2p_seeded" | "uncached" | string;
  downloadProgress?: number;
  format?: string;
}

export interface ReleasesResponse {
  seriesId: string;
  releases: ReleaseItem[];
  hasMoreForShowAll?: boolean;
}

export interface PageInfo {
  index: number;
  name: string;
}

export interface PagesResult {
  releaseToken: string;
  ready: boolean;
  isPlaceholder: boolean;
  pageCount: number;
  pages: PageInfo[];
  provider?: string;
  state?: string;
  progress?: number;
  speedBps?: number;
  peers?: number;
  seeders?: number;
}

export interface AniListResult {
  anilistId: number;
  title: string;
  coverUrl: string;
  status: string;
}

export interface LibraryTorrent {
  infoHash: string;
  title: string;
  category: string;
  pinned: boolean;
  state: string;
  external: boolean;
  missing: boolean;
  size: number;
  bytesDone: number;
  anilistId?: number;
  hasTorrentOverride?: boolean;
  large?: boolean;
}

export interface LibrarySeries {
  id: string;
  normalizedKey: string;
  normalizedKeys: string[];
  anilistId?: number;
  title: string;
  anilistTitle?: string;
  displayTitle?: string;
  customCoverUrl?: string;
  coverUrl: string;
  matched: boolean;
  manualOverride: boolean;
  hasMapping: boolean;
  torrentCount: number;
  totalBytes: number;
  torrents: LibraryTorrent[];
}

export interface ReleaseUnit {
  releaseKey: string;
  path: string;
  kind: "archive" | "folder" | string;
  fileIndex: number;
  pageCount?: number;
  size: number;
  volume: string;
  chapter: string;
  parsedVolume: string;
  parsedChapter: string;
  volumeOverride: string;
  chapterOverride: string;
  volumeOverrideSet: boolean;
  chapterOverrideSet: boolean;
}

export interface ReleaseUnitsResponse {
  infoHash: string;
  units: ReleaseUnit[];
  large?: boolean;
}

export interface LibraryResponse {
  items: LibrarySeries[];
  total: number;
  page: number;
  limit: number;
  hasNextPage: boolean;
  uncategorizedCount: number;
}

export interface AdminSettingsPatch {
  nyaaUrl?: string;
  defaultUncachedPolicy?: string;
  defaultSort?: string;
  defaultCategory?: string;
  storageLimitBytes?: number;
  debridCacheLimitBytes?: number;
  p2pSeedRatio?: number;
  p2pSeedMaxDurationSec?: number;
  p2pMaxUploadBps?: number;
  p2pMaxDownloadBps?: number;
  cacheBypass?: boolean;
  hideUncachedTorrents?: boolean;
  dedupReleases?: boolean;
  hideChapters?: boolean;
  deleteUncachedProbe?: boolean;
  seriesAdminMode?: string;
  setupCompleted?: boolean;
  logLevel?: string;
  logFormat?: string;
}

export interface AdminSettings {
  nyaaUrl: string;
  defaultUncachedPolicy: string;
  defaultSort: string;
  defaultCategory: string;
  storageLimitBytes: number;
  debridCacheLimitBytes: number;
  p2pDisabled?: boolean;
  p2pSeedRatio: number;
  p2pSeedMaxDurationSec: number;
  p2pMaxUploadBps: number;
  p2pMaxDownloadBps: number;
  cacheBypass: boolean;
  hideUncachedTorrents: boolean;
  dedupReleases: boolean;
  hideChapters: boolean;
  seriesAdminMode: string;
  setupCompleted?: boolean;
  deleteUncachedProbe?: boolean;
  hasAdminKey: boolean;
  hasApiToken: boolean;
  logLevel: string;
  logFormat: string;
  logSensitiveInfo: boolean;
  logViewerMaxMb: number;
}

export interface CredentialField {
  key: string;
  label: string;
  placeholder: string;
  secret: boolean;
  required: boolean;
}

export interface DebridServiceView {
  id: string;
  name: string;
  description: string;
  logoUrl?: string;
  keyUrl?: string;
  supportsCacheCheck: boolean;
  untested?: boolean;
  fields: CredentialField[];
  enabled: boolean;
  configured: boolean;
  active: boolean;
  maskedCredentials: Record<string, string>;
}

export interface ServicesResponse {
  services: DebridServiceView[];
}

export interface ServiceTestResult {
  ok: boolean;
  provider: string;
  latencyMs?: number;
  error?: string;
}

export interface IndexerTorrentItem {
  nyaaId: number;
  infoHash: string;
  title: string;
  category: string;
  size: number;
  sizeLabel?: string;
  seeders: number;
  leechers: number;
  completed: number;
  publishedAt: number;
  normalizedTitle: string;
  seriesId: string;
  matched: boolean;
  volume?: string;
  chapter?: string;
  group?: string;
  format?: string;
  isBatch?: boolean;
  disregarded?: boolean;
  inCatalog: boolean;
  inspected: boolean;
  p2pState?: string;
  debridCached?: boolean;
  large?: boolean;
}

export interface IndexerSearchResult {
  query: string;
  category: string;
  sort: string;
  page: number;
  hasNextPage: boolean;
  source: string;
  items: IndexerTorrentItem[];
}

export interface IndexerImportResult {
  infoHash: string;
  seriesId: string;
  matched: boolean;
  normalizedTitle: string;
  fileCount: number;
  releases: ReleaseItem[];
  large?: boolean;
}

export interface IndexerTestResult {
  ok: boolean;
  url: string;
  source?: string;
  resultCount?: number;
  latencyMs?: number;
  error?: string;
}

export interface LogEntry {
  id: number;
  time: string;
  level: "trace" | "debug" | "info" | "warn" | "error" | "fatal" | string;
  module: string;
  msg: string;
  requestId?: string;
  attrs?: Record<string, unknown>;
}

export interface LogStatusConfig {
  enabled: boolean;
  level: string;
  format: string;
  sensitiveInfo: boolean;
  viewerMaxMb: number;
  diskBytes: number;
  bufferEntries: number;
  bufferMaxEntries: number;
  bufferBytes: number;
}

export interface LogsQueryResult {
  enabled: boolean;
  entries: LogEntry[];
  totalMatched: number;
  totalBuffered: number;
  hasMore: boolean;
  nextBeforeId?: number;
  modules: string[];
  counts: Record<string, number>;
  config: LogStatusConfig;
}

export interface ReposResponse {
  serverUrl?: string;
  repos: Record<string, string>;
}

export interface SeriesResolutionResponse {
  seriesId: string;
}

export interface StatusResponse {
  status: string;
}

export interface StartDownloadRequest {
  infoHash?: string;
  releaseToken?: string;
  fileIndices?: number[];
  dirPrefix?: string;
  allFiles?: boolean;
  pinned?: boolean;
}

export interface StartDownloadResponse {
  status: string;
  source?: string;
}

export interface StorageScanResponse {
  scannedTorrents: number;
  adoptedEntries: number;
  prunedEntries: number;
}

export interface StorageCleanupRequest {
  infoHash?: string;
  fileIndex?: number;
  kinds?: string[];
  includeProtected: boolean;
}

export interface CachePurgeResponse {
  purged: string;
  pruned?: number;
}

export interface ServiceTestRequest {
  credentials?: Record<string, string>;
}

export interface ServiceUpdateRequest {
  enabled?: boolean;
  credentials?: Record<string, string>;
}

export interface LibraryListParams {
  scope?: string;
  filter?: string;
  page?: number;
  limit?: number;
  q?: string;
}

export interface LibrarySeriesMatchRequest {
  normalizedTitles: string[];
  anilistId: number;
  displayTitle: string;
  customCoverUrl: string;
}

export interface ReleaseUnitUpdateRequest {
  releaseKey: string;
  volume: string | null;
  chapter: string | null;
}

export interface IndexerSearchParams {
  q?: string;
  category?: string;
  sort?: string;
  page?: number;
  checkDebrid?: boolean;
}

export interface IndexerImportRequest {
  torrent: {
    infoHash: string;
    nyaaId: number;
    title: string;
    category: string;
    size: number;
    sizeLabel?: string;
    seeders: number;
    leechers: number;
    completed: number;
    publishedAt: number;
  };
  inspect?: boolean;
}

export interface AniListSearchResponse {
  results: AniListResult[];
}

export interface LogsClearResponse {
  status: string;
  cleared: number;
}

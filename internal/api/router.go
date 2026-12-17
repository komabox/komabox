// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP router, authentication middleware, Admin API, repo host, and REST handlers for Komabox.
package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/imaging"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
	"github.com/komabox/komabox/internal/transfer"
	"github.com/komabox/komabox/internal/version"
)

const (
	maxJSONBodyBytes   int64 = 1 << 20  // 1 MiB
	maxStreamPageBytes int64 = 64 << 20 // 64 MiB per page
)

var (
	httpLogger  = logging.Module("http")
	adminLogger = logging.Module("admin")
)

// Dependencies bundles all backend services exposed by the HTTP router.
type Dependencies struct {
	Runtime    *config.Runtime
	Store      *store.Store
	Catalog    *catalog.Service
	Stream     *stream.Engine
	Nyaa       *nyaa.Client
	Metadata   metadata.MetadataEnricher
	Debrid     *debrid.Manager
	Storage    *storage.Manager
	Transfers  *transfer.Manager
	Logs       *logging.Manager
	HTTPClient *http.Client
	WebHandler http.Handler
}

// Server holds dependencies and the runtime config owner for the Komabox HTTP API.
type Server struct {
	rt        *config.Runtime
	store     *store.Store
	catalog   *catalog.Service
	stream    *stream.Engine
	nyaa      *nyaa.Client
	metadata  metadata.MetadataEnricher
	debrid    *debrid.Manager
	storage   *storage.Manager
	transfers *transfer.Manager
	logs      *logging.Manager
	http      *http.Client
	startedAt time.Time

	updateMu    sync.Mutex
	updateCache *updateCacheEntry
}

// NewRouter constructs the HTTP handler with REST API routes (used by tests and simple wiring).
func NewRouter(rt *config.Runtime, st *store.Store, cat *catalog.Service, streamEngine *stream.Engine) http.Handler {
	return NewRouterWithDeps(Dependencies{
		Runtime: rt,
		Store:   st,
		Catalog: cat,
		Stream:  streamEngine,
	})
}

// NewRouterWithDeps constructs the full HTTP handler including Admin API, extension repo host, and Web UI.
func NewRouterWithDeps(deps Dependencies) http.Handler {
	s := &Server{
		rt:        deps.Runtime,
		store:     deps.Store,
		catalog:   deps.Catalog,
		stream:    deps.Stream,
		nyaa:      deps.Nyaa,
		metadata:  deps.Metadata,
		debrid:    deps.Debrid,
		storage:   deps.Storage,
		transfers: deps.Transfers,
		logs:      deps.Logs,
		http:      deps.HTTPClient,
		startedAt: time.Now().UTC(),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Extension client API v1.
	mux.HandleFunc("GET /api/v1/auth-check", s.withAPIAuth(s.handleAuthCheck))
	mux.HandleFunc("GET /api/v1/browse", s.withAPIAuth(s.handleBrowse))
	mux.HandleFunc("GET /api/v1/search", s.withAPIAuth(s.handleSearch))
	mux.HandleFunc("GET /api/v1/manga/{seriesId}", s.withAPIAuth(s.handleGetManga))
	mux.HandleFunc("GET /api/v1/manga/{seriesId}/releases", s.withAPIAuth(s.handleGetReleases))
	mux.HandleFunc("GET /api/v1/release/{releaseToken}/series", s.withAPIAuth(s.handleResolveReleaseSeries))
	mux.HandleFunc("GET /api/v1/stream/{releaseToken}/pages", s.withAPIAuth(s.handleStreamPages))
	mux.HandleFunc("GET /api/v1/stream/{releaseToken}/pages/{pageIndex}", s.withPageStreamAuth(s.handleStreamPage))
	mux.HandleFunc("GET /api/v1/repos", s.withAPIAuth(s.handleRepos))

	// Extension repository host.
	mux.HandleFunc("GET /repo/{client}/{path...}", s.handleRepoFile)

	// Admin dashboard API.
	mux.HandleFunc("GET /admin/api/auth-check", s.withAdminAuth(s.handleAuthCheck))
	mux.HandleFunc("GET /admin/api/overview", s.withAdminAuth(s.handleAdminOverview))
	mux.HandleFunc("GET /admin/api/update", s.withAdminAuth(s.handleAdminUpdateCheck))
	mux.HandleFunc("GET /admin/api/downloads", s.withAdminAuth(s.handleAdminDownloads))
	mux.HandleFunc("POST /admin/api/downloads", s.withAdminAuth(s.handleAdminStartDownload))
	mux.HandleFunc("POST /admin/api/downloads/{infoHash}/pause", s.withAdminAuth(s.handleAdminPause))
	mux.HandleFunc("POST /admin/api/downloads/{infoHash}/resume", s.withAdminAuth(s.handleAdminResume))
	mux.HandleFunc("POST /admin/api/downloads/{infoHash}/pin", s.withAdminAuth(s.handleAdminPin))
	mux.HandleFunc("PUT /admin/api/downloads/{infoHash}/files", s.withAdminAuth(s.handleAdminSetFiles))
	mux.HandleFunc("DELETE /admin/api/downloads/{infoHash}", s.withAdminAuth(s.handleAdminRemove))
	mux.HandleFunc("DELETE /admin/api/downloads/debrid/{provider}/{id}", s.withAdminAuth(s.handleAdminRemoveDebrid))
	mux.HandleFunc("POST /admin/api/storage/scan", s.withAdminAuth(s.handleAdminStorageScan))
	mux.HandleFunc("POST /admin/api/storage/analyze", s.withAdminAuth(s.handleAdminStorageAnalyze))
	mux.HandleFunc("POST /admin/api/storage/cleanup", s.withAdminAuth(s.handleAdminStorageCleanup))
	mux.HandleFunc("POST /admin/api/cache/purge", s.withAdminAuth(s.handleAdminCachePurge))
	mux.HandleFunc("GET /admin/api/mappings", s.withAdminAuth(s.handleAdminListMappings))
	mux.HandleFunc("PUT /admin/api/mappings", s.withAdminAuth(s.handleAdminUpsertMapping))
	mux.HandleFunc("DELETE /admin/api/mappings/{normalizedTitle}", s.withAdminAuth(s.handleAdminDeleteMapping))
	mux.HandleFunc("GET /admin/api/library", s.withAdminAuth(s.handleAdminLibraryList))
	mux.HandleFunc("PUT /admin/api/library/series", s.withAdminAuth(s.handleAdminLibraryUpdateSeries))
	mux.HandleFunc("DELETE /admin/api/library/series/mapping", s.withAdminAuth(s.handleAdminLibraryResetMapping))
	mux.HandleFunc("PUT /admin/api/library/torrents/{infoHash}/category", s.withAdminAuth(s.handleAdminLibraryUpdateTorrentCategory))
	mux.HandleFunc("PUT /admin/api/library/torrents/{infoHash}/match", s.withAdminAuth(s.handleAdminLibraryUpdateTorrentMatch))
	mux.HandleFunc("DELETE /admin/api/library/torrents/{infoHash}/match", s.withAdminAuth(s.handleAdminLibraryResetTorrentMatch))
	mux.HandleFunc("GET /admin/api/library/torrents/{infoHash}/releases", s.withAdminAuth(s.handleAdminLibraryListReleases))
	mux.HandleFunc("PUT /admin/api/library/torrents/{infoHash}/releases", s.withAdminAuth(s.handleAdminLibraryUpdateRelease))
	mux.HandleFunc("GET /admin/api/anilist/search", s.withAdminAuth(s.handleAdminAniListSearch))
	mux.HandleFunc("GET /admin/api/settings", s.withAdminAuth(s.handleAdminGetSettings))
	mux.HandleFunc("PUT /admin/api/settings", s.withAdminAuth(s.handleAdminUpdateSettings))
	mux.HandleFunc("GET /admin/api/services", s.withAdminAuth(s.handleAdminListServices))
	mux.HandleFunc("PUT /admin/api/services/order", s.withAdminAuth(s.handleAdminReorderServices))
	mux.HandleFunc("PUT /admin/api/services/{id}", s.withAdminAuth(s.handleAdminUpdateService))
	mux.HandleFunc("POST /admin/api/services/{id}/test", s.withAdminAuth(s.handleAdminTestService))
	mux.HandleFunc("GET /admin/api/indexer/search", s.withAdminAuth(s.handleAdminIndexerSearch))
	mux.HandleFunc("POST /admin/api/indexer/import", s.withAdminAuth(s.handleAdminIndexerImport))
	mux.HandleFunc("POST /admin/api/indexer/test", s.withAdminAuth(s.handleAdminTestIndexer))
	mux.HandleFunc("GET /admin/api/logs", s.withAdminAuth(s.handleAdminLogs))
	mux.HandleFunc("GET /admin/api/logs/stream", s.withAdminAuth(s.handleAdminLogsStream))
	mux.HandleFunc("GET /admin/api/logs/export", s.withAdminAuth(s.handleAdminLogsExport))
	mux.HandleFunc("DELETE /admin/api/logs", s.withAdminAuth(s.handleAdminLogsClear))

	if deps.WebHandler != nil {
		mux.Handle("GET /", deps.WebHandler)
	}
	return withRequestLogging(withSecurityHeaders(mux))
}

func (s *Server) getConfig() config.Config {
	return s.rt.Current()
}

func (s *Server) handleAuthCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	status := http.StatusOK
	dbState := "ok"
	if err := s.store.Ping(r.Context()); err != nil {
		status = http.StatusServiceUnavailable
		dbState = "error"
	}
	seriesAdminMode := cfg.SeriesAdminMode
	if cfg.AdminKey == "" {
		seriesAdminMode = config.SeriesAdminModeHide
	}
	payload := map[string]any{
		"service":              "komabox",
		"status":               dbState,
		"seriesAdminMode":      seriesAdminMode,
		"adminEnabled":         cfg.AdminKey != "",
		"accessTokenRequired":  cfg.APIToken != "",
		"indexerConfigured":    cfg.NyaaURL != "",
		"browserReaderEnabled": !cfg.BrowserReaderDisabled,
	}
	if isAuthorizedForHealthzDetails(cfg, r) {
		payload["uptimeSec"] = int64(time.Since(s.startedAt).Seconds())
		payload["storageLimitBytes"] = cfg.StorageLimitBytes
		payload["defaultSort"] = cfg.DefaultSort
		payload["defaultCategory"] = cfg.DefaultCategory
		payload["nyaaUrl"] = cfg.NyaaURL
		payload["version"] = version.Version
		payload["commit"] = version.Commit
	}
	writeJSON(w, status, payload)
}

func isAuthorizedForHealthzDetails(cfg config.Config, r *http.Request) bool {
	if cfg.AdminKey == "" && cfg.APIToken == "" {
		return true
	}
	tok := extractHeaderToken(r)
	return (cfg.AdminKey != "" && tokensMatch(tok, cfg.AdminKey)) ||
		(cfg.APIToken != "" && tokensMatch(tok, cfg.APIToken))
}

func (s *Server) isAdminRequest(cfg config.Config, r *http.Request) bool {
	return cfg.AdminKey != "" && tokensMatch(extractHeaderToken(r), cfg.AdminKey)
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	s.serveBrowseOrSearch(w, r, "")
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	s.serveBrowseOrSearch(w, r, q)
}

func (s *Server) requestCacheBypass(r *http.Request) bool {
	cfg := s.getConfig()
	if cfg.CacheBypass {
		return true
	}
	if !s.isAdminRequest(cfg, r) {
		return false
	}
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("nocache")))
	if raw == "" {
		raw = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("bypassCache")))
	}
	return raw == "1" || raw == "true" || raw == "yes"
}

func (s *Server) serveBrowseOrSearch(w http.ResponseWriter, r *http.Request, query string) {
	q := r.URL.Query()
	page := parsePositiveInt(q.Get("page"), 1)
	rawCat := strings.TrimSpace(q.Get("category"))
	if rawCat == "" || strings.EqualFold(rawCat, "default") {
		rawCat = s.getConfig().DefaultCategory
	}
	cat := nyaa.NormalizeCategory(rawCat)
	rawSort := strings.TrimSpace(q.Get("sort"))
	if rawSort == "" || strings.EqualFold(rawSort, "default") {
		rawSort = s.getConfig().DefaultSort
	}
	sortKey := nyaa.NormalizeSort(rawSort)
	if catalog.IsRecentSort(rawSort) {
		sortKey = catalog.SortRecent
	}

	res, err := s.catalog.Browse(r.Context(), catalog.BrowseRequest{
		Query:       query,
		Category:    cat,
		Sort:        sortKey,
		Page:        page,
		BypassCache: s.requestCacheBypass(r),
	})
	if err != nil {
		httpLogger.WarnContext(r.Context(), "browse/search failed", "err", err)
		writeError(w, http.StatusBadGateway, sanitizeClientError(err, "upstream indexer request failed"))
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetManga(w http.ResponseWriter, r *http.Request) {
	seriesID := r.PathValue("seriesId")
	ctx := r.Context()
	if s.requestCacheBypass(r) {
		ctx = config.WithCacheBypass(ctx)
	}
	detail, err := s.catalog.GetSeries(ctx, seriesID)
	if err != nil {
		httpLogger.WarnContext(r.Context(), "get series failed", "seriesId", seriesID, "err", err)
		writeError(w, http.StatusBadRequest, sanitizeClientError(err, "series lookup failed"))
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleGetReleases(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	seriesID := r.PathValue("seriesId")
	q := r.URL.Query()
	policy := config.ClampUncachedPolicy(cfg.EffectiveUncachedPolicy(), q.Get("uncached"))
	cat := strings.TrimSpace(q.Get("category"))
	if cat == "" || strings.EqualFold(cat, "default") {
		cat = cfg.DefaultCategory
	} else {
		cat = nyaa.NormalizeCategory(cat)
	}
	viewMode := strings.ToLower(strings.TrimSpace(q.Get("view")))
	isWebView := viewMode == "web"
	isAllView := viewMode == "all"
	releasePolicy := policy
	if isWebView || isAllView {
		releasePolicy = config.UncachedPolicyP2P
	}
	releases, err := s.catalog.GetReleases(r.Context(), seriesID, catalog.ReleasesOptions{
		UncachedPolicy: releasePolicy,
		Category:       cat,
		DiscoverSort:   q.Get("discover"),
		BypassCache:    s.requestCacheBypass(r),
		HideUncached:   !isWebView && !isAllView && cfg.HideUncachedTorrents,
		DedupReleases:  !isWebView && !isAllView && cfg.DedupReleases,
		HideChapters:   !isWebView && !isAllView && cfg.HideChapters,
	})
	if err != nil {
		httpLogger.WarnContext(r.Context(), "get releases failed", "seriesId", seriesID, "err", err)
		writeError(w, http.StatusBadRequest, sanitizeClientError(err, "release lookup failed"))
		return
	}
	response := map[string]any{
		"seriesId": seriesID,
		"releases": releases,
	}
	if strings.TrimSpace(q.Get("checkShowAll")) == "1" {
		hasMoreForShowAll := true
		baseOpts := catalog.ReleasesOptions{
			Category:     cat,
			DiscoverSort: q.Get("discover"),
			BypassCache:  s.requestCacheBypass(r),
		}
		if isWebView || isAllView {
			filteredOpts := baseOpts
			filteredOpts.UncachedPolicy = policy
			filteredOpts.HideUncached = cfg.HideUncachedTorrents
			filteredOpts.DedupReleases = cfg.DedupReleases
			filteredOpts.HideChapters = cfg.HideChapters
			filtered, compareErr := s.catalog.GetReleases(r.Context(), seriesID, filteredOpts)
			if compareErr != nil {
				httpLogger.WarnContext(r.Context(), "compare filtered releases failed", "seriesId", seriesID, "err", compareErr)
			} else {
				hasMoreForShowAll = len(releases) > len(filtered)
			}
		} else {
			allOpts := baseOpts
			allOpts.UncachedPolicy = config.UncachedPolicyP2P
			all, compareErr := s.catalog.GetReleases(r.Context(), seriesID, allOpts)
			if compareErr != nil {
				httpLogger.WarnContext(r.Context(), "compare all releases failed", "seriesId", seriesID, "err", compareErr)
			} else {
				hasMoreForShowAll = len(all) > len(releases)
			}
		}
		response["hasMoreForShowAll"] = hasMoreForShowAll
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleResolveReleaseSeries(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("releaseToken")
	seriesID, err := s.catalog.ResolveSeriesForRelease(r.Context(), tok)
	if err != nil {
		httpLogger.WarnContext(r.Context(), "resolve release series failed", "err", err)
		writeError(w, http.StatusBadRequest, sanitizeClientError(err, "release lookup failed"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"seriesId":     seriesID,
		"releaseToken": tok,
	})
}

func (s *Server) handleStreamPages(w http.ResponseWriter, r *http.Request) {
	if s.stream == nil {
		writeError(w, http.StatusServiceUnavailable, "streaming engine unavailable")
		return
	}
	tok := r.PathValue("releaseToken")
	uncached := r.URL.Query().Get("uncached")
	res, err := s.stream.GetPages(r.Context(), tok, uncached)
	if err != nil {
		httpLogger.WarnContext(r.Context(), "stream get pages failed", "err", err)
		writeError(w, http.StatusBadRequest, sanitizeClientError(err, "stream unavailable"))
		return
	}
	if res.IsPlaceholder {
		w.Header().Set("Cache-Control", "no-store")
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleStreamPage(w http.ResponseWriter, r *http.Request) {
	if s.stream == nil {
		writeError(w, http.StatusServiceUnavailable, "streaming engine unavailable")
		return
	}
	tok := r.PathValue("releaseToken")
	idx, err := strconv.Atoi(r.PathValue("pageIndex"))
	if err != nil || idx < 0 {
		writeError(w, http.StatusBadRequest, "invalid pageIndex")
		return
	}
	uncached := r.URL.Query().Get("uncached")
	rc, _, contentType, isPlaceholder, err := s.stream.OpenPage(r.Context(), tok, idx, uncached)
	if err != nil {
		httpLogger.WarnContext(r.Context(), "stream open page failed", "pageIndex", idx, "err", err)
		writeError(w, http.StatusBadRequest, sanitizeClientError(err, "page unavailable"))
		return
	}
	defer rc.Close()

	cfg := s.getConfig()
	cacheControl := "public, max-age=3600"
	if isPlaceholder {
		cacheControl = "no-store"
	} else if cfg.APIToken != "" {
		cacheControl = "private, max-age=3600"
	}
	if requestDownscale(r) && !isPlaceholder {
		data, readErr := io.ReadAll(io.LimitReader(rc, maxStreamPageBytes))
		if readErr != nil {
			httpLogger.WarnContext(r.Context(), "stream read page failed", "pageIndex", idx, "err", readErr)
			writeError(w, http.StatusInternalServerError, "page unavailable")
			return
		}
		result := imaging.Downscale(r.Context(), data, contentType)
		w.Header().Set("Content-Type", result.ContentType)
		w.Header().Set("Cache-Control", cacheControl)
		w.Header().Set("Content-Length", strconv.Itoa(len(result.Data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(result.Data)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", cacheControl)
	if sized, ok := rc.(interface{ Size() int64 }); ok && sized.Size() > 0 && sized.Size() <= maxStreamPageBytes {
		w.Header().Set("Content-Length", strconv.FormatInt(sized.Size(), 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(rc, maxStreamPageBytes))
}

func requestDownscale(r *http.Request) bool {
	raw := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("downscale")))
	return raw == "1" || raw == "true" || raw == "yes"
}

func writeAuthError(w http.ResponseWriter, provided string) {
	if provided == "" {
		writeJSONError(w, http.StatusUnauthorized, "access token required", authCodeAccessTokenRequired)
		return
	}
	writeJSONError(w, http.StatusUnauthorized, "invalid access token", authCodeInvalidAccessToken)
}

func (s *Server) withAPIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.getConfig()
		if cfg.APIToken == "" {
			next(w, r)
			return
		}
		tok := extractHeaderToken(r)
		if tokensMatch(tok, cfg.APIToken) || (cfg.AdminKey != "" && tokensMatch(tok, cfg.AdminKey)) {
			next(w, r)
			return
		}
		writeAuthError(w, tok)
	}
}

// withPageStreamAuth protects page image streams. It accepts APIToken via standard auth headers
// or ?token= for extension <img>/reader compatibility, and accepts AdminKey via standard auth
// headers only (never via ?token=).
func (s *Server) withPageStreamAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.getConfig()
		if cfg.APIToken == "" {
			next(w, r)
			return
		}
		tok := extractHeaderToken(r)
		if tokensMatch(tok, cfg.APIToken) || (cfg.AdminKey != "" && tokensMatch(tok, cfg.AdminKey)) {
			next(w, r)
			return
		}
		qTok := strings.TrimSpace(r.URL.Query().Get("token"))
		if qTok != "" && tokensMatch(qTok, cfg.APIToken) {
			next(w, r)
			return
		}
		provided := tok
		if provided == "" {
			provided = qTok
		}
		writeAuthError(w, provided)
	}
}

func (s *Server) withAdminAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.getConfig()
		if cfg.AdminKey == "" {
			writeError(w, http.StatusForbidden, "admin dashboard is disabled (set KOMABOX_ADMIN_KEY to enable)")
			return
		}
		if !tokensMatch(extractHeaderToken(r), cfg.AdminKey) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func tokensMatch(provided, expected string) bool {
	if len(provided) == 0 || len(expected) == 0 {
		return false
	}
	sumA := sha256.Sum256([]byte(provided))
	sumB := sha256.Sum256([]byte(expected))
	return subtle.ConstantTimeCompare(sumA[:], sumB[:]) == 1
}

func extractHeaderToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if h := strings.TrimSpace(r.Header.Get("X-API-Token")); h != "" {
		return h
	}
	return ""
}

func withSecurityHeaders(next http.Handler) http.Handler {
	const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

func parsePositiveInt(raw string, fallback int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSONError(w, status, msg, "")
}

func writeJSONError(w http.ResponseWriter, status int, msg, code string) {
	if lw, ok := w.(*loggingResponseWriter); ok {
		lw.errMsg = msg
	}
	payload := map[string]string{"error": msg}
	if code != "" {
		payload["code"] = code
	}
	writeJSON(w, status, payload)
}

type loggingResponseWriter struct {
	http.ResponseWriter
	status int
	bytes  int64
	errMsg string
}

func (lw *loggingResponseWriter) WriteHeader(code int) {
	lw.status = code
	lw.ResponseWriter.WriteHeader(code)
}

func (lw *loggingResponseWriter) Write(b []byte) (int, error) {
	if lw.status == 0 {
		lw.status = http.StatusOK
	}
	n, err := lw.ResponseWriter.Write(b)
	lw.bytes += int64(n)
	return n, err
}

func (lw *loggingResponseWriter) Flush() {
	if f, ok := lw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (lw *loggingResponseWriter) Unwrap() http.ResponseWriter {
	return lw.ResponseWriter
}

func sanitizeClientError(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" || len(msg) > 200 {
		return fallback
	}
	lower := strings.ToLower(msg)
	for _, sensitive := range []string{
		"://",
		"/data/",
		"/torrents/",
		"no such file or directory",
		"permission denied",
		"dial tcp",
		"lookup ",
		"sql:",
		"sqlite",
		"tls:",
		"x509:",
		"connection refused",
		"eof",
	} {
		if strings.Contains(lower, sensitive) {
			return fallback
		}
	}
	return msg
}

func withRequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := logging.SanitizeRequestID(r.Header.Get("X-Request-ID"))
		ctx := logging.WithRequestID(r.Context(), reqID)
		r = r.WithContext(ctx)
		w.Header().Set("X-Request-ID", reqID)

		lw := &loggingResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(lw, r)

		durMs := time.Since(start).Milliseconds()
		p := r.URL.Path
		clientIP := extractClientIP(r)
		switch {
		case lw.status >= 500:
			httpLogger.ErrorContext(ctx, "http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs, "bytes", lw.bytes, "clientIp", clientIP, "err", lw.errMsg)
		case lw.status >= 400:
			httpLogger.WarnContext(ctx, "http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs, "bytes", lw.bytes, "clientIp", clientIP, "err", lw.errMsg)
		case isVerboseHTTPPath(p):
			httpLogger.DebugContext(ctx, "http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs, "bytes", lw.bytes, "clientIp", clientIP)
		default:
			httpLogger.InfoContext(ctx, "http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs, "bytes", lw.bytes, "clientIp", clientIP)
		}
	})
}

func extractClientIP(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		return cf
	}
	if tci := strings.TrimSpace(r.Header.Get("True-Client-IP")); tci != "" {
		return tci
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := strings.TrimSpace(first); ip != "" {
			return ip
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func isVerboseHTTPPath(p string) bool {
	if p == "/healthz" {
		return true
	}
	if p == "/admin/api/logs" || strings.HasPrefix(p, "/admin/api/logs/") {
		return true
	}
	if strings.HasPrefix(p, "/api/v1/stream/") && strings.Contains(p, "/pages/") {
		return true
	}
	return !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/admin/api/") && !strings.HasPrefix(p, "/repo/")
}

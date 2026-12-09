// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api implements the HTTP router, authentication middleware, Admin API, repo host, and REST handlers for Komabox.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
)

// Dependencies bundles all backend services exposed by the HTTP router.
type Dependencies struct {
	Config     config.Config
	Store      *store.Store
	Catalog    *catalog.Service
	Stream     *stream.Engine
	Nyaa       *nyaa.Client
	Metadata   metadata.MetadataEnricher
	Debrid     *debrid.Manager
	P2P        *p2p.Manager
	HTTPClient *http.Client
	WebHandler http.Handler
}

// Server holds dependencies and mutable runtime config for the Komabox HTTP API.
type Server struct {
	mu        sync.RWMutex
	cfg       config.Config
	store     *store.Store
	catalog   *catalog.Service
	stream    *stream.Engine
	nyaa      *nyaa.Client
	metadata  metadata.MetadataEnricher
	debrid    *debrid.Manager
	p2p       *p2p.Manager
	http      *http.Client
	startedAt time.Time
}

// NewRouter constructs the HTTP handler with REST API routes (used by tests and simple wiring).
func NewRouter(cfg config.Config, st *store.Store, cat *catalog.Service, streamEngine *stream.Engine) http.Handler {
	return NewRouterWithDeps(Dependencies{
		Config:  cfg,
		Store:   st,
		Catalog: cat,
		Stream:  streamEngine,
	})
}

// NewRouterWithDeps constructs the full HTTP handler including Admin API, extension repo host, and Web UI.
func NewRouterWithDeps(deps Dependencies) http.Handler {
	s := &Server{
		cfg:       deps.Config,
		store:     deps.Store,
		catalog:   deps.Catalog,
		stream:    deps.Stream,
		nyaa:      deps.Nyaa,
		metadata:  deps.Metadata,
		debrid:    deps.Debrid,
		p2p:       deps.P2P,
		http:      deps.HTTPClient,
		startedAt: time.Now().UTC(),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Extension client API v1.
	mux.HandleFunc("GET /api/v1/browse", s.withAPIAuth(s.handleBrowse))
	mux.HandleFunc("GET /api/v1/search", s.withAPIAuth(s.handleSearch))
	mux.HandleFunc("GET /api/v1/manga/{seriesId}", s.withAPIAuth(s.handleGetManga))
	mux.HandleFunc("GET /api/v1/manga/{seriesId}/releases", s.withAPIAuth(s.handleGetReleases))
	mux.HandleFunc("GET /api/v1/release/{releaseToken}/series", s.withAPIAuth(s.handleResolveReleaseSeries))
	mux.HandleFunc("GET /api/v1/stream/{releaseToken}/pages", s.withAPIAuth(s.handleStreamPages))
	mux.HandleFunc("GET /api/v1/stream/{releaseToken}/pages/{pageIndex}", s.withAPIAuth(s.handleStreamPage))

	// Extension repository host.
	mux.HandleFunc("GET /repo/{client}/{path...}", s.handleRepoFile)

	// Admin dashboard API.
	mux.HandleFunc("GET /admin/api/overview", s.withAdminAuth(s.handleAdminOverview))
	mux.HandleFunc("GET /admin/api/downloads", s.withAdminAuth(s.handleAdminDownloads))
	mux.HandleFunc("POST /admin/api/downloads/{infoHash}/pause", s.withAdminAuth(s.handleAdminPause))
	mux.HandleFunc("POST /admin/api/downloads/{infoHash}/resume", s.withAdminAuth(s.handleAdminResume))
	mux.HandleFunc("POST /admin/api/downloads/{infoHash}/pin", s.withAdminAuth(s.handleAdminPin))
	mux.HandleFunc("PUT /admin/api/downloads/{infoHash}/files", s.withAdminAuth(s.handleAdminSetFiles))
	mux.HandleFunc("DELETE /admin/api/downloads/{infoHash}", s.withAdminAuth(s.handleAdminRemove))
	mux.HandleFunc("POST /admin/api/storage/scan", s.withAdminAuth(s.handleAdminStorageScan))
	mux.HandleFunc("POST /admin/api/cache/purge", s.withAdminAuth(s.handleAdminCachePurge))
	mux.HandleFunc("GET /admin/api/mappings", s.withAdminAuth(s.handleAdminListMappings))
	mux.HandleFunc("PUT /admin/api/mappings", s.withAdminAuth(s.handleAdminUpsertMapping))
	mux.HandleFunc("DELETE /admin/api/mappings/{normalizedTitle}", s.withAdminAuth(s.handleAdminDeleteMapping))
	mux.HandleFunc("GET /admin/api/anilist/search", s.withAdminAuth(s.handleAdminAniListSearch))
	mux.HandleFunc("GET /admin/api/settings", s.withAdminAuth(s.handleAdminGetSettings))
	mux.HandleFunc("PUT /admin/api/settings", s.withAdminAuth(s.handleAdminUpdateSettings))
	mux.HandleFunc("GET /admin/api/services", s.withAdminAuth(s.handleAdminListServices))
	mux.HandleFunc("PUT /admin/api/services/order", s.withAdminAuth(s.handleAdminReorderServices))
	mux.HandleFunc("PUT /admin/api/services/{id}", s.withAdminAuth(s.handleAdminUpdateService))
	mux.HandleFunc("GET /admin/api/indexer/search", s.withAdminAuth(s.handleAdminIndexerSearch))
	mux.HandleFunc("POST /admin/api/indexer/import", s.withAdminAuth(s.handleAdminIndexerImport))

	if deps.WebHandler != nil {
		mux.Handle("GET /", deps.WebHandler)
	}
	return withRequestLogging(mux)
}

func (s *Server) getConfig() config.Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Server) setConfig(cfg config.Config) {
	s.mu.Lock()
	s.cfg = cfg
	s.mu.Unlock()
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	status := http.StatusOK
	dbState := "ok"
	if err := s.store.Ping(r.Context()); err != nil {
		status = http.StatusServiceUnavailable
		dbState = "error"
	}
	writeJSON(w, status, map[string]any{
		"service":            "komabox",
		"status":             dbState,
		"uptimeSec":          int64(time.Since(s.startedAt).Seconds()),
		"nyaaUrl":            cfg.NyaaURL,
		"storageLimitBytes":  cfg.StorageLimitBytes,
		"defaultBrowseOrder": cfg.DefaultBrowseOrder,
		"defaultCategory":    cfg.DefaultCategory,
	})
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	s.serveBrowseOrSearch(w, r, "")
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	s.serveBrowseOrSearch(w, r, q)
}

func (s *Server) requestCacheBypass(r *http.Request) bool {
	if s.getConfig().CacheBypass {
		return true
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
		rawSort = s.getConfig().DefaultBrowseOrder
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
		writeError(w, http.StatusBadGateway, err.Error())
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
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleGetReleases(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	seriesID := r.PathValue("seriesId")
	q := r.URL.Query()
	policy := strings.TrimSpace(q.Get("uncached"))
	if policy == "" || strings.EqualFold(policy, "default") {
		policy = cfg.DefaultUncachedPolicy
	}
	cat := strings.TrimSpace(q.Get("category"))
	if cat == "" || strings.EqualFold(cat, "default") {
		cat = cfg.DefaultCategory
	} else {
		cat = nyaa.NormalizeCategory(cat)
	}
	viewMode := strings.ToLower(strings.TrimSpace(q.Get("view")))
	isWebView := viewMode == "web"
	isAllView := viewMode == "all"
	releases, err := s.catalog.GetReleases(r.Context(), seriesID, catalog.ReleasesOptions{
		UncachedPolicy: policy,
		Category:       cat,
		DiscoverSort:   q.Get("discover"),
		BypassCache:    s.requestCacheBypass(r),
		HideUncached:   !isWebView && !isAllView && cfg.HideUncachedTorrents,
		DedupVolumes:   !isAllView && cfg.DedupVolumes,
		HideChapters:   !isWebView && !isAllView && cfg.HideChapters,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"seriesId": seriesID,
		"releases": releases,
	})
}

func (s *Server) handleResolveReleaseSeries(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("releaseToken")
	seriesID, err := s.catalog.ResolveSeriesForRelease(r.Context(), tok)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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
		writeError(w, http.StatusBadRequest, err.Error())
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
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	defer rc.Close()

	w.Header().Set("Content-Type", contentType)
	if isPlaceholder {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=3600")
	}
	if sized, ok := rc.(interface{ Size() int64 }); ok && sized.Size() > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(sized.Size(), 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func (s *Server) withAPIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.getConfig()
		if cfg.APIToken == "" {
			next(w, r)
			return
		}
		token := extractToken(r)
		if tokensMatch(token, cfg.APIToken) || (cfg.AdminKey != "" && tokensMatch(token, cfg.AdminKey)) {
			next(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "unauthorized")
	}
}

func (s *Server) withAdminAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := s.getConfig()
		required := cfg.AdminKey
		if required == "" {
			required = cfg.APIToken
		}
		if required == "" {
			next(w, r)
			return
		}
		if !tokensMatch(extractToken(r), required) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

func tokensMatch(provided, expected string) bool {
	return len(provided) > 0 && len(expected) > 0 && subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func extractToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if h := strings.TrimSpace(r.Header.Get("X-API-Token")); h != "" {
		return h
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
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
	if lw, ok := w.(*loggingResponseWriter); ok {
		lw.errMsg = msg
	}
	writeJSON(w, status, map[string]string{"error": msg})
}

type loggingResponseWriter struct {
	http.ResponseWriter
	status int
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
	return lw.ResponseWriter.Write(b)
}

func (lw *loggingResponseWriter) Unwrap() http.ResponseWriter {
	return lw.ResponseWriter
}

func withRequestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		lw := &loggingResponseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(lw, r)

		durMs := time.Since(start).Milliseconds()
		p := r.URL.Path
		switch {
		case lw.status >= 500:
			slog.Error("http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs, "err", lw.errMsg)
		case lw.status >= 400:
			slog.Warn("http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs, "err", lw.errMsg)
		case isVerboseHTTPPath(p):
			slog.Debug("http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs)
		default:
			slog.Info("http request", "method", r.Method, "path", p, "status", lw.status, "durationMs", durMs)
		}
	})
}

func isVerboseHTTPPath(p string) bool {
	if p == "/healthz" {
		return true
	}
	if strings.HasPrefix(p, "/api/v1/stream/") && strings.Contains(p, "/pages/") {
		return true
	}
	return !strings.HasPrefix(p, "/api/") && !strings.HasPrefix(p, "/admin/api/") && !strings.HasPrefix(p, "/repo/")
}

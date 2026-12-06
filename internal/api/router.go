// Package api implements the HTTP router, authentication middleware, and REST handlers for Komabox.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/store"
	"github.com/eridil3/komabox/internal/stream"
)

// Server holds dependencies for the Komabox HTTP API.
type Server struct {
	cfg       config.Config
	store     *store.Store
	catalog   *catalog.Service
	stream    *stream.Engine
	startedAt time.Time
}

// NewRouter constructs the HTTP handler with all registered Komabox routes.
func NewRouter(cfg config.Config, st *store.Store, cat *catalog.Service, streamEngine *stream.Engine) http.Handler {
	s := &Server{
		cfg:       cfg,
		store:     st,
		catalog:   cat,
		stream:    streamEngine,
		startedAt: time.Now().UTC(),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /api/v1/browse", s.withAuth(s.handleBrowse))
	mux.HandleFunc("GET /api/v1/search", s.withAuth(s.handleSearch))
	mux.HandleFunc("GET /api/v1/manga/{seriesId}", s.withAuth(s.handleGetManga))
	mux.HandleFunc("GET /api/v1/manga/{seriesId}/releases", s.withAuth(s.handleGetReleases))
	mux.HandleFunc("GET /api/v1/stream/{releaseToken}/pages", s.withAuth(s.handleStreamPages))
	mux.HandleFunc("GET /api/v1/stream/{releaseToken}/pages/{pageIndex}", s.withAuth(s.handleStreamPage))
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	status := http.StatusOK
	dbState := "ok"
	if err := s.store.Ping(r.Context()); err != nil {
		status = http.StatusServiceUnavailable
		dbState = "error"
	}
	writeJSON(w, status, map[string]any{
		"service":          "komabox",
		"status":           dbState,
		"uptimeSec":        int64(time.Since(s.startedAt).Seconds()),
		"nyaaUrl":          s.cfg.NyaaURL,
		"storageTier":      s.cfg.ActiveStorageTier(),
		"permanentStorage": s.cfg.HasPermanentStorage(),
	})
}

func (s *Server) handleBrowse(w http.ResponseWriter, r *http.Request) {
	s.serveBrowseOrSearch(w, r, "")
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	s.serveBrowseOrSearch(w, r, q)
}

func (s *Server) serveBrowseOrSearch(w http.ResponseWriter, r *http.Request, query string) {
	q := r.URL.Query()
	page := parsePositiveInt(q.Get("page"), 1)
	cat := nyaa.NormalizeCategory(q.Get("category"))
	sortKey := nyaa.NormalizeSort(q.Get("sort"))

	res, err := s.catalog.Browse(r.Context(), catalog.BrowseRequest{
		Query:    query,
		Category: cat,
		Sort:     sortKey,
		Page:     page,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetManga(w http.ResponseWriter, r *http.Request) {
	seriesID := r.PathValue("seriesId")
	detail, err := s.catalog.GetSeries(r.Context(), seriesID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleGetReleases(w http.ResponseWriter, r *http.Request) {
	seriesID := r.PathValue("seriesId")
	q := r.URL.Query()
	policy := q.Get("uncached")
	if strings.TrimSpace(policy) == "" {
		policy = s.cfg.DefaultUncachedPolicy
	}
	releases, err := s.catalog.GetReleases(r.Context(), seriesID, catalog.ReleasesOptions{
		UncachedPolicy: policy,
		Category:       q.Get("category"),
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
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, rc)
}

func (s *Server) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.APIToken == "" {
			next(w, r)
			return
		}
		token := extractToken(r)
		if len(token) == 0 || subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.APIToken)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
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
	writeJSON(w, status, map[string]string{"error": msg})
}

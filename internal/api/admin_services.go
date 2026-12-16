// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
)

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.getConfig().SettingsView())
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if err := decodeJSONBody(w, r, &patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	updated, err := s.rt.Update(r.Context(), patch)
	if err != nil {
		var patchErr *config.PatchError
		if errors.As(err, &patchErr) {
			writeError(w, http.StatusBadRequest, patchErr.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	adminLogger.InfoContext(r.Context(), "admin updated runtime settings",
		"nyaaUrl", updated.NyaaURL,
		"defaultUncachedPolicy", updated.DefaultUncachedPolicy,
		"defaultSort", updated.DefaultSort,
		"defaultCategory", updated.DefaultCategory,
		"storageLimitBytes", updated.StorageLimitBytes,
		"debridCacheLimitBytes", updated.DebridCacheLimitBytes,
		"debridEnabled", s.debrid != nil && s.debrid.Enabled(),
		"cacheBypass", updated.CacheBypass,
		"hideUncachedTorrents", updated.HideUncachedTorrents,
		"dedupReleases", updated.DedupReleases,
		"hideChapters", updated.HideChapters,
		"logLevel", updated.LogLevel,
		"logFormat", updated.LogFormat,
		"adminAuthEnabled", updated.AdminKey != "",
		"apiAuthEnabled", updated.APIToken != "",
	)
	writeJSON(w, http.StatusOK, updated.SettingsView())
}

func (s *Server) debridProviderName() string {
	if s.debrid == nil || !s.debrid.Enabled() {
		return ""
	}
	return s.debrid.ProviderName()
}

func (s *Server) debridProviderNames() []string {
	if s.debrid == nil || !s.debrid.Enabled() {
		return []string{}
	}
	names := s.debrid.ProviderNames()
	if names == nil {
		return []string{}
	}
	return names
}

type debridServiceView struct {
	debrid.ProviderMetadata
	Enabled           bool              `json:"enabled"`
	Configured        bool              `json:"configured"`
	Active            bool              `json:"active"`
	MaskedCredentials map[string]string `json:"maskedCredentials"`
}

func (s *Server) buildServiceViews(cfg config.Config) []debridServiceView {
	ordered := debrid.OrderedServices(cfg.DebridServices)
	views := make([]debridServiceView, 0, len(ordered))
	for _, svc := range ordered {
		spec, ok := debrid.GetProvider(svc.ID)
		if !ok {
			continue
		}
		masked := make(map[string]string, len(spec.Metadata.Fields))
		configured := true
		for _, field := range spec.Metadata.Fields {
			val := strings.TrimSpace(svc.Credentials[field.Key])
			if val == "" {
				if field.Required {
					configured = false
				}
				continue
			}
			if field.Secret {
				masked[field.Key] = maskSecret(val)
			} else {
				masked[field.Key] = val
			}
		}
		views = append(views, debridServiceView{
			ProviderMetadata:  spec.Metadata,
			Enabled:           svc.Enabled,
			Configured:        configured,
			Active:            configured && svc.Enabled,
			MaskedCredentials: masked,
		})
	}
	return views
}

func (s *Server) handleAdminListServices(w http.ResponseWriter, _ *http.Request) {
	cfg := s.getConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"services": s.buildServiceViews(cfg),
	})
}

func (s *Server) handleAdminUpdateService(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	spec, ok := debrid.GetProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown debrid provider")
		return
	}

	var body struct {
		Enabled     *bool             `json:"enabled,omitempty"`
		Credentials map[string]string `json:"credentials,omitempty"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	updatedCfg, err := s.rt.UpdateDebridServicesFunc(r.Context(), func(current []config.DebridServiceConfig) []config.DebridServiceConfig {
		services := debrid.OrderedServices(current)
		for i := range services {
			if services[i].ID != id {
				continue
			}
			services[i].Credentials = debrid.UpdateServiceCredentials(
				services[i].Credentials, body.Credentials, spec.Metadata.Fields, true,
			)
			if body.Enabled != nil {
				services[i].Enabled = *body.Enabled
			}
			break
		}
		return services
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin updated debrid service", "provider", id, "activeProviders", s.debridProviderNames())
	writeJSON(w, http.StatusOK, map[string]any{
		"services": s.buildServiceViews(updatedCfg),
	})
}

func (s *Server) handleAdminTestService(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	spec, ok := debrid.GetProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown debrid provider")
		return
	}

	var body struct {
		Credentials map[string]string `json:"credentials,omitempty"`
	}
	if r.Body != nil {
		if err := decodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid json body")
			return
		}
	}

	cfg := s.getConfig()
	baseCreds := map[string]string{}
	for _, svc := range debrid.OrderedServices(cfg.DebridServices) {
		if svc.ID == id {
			baseCreds = svc.Credentials
			break
		}
	}
	mergedCreds := debrid.UpdateServiceCredentials(baseCreds, body.Credentials, spec.Metadata.Fields, false)

	client := spec.Build(cfg, config.DebridServiceConfig{
		ID:          id,
		Enabled:     true,
		Credentials: mergedCreds,
	}, s.http)
	if client == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       false,
			"provider": id,
			"error":    "API credentials are required",
		})
		return
	}

	testCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	start := time.Now()
	_, err := client.ListUserTorrents(testCtx)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"provider":  id,
			"latencyMs": latencyMs,
			"error":     err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"provider":  id,
		"latencyMs": latencyMs,
	})
}

func (s *Server) handleAdminReorderServices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Order []string `json:"order"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	updatedCfg, err := s.rt.UpdateDebridServicesFunc(r.Context(), func(current []config.DebridServiceConfig) []config.DebridServiceConfig {
		return debrid.ReorderServices(debrid.OrderedServices(current), body.Order)
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin reordered debrid services", "activeProviders", s.debridProviderNames())
	writeJSON(w, http.StatusOK, map[string]any{
		"services": s.buildServiceViews(updatedCfg),
	})
}

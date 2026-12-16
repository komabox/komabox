// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
)

const (
	settingDebridServices = "debrid_services"
	settingSetupCompleted = "setup_completed"
)

// PatchError reports an invalid runtime settings patch value; callers map it to HTTP 400.
type PatchError struct {
	Message string
}

func (e *PatchError) Error() string { return e.Message }

// settingSpec describes one runtime setting: its SQLite key, dashboard JSON field, how a patch
// value is validated and persisted, how a persisted value is overlaid onto Config, and how the
// effective value is rendered for the dashboard.
type settingSpec struct {
	key   string
	field string
	// parse validates a patch value against the current effective config. It returns the value to
	// persist, or reset=true to delete the key so the bootstrap default applies again.
	parse func(raw json.RawMessage, cur Config) (value any, reset bool, err error)
	// apply overlays a persisted value onto c, silently skipping unusable values.
	apply func(c *Config, raw json.RawMessage)
	view  func(c Config) any
}

func invalidField(field string, detail string) error {
	msg := "invalid " + field
	if detail != "" {
		msg += ": " + detail
	}
	return &PatchError{Message: msg}
}

func decodeValue[T any](raw json.RawMessage) (T, bool) {
	var v T
	if len(raw) == 0 {
		return v, false
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, false
	}
	return v, true
}

// stringSpec builds an enum/text setting. An empty or whitespace-only patch value resets the key.
// norm canonicalizes the value; check (optional) rejects patch values only.
func stringSpec(key, field string, dst func(*Config) *string, norm func(string) string, check func(string, Config) error) settingSpec {
	return settingSpec{
		key:   key,
		field: field,
		parse: func(raw json.RawMessage, cur Config) (any, bool, error) {
			v, ok := decodeValue[string](raw)
			if !ok {
				return nil, false, invalidField(field, "")
			}
			if strings.TrimSpace(v) == "" {
				return nil, true, nil
			}
			v = norm(strings.TrimSpace(v))
			if v == "" {
				return nil, true, nil
			}
			if check != nil {
				if err := check(v, cur); err != nil {
					return nil, false, err
				}
			}
			return v, false, nil
		},
		apply: func(c *Config, raw json.RawMessage) {
			v, ok := decodeValue[string](raw)
			if !ok || strings.TrimSpace(v) == "" {
				return
			}
			if v = norm(strings.TrimSpace(v)); v != "" {
				*dst(c) = v
			}
		},
		view: func(c Config) any { return *dst(&c) },
	}
}

func boolSpec(key, field string, dst func(*Config) *bool) settingSpec {
	return settingSpec{
		key:   key,
		field: field,
		parse: func(raw json.RawMessage, _ Config) (any, bool, error) {
			v, ok := decodeValue[bool](raw)
			if !ok {
				return nil, false, invalidField(field, "must be a boolean")
			}
			return v, false, nil
		},
		apply: func(c *Config, raw json.RawMessage) {
			if v, ok := decodeValue[bool](raw); ok {
				*dst(c) = v
			}
		},
		view: func(c Config) any { return *dst(&c) },
	}
}

func int64Spec(key, field string, get func(Config) int64, set func(*Config, int64)) settingSpec {
	return settingSpec{
		key:   key,
		field: field,
		parse: func(raw json.RawMessage, _ Config) (any, bool, error) {
			v, ok := decodeValue[int64](raw)
			if !ok || v < 0 {
				return nil, false, invalidField(field, "must be a non-negative integer")
			}
			return v, false, nil
		},
		apply: func(c *Config, raw json.RawMessage) {
			if v, ok := decodeValue[int64](raw); ok && v >= 0 {
				set(c, v)
			}
		},
		view: func(c Config) any { return get(c) },
	}
}

func float64Spec(key, field string, dst func(*Config) *float64) settingSpec {
	return settingSpec{
		key:   key,
		field: field,
		parse: func(raw json.RawMessage, _ Config) (any, bool, error) {
			v, ok := decodeValue[float64](raw)
			if !ok || v < 0 {
				return nil, false, invalidField(field, "must be a non-negative number")
			}
			return v, false, nil
		},
		apply: func(c *Config, raw json.RawMessage) {
			if v, ok := decodeValue[float64](raw); ok && v >= 0 {
				*dst(c) = v
			}
		},
		view: func(c Config) any { return *dst(&c) },
	}
}

// settingSpecs is the single source of truth for runtime settings: patch validation, persisted
// overlay, and the dashboard view are all driven from it.
var settingSpecs = []settingSpec{
	stringSpec("nyaa_url", "nyaaUrl",
		func(c *Config) *string { return &c.NyaaURL },
		func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") },
		func(v string, cur Config) error {
			if err := nyaa.ValidateIndexerURL(v, cur.AllowPrivateIndexer); err != nil {
				return invalidField("nyaaUrl", err.Error())
			}
			return nil
		}),
	stringSpec("default_uncached_policy", "defaultUncachedPolicy",
		func(c *Config) *string { return &c.DefaultUncachedPolicy },
		NormalizeUncachedPolicy,
		func(v string, cur Config) error {
			if cur.P2PDisabled && v == UncachedPolicyP2P {
				return &PatchError{Message: "p2p policy cannot be selected when KOMABOX_P2P_DISABLED=true"}
			}
			return nil
		}),
	stringSpec("default_sort", "defaultSort",
		func(c *Config) *string { return &c.DefaultSort }, NormalizeSort, nil),
	stringSpec("default_category", "defaultCategory",
		func(c *Config) *string { return &c.DefaultCategory }, NormalizeCategory, nil),
	int64Spec("storage_limit_bytes", "storageLimitBytes",
		func(c Config) int64 { return c.StorageLimitBytes },
		func(c *Config, v int64) { c.StorageLimitBytes = v }),
	int64Spec("debrid_cache_limit_bytes", "debridCacheLimitBytes",
		func(c Config) int64 { return c.DebridCacheLimitBytes },
		func(c *Config, v int64) { c.DebridCacheLimitBytes = v }),
	float64Spec("p2p_seed_ratio", "p2pSeedRatio",
		func(c *Config) *float64 { return &c.P2PSeedRatio }),
	{
		key:   "p2p_seed_max_duration_sec",
		field: "p2pSeedMaxDurationSec",
		parse: func(raw json.RawMessage, _ Config) (any, bool, error) {
			v, ok := decodeValue[int64](raw)
			if !ok || v < 0 || v > maxDurationSeconds {
				return nil, false, invalidField("p2pSeedMaxDurationSec", "must be a non-negative integer within duration bounds")
			}
			return v, false, nil
		},
		apply: func(c *Config, raw json.RawMessage) {
			if v, ok := decodeValue[int64](raw); ok && v >= 0 {
				c.P2PSeedMaxDuration = secondsToDuration(v)
			}
		},
		view: func(c Config) any { return int64(c.P2PSeedMaxDuration / time.Second) },
	},
	int64Spec("p2p_max_upload_bps", "p2pMaxUploadBps",
		func(c Config) int64 { return c.P2PMaxUploadBps },
		func(c *Config, v int64) { c.P2PMaxUploadBps = v }),
	int64Spec("p2p_max_download_bps", "p2pMaxDownloadBps",
		func(c Config) int64 { return c.P2PMaxDownloadBps },
		func(c *Config, v int64) { c.P2PMaxDownloadBps = v }),
	boolSpec("cache_bypass", "cacheBypass", func(c *Config) *bool { return &c.CacheBypass }),
	boolSpec("hide_uncached_torrents", "hideUncachedTorrents", func(c *Config) *bool { return &c.HideUncachedTorrents }),
	boolSpec("dedup_releases", "dedupReleases", func(c *Config) *bool { return &c.DedupReleases }),
	boolSpec("hide_chapters", "hideChapters", func(c *Config) *bool { return &c.HideChapters }),
	stringSpec("series_admin_mode", "seriesAdminMode",
		func(c *Config) *string { return &c.SeriesAdminMode }, NormalizeSeriesAdminMode, nil),
	boolSpec(settingSetupCompleted, "setupCompleted", func(c *Config) *bool { return &c.SetupCompleted }),
	boolSpec("delete_uncached_probe", "deleteUncachedProbe", func(c *Config) *bool { return &c.DeleteUncachedProbe }),
	stringSpec("log_level", "logLevel",
		func(c *Config) *string { return &c.LogLevel }, logging.NormalizeLevel, nil),
	stringSpec("log_format", "logFormat",
		func(c *Config) *string { return &c.LogFormat }, logging.NormalizeFormat, nil),
}

// overlaySettings applies persisted SQLite settings on top of the bootstrap-derived base config.
func overlaySettings(base Config, settings map[string]json.RawMessage) Config {
	c := base
	c.DebridServices = cloneDebridServices(base.DebridServices)
	for _, sp := range settingSpecs {
		if raw, ok := settings[sp.key]; ok && len(raw) > 0 {
			sp.apply(&c, raw)
		}
	}
	if raw, ok := settings[settingDebridServices]; ok {
		if v, ok := decodeValue[[]DebridServiceConfig](raw); ok {
			c.DebridServices = NormalizeDebridServices(v)
		}
	}
	if _, ok := decodeValue[bool](settings[settingSetupCompleted]); !ok && c.NyaaURL != "" {
		// Existing installations with a configured indexer URL are treated as already set up.
		c.SetupCompleted = true
	}
	return c
}

// parsePatch validates a dashboard settings patch (JSON field name -> raw value) against the
// current config. A JSON null resets that setting to its bootstrap default. Unknown fields are ignored.
func parsePatch(patch map[string]json.RawMessage, cur Config) (set map[string]any, del []string, err error) {
	set = make(map[string]any)
	for _, sp := range settingSpecs {
		raw, ok := patch[sp.field]
		if !ok {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			del = append(del, sp.key)
			continue
		}
		value, reset, perr := sp.parse(raw, cur)
		if perr != nil {
			return nil, nil, perr
		}
		if reset {
			del = append(del, sp.key)
			continue
		}
		set[sp.key] = value
	}
	return set, del, nil
}

// SettingsView renders the effective runtime settings plus read-only bootstrap facts for the dashboard.
func (c Config) SettingsView() map[string]any {
	out := make(map[string]any, len(settingSpecs)+5)
	for _, sp := range settingSpecs {
		out[sp.field] = sp.view(c)
	}
	// Policy is clamped away from p2p when P2P is disabled at bootstrap.
	out["defaultUncachedPolicy"] = c.EffectiveUncachedPolicy()
	out["p2pDisabled"] = c.P2PDisabled
	out["hasAdminKey"] = c.AdminKey != ""
	out["hasApiToken"] = c.APIToken != ""
	out["logSensitiveInfo"] = c.LogSensitiveInfo
	out["logViewerMaxMb"] = c.LogViewerMaxMB
	return out
}

// NormalizeDebridServices lowercases and de-duplicates provider IDs, drops blank IDs, and trims credentials.
func NormalizeDebridServices(in []DebridServiceConfig) []DebridServiceConfig {
	out := make([]DebridServiceConfig, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, svc := range in {
		id := strings.ToLower(strings.TrimSpace(svc.ID))
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		creds := make(map[string]string, len(svc.Credentials))
		for k, v := range svc.Credentials {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				creds[k] = trimmed
			}
		}
		out = append(out, DebridServiceConfig{ID: id, Enabled: svc.Enabled, Credentials: creds})
	}
	return out
}

func cloneDebridServices(in []DebridServiceConfig) []DebridServiceConfig {
	if in == nil {
		return nil
	}
	out := make([]DebridServiceConfig, len(in))
	for i, svc := range in {
		out[i] = DebridServiceConfig{ID: svc.ID, Enabled: svc.Enabled}
		if svc.Credentials != nil {
			out[i].Credentials = make(map[string]string, len(svc.Credentials))
			for k, v := range svc.Credentials {
				out[i].Credentials[k] = v
			}
		}
	}
	return out
}

var errNilStore = errors.New("config: settings store is required")

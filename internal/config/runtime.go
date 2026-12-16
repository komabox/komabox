// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
)

// SettingsStore persists runtime settings; *store.Store satisfies it.
type SettingsStore interface {
	GetAllSettings(ctx context.Context) (map[string]json.RawMessage, error)
	SetSettings(ctx context.Context, set map[string]any, del []string) error
}

// Runtime owns the effective Config: the immutable bootstrap/env base plus runtime settings
// persisted in SQLite. It is the only writer of settings and notifies subscribers after every change.
type Runtime struct {
	store SettingsStore
	base  Config

	updMu sync.Mutex // serializes updates and subscriber callbacks

	mu   sync.RWMutex
	cur  Config
	subs []func(old, cur Config)
}

// NewRuntime loads persisted settings from st on top of base (the env-derived Config from Load),
// migrating legacy setting keys to their current form first.
func NewRuntime(ctx context.Context, base Config, st SettingsStore) (*Runtime, error) {
	if st == nil {
		return nil, errNilStore
	}
	r := &Runtime{store: st, base: base}
	settings, err := st.GetAllSettings(ctx)
	if err != nil {
		return nil, err
	}
	set, del := legacyMigration(base, settings)
	if len(set) > 0 || len(del) > 0 {
		if err := st.SetSettings(ctx, set, del); err != nil {
			return nil, err
		}
		if settings, err = st.GetAllSettings(ctx); err != nil {
			return nil, err
		}
	}
	r.cur = overlaySettings(base, settings)
	return r, nil
}

// Current returns the effective configuration snapshot with isolated DebridServices storage.
func (r *Runtime) Current() Config {
	r.mu.RLock()
	cur := r.cur
	cur.DebridServices = cloneDebridServices(r.cur.DebridServices)
	r.mu.RUnlock()
	return cur
}

// Subscribe registers fn to run synchronously, in registration order, after each successful
// update. fn must not call Update or UpdateDebridServices.
func (r *Runtime) Subscribe(fn func(old, cur Config)) {
	r.mu.Lock()
	r.subs = append(r.subs, fn)
	r.mu.Unlock()
}

// Update validates and atomically persists a dashboard settings patch (JSON field name -> raw
// value; null resets a setting), then publishes the new effective config. An invalid patch
// returns a *PatchError and persists nothing.
func (r *Runtime) Update(ctx context.Context, patch map[string]json.RawMessage) (Config, error) {
	r.updMu.Lock()
	defer r.updMu.Unlock()

	set, del, err := parsePatch(patch, r.Current())
	if err != nil {
		return r.Current(), err
	}
	return r.commit(ctx, set, del)
}

// UpdateDebridServices persists the ordered debrid provider configuration and publishes the new effective config.
func (r *Runtime) UpdateDebridServices(ctx context.Context, services []DebridServiceConfig) (Config, error) {
	r.updMu.Lock()
	defer r.updMu.Unlock()
	return r.commit(ctx, map[string]any{settingDebridServices: NormalizeDebridServices(services)}, nil)
}

// UpdateDebridServicesFunc atomically transforms the current debrid service list under the
// runtime update lock, persists the normalized result, and publishes the new effective config.
func (r *Runtime) UpdateDebridServicesFunc(
	ctx context.Context,
	fn func(current []DebridServiceConfig) []DebridServiceConfig,
) (Config, error) {
	r.updMu.Lock()
	defer r.updMu.Unlock()
	current := r.Current().DebridServices
	next := NormalizeDebridServices(fn(current))
	return r.commit(ctx, map[string]any{settingDebridServices: next}, nil)
}

// commit must be called with updMu held.
func (r *Runtime) commit(ctx context.Context, set map[string]any, del []string) (Config, error) {
	if len(set) == 0 && len(del) == 0 {
		return r.Current(), nil
	}
	if err := r.store.SetSettings(ctx, set, del); err != nil {
		return r.Current(), err
	}
	// SetSettings has committed; read back without inheriting caller cancellation so SQLite
	// and in-memory state cannot diverge on a racing request abort.
	settings, err := r.store.GetAllSettings(context.WithoutCancel(ctx))
	if err != nil {
		return r.Current(), err
	}
	next := overlaySettings(r.base, settings)

	r.mu.Lock()
	old := r.cur
	old.DebridServices = cloneDebridServices(r.cur.DebridServices)
	r.cur = next
	subs := append([]func(old, cur Config){}, r.subs...)
	r.mu.Unlock()

	for _, fn := range subs {
		snap := next
		snap.DebridServices = cloneDebridServices(next.DebridServices)
		fn(old, snap)
	}
	ret := next
	ret.DebridServices = cloneDebridServices(next.DebridServices)
	return ret, nil
}

// legacyMigration rewrites pre-Runtime setting keys: torbox_api_key/torbox_enabled become a
// debrid_services entry (only when that row does not exist yet), and dedup_volumes becomes dedup_releases.
func legacyMigration(base Config, settings map[string]json.RawMessage) (set map[string]any, del []string) {
	set = make(map[string]any)

	legacyKey, hasKey := decodeValue[string](settings["torbox_api_key"])
	legacyEnabled, hasEnabled := decodeValue[bool](settings["torbox_enabled"])
	_, hasServices := settings[settingDebridServices]
	if !hasServices && (hasKey || hasEnabled) {
		services := cloneDebridServices(base.DebridServices)
		torBoxIdx := -1
		for i, svc := range services {
			if strings.EqualFold(svc.ID, "torbox") {
				torBoxIdx = i
				break
			}
		}
		trimmedKey := strings.TrimSpace(legacyKey)
		if torBoxIdx >= 0 {
			if services[torBoxIdx].Credentials == nil {
				services[torBoxIdx].Credentials = map[string]string{}
			}
			if hasKey {
				if trimmedKey != "" {
					services[torBoxIdx].Credentials["apiKey"] = trimmedKey
				} else {
					delete(services[torBoxIdx].Credentials, "apiKey")
				}
			}
			if hasEnabled {
				services[torBoxIdx].Enabled = legacyEnabled
			}
			set[settingDebridServices] = services
		} else {
			enabled := !hasEnabled || legacyEnabled
			creds := map[string]string{}
			if trimmedKey != "" {
				creds["apiKey"] = trimmedKey
			}
			if len(creds) > 0 || !enabled {
				services = append(services, DebridServiceConfig{ID: "torbox", Enabled: enabled, Credentials: creds})
				set[settingDebridServices] = services
			}
		}
	}
	for _, key := range []string{"torbox_api_key", "torbox_enabled"} {
		if _, ok := settings[key]; ok {
			del = append(del, key)
		}
	}

	if raw, ok := settings["dedup_volumes"]; ok {
		if _, has := settings["dedup_releases"]; !has {
			if v, ok := decodeValue[bool](raw); ok {
				set["dedup_releases"] = v
			}
		}
		del = append(del, "dedup_volumes")
	}
	return set, del
}

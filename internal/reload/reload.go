// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package reload wires runtime-reloadable subsystems to config.Runtime change notifications.
package reload

import (
	"context"
	"net/http"
	"reflect"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/stream"
	"github.com/komabox/komabox/internal/transfer"
)

// Targets are the live subsystems that react to runtime settings changes.
type Targets struct {
	Context  context.Context
	Logs     *logging.Manager
	Nyaa     *nyaa.Client
	Debrid   *debrid.Manager
	Transfer *transfer.Manager
	Storage  *storage.Manager
	Stream   *stream.Engine
	HTTP     *http.Client
}

// Subscribe wires every non-nil subsystem in t to rt so a settings or debrid-service change from
// any admin handler fans out identically.
func Subscribe(rt *config.Runtime, t Targets) {
	logger := logging.Module("server")

	if t.Logs != nil {
		rt.Subscribe(func(_, cur config.Config) {
			t.Logs.SetLevel(cur.LogLevel)
			t.Logs.SetFormat(cur.LogFormat)
			t.Logs.RegisterSecrets(cur.SensitiveSecrets()...)
		})
	}
	if t.Nyaa != nil {
		rt.Subscribe(func(old, cur config.Config) {
			if old.NyaaURL != cur.NyaaURL {
				t.Nyaa.SetBaseURL(cur.NyaaURL)
			}
		})
	}
	if t.Debrid != nil {
		rt.Subscribe(func(old, cur config.Config) {
			if !reflect.DeepEqual(old.DebridServices, cur.DebridServices) {
				t.Debrid.SetClients(debrid.BuildClients(cur, t.HTTP))
			}
		})
	}
	if t.Transfer != nil {
		rt.Subscribe(func(_, cur config.Config) { t.Transfer.UpdateConfig(cur) })
	} else if t.Storage != nil {
		rt.Subscribe(func(_, cur config.Config) { t.Storage.UpdateConfig(cur) })
	}
	if t.Stream != nil {
		rt.Subscribe(func(_, cur config.Config) { t.Stream.UpdateConfig(cur) })
	}
	rt.Subscribe(func(old, cur config.Config) {
		storageChanged := t.Storage != nil && cur.StorageLimitBytes > 0 && old.StorageLimitBytes != cur.StorageLimitBytes
		debridCacheChanged := t.Stream != nil && cur.DebridCacheLimitBytes > 0 && old.DebridCacheLimitBytes != cur.DebridCacheLimitBytes
		if !storageChanged && !debridCacheChanged {
			return
		}
		bg := t.Context
		if bg == nil {
			bg = context.Background()
		}
		go func() {
			if storageChanged {
				if err := t.Storage.EnforceStorageLimit(bg); err != nil {
					logger.WarnContext(bg, "failed to enforce storage limit after settings update", "err", err)
				}
			}
			if debridCacheChanged {
				if err := t.Stream.EnforceDebridCacheLimit(bg); err != nil {
					logger.WarnContext(bg, "failed to enforce debrid cache limit after settings update", "err", err)
				}
			}
		}()
	})
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"net/http"
	"strings"

	"github.com/komabox/komabox/internal/config"
)

// CredentialField describes one configuration input for a debrid provider.
type CredentialField struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
	Secret      bool   `json:"secret"`
	Required    bool   `json:"required"`
}

// ProviderMetadata describes a registered debrid provider for Admin UI rendering and capability checks.
type ProviderMetadata struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Description        string            `json:"description"`
	LogoURL            string            `json:"logoUrl,omitempty"`
	KeyURL             string            `json:"keyUrl,omitempty"`
	SupportsCacheCheck bool              `json:"supportsCacheCheck"`
	Untested           bool              `json:"untested,omitempty"`
	Fields             []CredentialField `json:"fields"`
}

// ProviderFactory constructs a DebridClient from runtime config and saved provider credentials.
type ProviderFactory func(cfg config.Config, svc config.DebridServiceConfig, httpClient *http.Client) DebridClient

// ProviderSpec binds provider metadata to its client factory.
type ProviderSpec struct {
	Metadata ProviderMetadata
	Build    ProviderFactory
}

var registeredProviders = []ProviderSpec{
	{
		Metadata: ProviderMetadata{
			ID:                 "torbox",
			Name:               "TorBox",
			Description:        "Cloud torrent caching and direct CDN streaming via the TorBox v1 API.",
			LogoURL:            "https://torbox.app/assets/logo-bb7a9579.svg",
			KeyURL:             "https://torbox.app/settings",
			SupportsCacheCheck: true,
			Fields: []CredentialField{
				{
					Key:         "apiKey",
					Label:       "API Key",
					Placeholder: "Paste your TorBox API Key",
					Secret:      true,
					Required:    true,
				},
			},
		},
		Build: func(cfg config.Config, svc config.DebridServiceConfig, httpClient *http.Client) DebridClient {
			if !svc.Enabled {
				return nil
			}
			apiKey := strings.TrimSpace(svc.Credentials["apiKey"])
			if apiKey == "" {
				return nil
			}
			return NewTorBoxClient(cfg.TorBoxURL, apiKey, cfg.UserAgent, httpClient)
		},
	},
	{
		Metadata: ProviderMetadata{
			ID:                 "premiumize",
			Name:               "Premiumize",
			Description:        "Cloud torrent caching and instant direct download links via the Premiumize.me API.",
			LogoURL:            "https://www.premiumize.me/icon_normal.svg",
			KeyURL:             "https://www.premiumize.me/account",
			SupportsCacheCheck: true,
			Untested:           true,
			Fields: []CredentialField{
				{
					Key:         "apiKey",
					Label:       "API Key",
					Placeholder: "Paste your Premiumize API Key",
					Secret:      true,
					Required:    true,
				},
			},
		},
		Build: func(cfg config.Config, svc config.DebridServiceConfig, httpClient *http.Client) DebridClient {
			if !svc.Enabled {
				return nil
			}
			apiKey := strings.TrimSpace(svc.Credentials["apiKey"])
			if apiKey == "" {
				return nil
			}
			return NewPremiumizeClient("", apiKey, cfg.UserAgent, httpClient)
		},
	},
	{
		Metadata: ProviderMetadata{
			ID:                 "realdebrid",
			Name:               "Real-Debrid",
			Description:        "High-speed cloud torrent caching via the Real-Debrid REST API.",
			LogoURL:            "https://fcdn.real-debrid.com/0840/favicons/favicon-96x96.png",
			KeyURL:             "https://real-debrid.com/apitoken",
			SupportsCacheCheck: false,
			Untested:           true,
			Fields: []CredentialField{
				{
					Key:         "apiKey",
					Label:       "API Token",
					Placeholder: "Paste your Real-Debrid API Token",
					Secret:      true,
					Required:    true,
				},
			},
		},
		Build: func(cfg config.Config, svc config.DebridServiceConfig, httpClient *http.Client) DebridClient {
			if !svc.Enabled {
				return nil
			}
			apiKey := strings.TrimSpace(svc.Credentials["apiKey"])
			if apiKey == "" {
				return nil
			}
			return NewRealDebridClient("", apiKey, cfg.UserAgent, httpClient)
		},
	},
	{
		Metadata: ProviderMetadata{
			ID:                 "alldebrid",
			Name:               "AllDebrid",
			Description:        "Cloud torrent caching and link unlocking via the AllDebrid v4/v4.1 API.",
			LogoURL:            "https://cdn.alldebrid.com/lib/images/default/logo_alldebrid.png",
			KeyURL:             "https://alldebrid.com/apikeys",
			SupportsCacheCheck: false,
			Untested:           true,
			Fields: []CredentialField{
				{
					Key:         "apiKey",
					Label:       "API Key",
					Placeholder: "Paste your AllDebrid API Key",
					Secret:      true,
					Required:    true,
				},
			},
		},
		Build: func(cfg config.Config, svc config.DebridServiceConfig, httpClient *http.Client) DebridClient {
			if !svc.Enabled {
				return nil
			}
			apiKey := strings.TrimSpace(svc.Credentials["apiKey"])
			if apiKey == "" {
				return nil
			}
			return NewAllDebridClient("", apiKey, cfg.UserAgent, httpClient)
		},
	},
	{
		Metadata: ProviderMetadata{
			ID:                 "debridlink",
			Name:               "Debrid-Link",
			Description:        "Cloud seedbox torrent caching and streaming via the Debrid-Link v2 API.",
			LogoURL:            "https://debrid-link.com/favicon.ico",
			KeyURL:             "https://debrid-link.com/webapp/apikey",
			SupportsCacheCheck: false,
			Untested:           true,
			Fields: []CredentialField{
				{
					Key:         "apiKey",
					Label:       "API Key",
					Placeholder: "Paste your Debrid-Link API Key",
					Secret:      true,
					Required:    true,
				},
			},
		},
		Build: func(cfg config.Config, svc config.DebridServiceConfig, httpClient *http.Client) DebridClient {
			if !svc.Enabled {
				return nil
			}
			apiKey := strings.TrimSpace(svc.Credentials["apiKey"])
			if apiKey == "" {
				return nil
			}
			return NewDebridLinkClient("", apiKey, cfg.UserAgent, httpClient)
		},
	},
}

// ListProviders returns metadata for all registered debrid providers in default order.
func ListProviders() []ProviderMetadata {
	out := make([]ProviderMetadata, 0, len(registeredProviders))
	for _, spec := range registeredProviders {
		out = append(out, spec.Metadata)
	}
	return out
}

// GetProvider looks up a registered provider spec by ID (case-insensitive).
func GetProvider(id string) (ProviderSpec, bool) {
	target := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range registeredProviders {
		if spec.Metadata.ID == target {
			return spec, true
		}
	}
	return ProviderSpec{}, false
}

// BuildClients instantiates all enabled, configured DebridClients in configured priority order.
func BuildClients(cfg config.Config, httpClient *http.Client) []DebridClient {
	var clients []DebridClient
	seen := make(map[string]struct{})

	for _, svc := range cfg.DebridServices {
		id := strings.ToLower(strings.TrimSpace(svc.ID))
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		spec, ok := GetProvider(id)
		if !ok {
			continue
		}
		seen[id] = struct{}{}
		if cl := spec.Build(cfg, svc, httpClient); cl != nil && cl.Enabled() {
			clients = append(clients, cl)
		}
	}

	// Legacy fallback if TorBoxAPIKey was set directly on Config without DebridServices populated.
	if _, ok := seen["torbox"]; !ok {
		if apiKey := cfg.ActiveTorBoxAPIKey(); apiKey != "" {
			if cl := NewTorBoxClient(cfg.TorBoxURL, apiKey, cfg.UserAgent, httpClient); cl != nil && cl.Enabled() {
				clients = append(clients, cl)
			}
		}
	}

	return clients
}

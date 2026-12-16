// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"reflect"
	"testing"

	"github.com/komabox/komabox/internal/config"
)

func TestOrderedServicesFiltersNormalizesAndAppendsDefaults(t *testing.T) {
	got := OrderedServices([]config.DebridServiceConfig{
		{ID: "unknown", Enabled: true, Credentials: map[string]string{"apiKey": "skip"}},
		{ID: "  TorBox ", Enabled: true, Credentials: map[string]string{"apiKey": "  tb-key  ", "ignored": " "}},
		{ID: "TORBOX", Enabled: false, Credentials: map[string]string{"apiKey": "dup"}},
		{ID: "realdebrid", Enabled: true, Credentials: map[string]string{"apiKey": " rd-key "}},
	})
	if len(got) != len(ListProviders()) {
		t.Fatalf("expected all registered providers, got %+v", got)
	}
	if got[0].ID != "torbox" || !got[0].Enabled || got[0].Credentials["apiKey"] != "tb-key" {
		t.Fatalf("unexpected torbox entry: %+v", got[0])
	}
	if len(got[0].Credentials) != 1 {
		t.Fatalf("expected blank credentials to be dropped: %+v", got[0].Credentials)
	}
	if got[1].ID != "realdebrid" || !got[1].Enabled || got[1].Credentials["apiKey"] != "rd-key" {
		t.Fatalf("unexpected realdebrid entry: %+v", got[1])
	}
	seen := make(map[string]bool, len(got))
	for _, svc := range got {
		if seen[svc.ID] {
			t.Fatalf("duplicate ordered service %q", svc.ID)
		}
		seen[svc.ID] = true
	}
	if got[2].ID != "premiumize" || got[2].Enabled {
		t.Fatalf("expected unconfigured premiumize default, got %+v", got[2])
	}
}

func TestUpdateServiceCredentialsHonorsFieldAllowlistAndBlankMode(t *testing.T) {
	fields := []CredentialField{{Key: "apiKey", Required: true}, {Key: "secondary"}}
	base := map[string]string{"apiKey": "old", "secondary": "keep"}
	updates := map[string]string{"apiKey": "  ", "secondary": " new ", "bogus": "ignored"}

	keepBlank := UpdateServiceCredentials(base, updates, fields, false)
	if keepBlank["apiKey"] != "old" || keepBlank["secondary"] != "new" {
		t.Fatalf("unexpected keep-blank result: %+v", keepBlank)
	}
	if _, exists := keepBlank["bogus"]; exists {
		t.Fatalf("unknown field must be ignored: %+v", keepBlank)
	}

	deleteBlank := UpdateServiceCredentials(base, updates, fields, true)
	if _, exists := deleteBlank["apiKey"]; exists {
		t.Fatalf("blank update should delete credential: %+v", deleteBlank)
	}
	if deleteBlank["secondary"] != "new" {
		t.Fatalf("expected trimmed secondary update: %+v", deleteBlank)
	}
}

func TestReorderServicesPreservesRemainingEntries(t *testing.T) {
	services := []config.DebridServiceConfig{{ID: "alldebrid"}, {ID: "torbox"}, {ID: "realdebrid"}}
	got := ReorderServices(services, []string{" REALDEBRID ", "unknown", "alldebrid", "realdebrid"})
	want := []config.DebridServiceConfig{{ID: "realdebrid"}, {ID: "alldebrid"}, {ID: "torbox"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReorderServices = %+v, want %+v", got, want)
	}
}

func TestRegisteredProviderOrderMatchesConfigEnvProviders(t *testing.T) {
	var got []string
	for _, provider := range ListProviders() {
		got = append(got, provider.ID)
	}
	if want := config.DefaultDebridProviderOrder(); !reflect.DeepEqual(got, want) {
		t.Fatalf("provider registry order %v does not match config env order %v", got, want)
	}
}

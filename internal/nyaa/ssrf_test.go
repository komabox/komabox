// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestValidateIndexerURL(t *testing.T) {
	blocked := []string{
		"http://localhost:8080",
		"http://sub.localhost/feed",
		"http://printer.local",
		"http://127.0.0.1:4511",
		"http://[::1]:4511",
		"http://10.0.0.1",
		"http://172.16.0.1",
		"http://192.168.1.10",
		"http://169.254.169.254/latest/meta-data/",
		"http://100.64.0.1",
		"http://[fe80::1]/",
		"http://[fc00::1]/",
		"http://[::ffff:127.0.0.1]/",
		"ftp://mirror.example.test",
		"javascript:alert(1)",
	}
	for _, raw := range blocked {
		if err := ValidateIndexerURL(raw, false); err == nil {
			t.Fatalf("expected ValidateIndexerURL(%q, false) to fail", raw)
		}
	}

	allowed := []string{
		"https://mirror.example.test",
		"http://mirror.example.test:8080/path",
		"https://93.184.216.34",
	}
	for _, raw := range allowed {
		if err := ValidateIndexerURL(raw, false); err != nil {
			t.Fatalf("expected ValidateIndexerURL(%q, false) to succeed, got %v", raw, err)
		}
	}

	// Private addresses are allowed when explicitly opted in, while non-HTTP schemes stay rejected.
	if err := ValidateIndexerURL("http://127.0.0.1:8080", true); err != nil {
		t.Fatalf("expected private URL allowed when allowPrivate=true, got %v", err)
	}
	if err := ValidateIndexerURL("file:///etc/passwd", true); err == nil {
		t.Fatalf("expected file:// scheme to remain rejected even when allowPrivate=true")
	}
}

func TestIsPrivateOrSpecialIP(t *testing.T) {
	cases := []struct {
		ip      string
		private bool
	}{
		{"127.0.0.1", true},
		{"10.1.2.3", true},
		{"172.16.5.4", true},
		{"192.168.0.1", true},
		{"169.254.169.254", true},
		{"100.64.0.5", true},
		{"0.0.0.0", true},
		{"::1", true},
		{"fc00::1", true},
		{"fe80::1", true},
		{"::ffff:127.0.0.1", true},
		{"93.184.216.34", false},
		{"2606:2800:220:1:248:1893:25c8:1946", false},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if got := isPrivateOrSpecialIP(ip); got != tc.private {
			t.Fatalf("isPrivateOrSpecialIP(%s) = %v, want %v", tc.ip, got, tc.private)
		}
	}
}

func TestNewSafeHTTPClientBlocksRedirectToPrivateHost(t *testing.T) {
	base := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"http://127.0.0.1:9000/secret"}},
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}),
	}
	safe := NewSafeHTTPClient(base, false)
	if _, err := safe.Get("https://mirror.example.test/start"); err == nil {
		t.Fatalf("expected redirect to loopback to be blocked")
	}
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package logging

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

const redactedPlaceholder = "[REDACTED]"

var (
	// Matches Bearer / Basic authorization headers inside arbitrary log strings.
	authHeaderRe = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9\-._~+/=]{4,}`)
	// Matches sensitive URL query parameter values.
	querySecretRe = regexp.MustCompile(`(?i)([?&](?:token|api_?key|access_?token|admin_?key|secret|passkey|password|auth|key)=)([^&\s"'\]]+)`)
)

// sensitiveKeySubstrings matches normalized (lowercase alphanumeric) attribute keys that carry secrets.
var sensitiveKeySubstrings = []string{
	"apikey",
	"accesstoken",
	"refreshtoken",
	"adminkey",
	"apitoken",
	"authorization",
	"password",
	"passwd",
	"passkey",
	"privatekey",
	"secret",
	"cookie",
	"credential",
	"bearer",
}

// Redactor scrubs sensitive credentials, tokens, and keys from log messages and attributes.
type Redactor struct {
	mu            sync.RWMutex
	sensitiveInfo bool
	secrets       []string
}

// NewRedactor creates a Redactor. When sensitiveInfo is true, redaction is bypassed.
func NewRedactor(sensitiveInfo bool, secrets ...string) *Redactor {
	r := &Redactor{sensitiveInfo: sensitiveInfo}
	r.SetSecrets(secrets...)
	return r
}

// SetSecrets replaces the dynamic list of known runtime secrets to scrub from all output.
func (r *Redactor) SetSecrets(secrets ...string) {
	seen := make(map[string]struct{}, len(secrets))
	clean := make([]string, 0, len(secrets))
	for _, s := range secrets {
		s = strings.TrimSpace(s)
		if len(s) < 4 {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		clean = append(clean, s)
	}
	// Replace longest secrets first so shorter substrings do not partially corrupt longer ones.
	sort.Slice(clean, func(i, j int) bool {
		if len(clean[i]) != len(clean[j]) {
			return len(clean[i]) > len(clean[j])
		}
		return clean[i] < clean[j]
	})
	r.mu.Lock()
	r.secrets = clean
	r.mu.Unlock()
}

// SensitiveInfo reports whether sensitive logging bypass is enabled.
func (r *Redactor) SensitiveInfo() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sensitiveInfo
}

// IsSensitiveKey reports whether an attribute key represents a secret value.
// Boolean status flags (e.g. hasApiToken, apiAuthEnabled) and pre-masked fields are excluded.
func IsSensitiveKey(key string) bool {
	norm := normalizeKey(key)
	if norm == "" {
		return false
	}
	if strings.HasPrefix(norm, "has") ||
		strings.HasSuffix(norm, "enabled") ||
		strings.HasSuffix(norm, "masked") ||
		strings.HasSuffix(norm, "count") {
		return false
	}
	if norm == "token" || norm == "auth" {
		return true
	}
	// Preserve Komabox release tokens (base64url torrent/file identifiers, not auth credentials).
	if norm == "releasetoken" {
		return false
	}
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(norm, sub) {
			return true
		}
	}
	return false
}

// RedactString scrubs registered secrets, Authorization headers, and sensitive query parameters.
func (r *Redactor) RedactString(s string) string {
	if s == "" || r == nil {
		return s
	}
	r.mu.RLock()
	bypass := r.sensitiveInfo
	secrets := r.secrets
	r.mu.RUnlock()
	if bypass {
		return s
	}

	out := s
	for _, sec := range secrets {
		if strings.Contains(out, sec) {
			out = strings.ReplaceAll(out, sec, redactedPlaceholder)
		}
	}
	if strings.Contains(out, " ") && (strings.Contains(strings.ToLower(out), "bearer ") || strings.Contains(strings.ToLower(out), "basic ")) {
		out = authHeaderRe.ReplaceAllString(out, "$1 "+redactedPlaceholder)
	}
	if strings.Contains(out, "=") && (strings.Contains(out, "?") || strings.Contains(out, "&")) {
		out = querySecretRe.ReplaceAllString(out, "$1"+redactedPlaceholder)
	}
	return out
}

// RedactValue redacts an attribute value based on its key and content.
func (r *Redactor) RedactValue(key string, val any) any {
	if r == nil || val == nil {
		return val
	}
	if r.SensitiveInfo() {
		return val
	}
	if IsSensitiveKey(key) {
		switch v := val.(type) {
		case bool, int, int64, uint64, float64:
			return v
		default:
			if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
				return ""
			}
			return redactedPlaceholder
		}
	}
	switch v := val.(type) {
	case string:
		return r.RedactString(v)
	case error:
		return r.RedactString(v.Error())
	case fmt.Stringer:
		return r.RedactString(v.String())
	case map[string]any:
		out := make(map[string]any, len(v))
		for mk, mv := range v {
			out[mk] = r.RedactValue(mk, mv)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(v))
		for mk, mv := range v {
			if IsSensitiveKey(mk) {
				if strings.TrimSpace(mv) == "" {
					out[mk] = ""
				} else {
					out[mk] = redactedPlaceholder
				}
			} else {
				out[mk] = r.RedactString(mv)
			}
		}
		return out
	case []string:
		out := make([]string, len(v))
		for i, item := range v {
			out[i] = r.RedactString(item)
		}
		return out
	default:
		return val
	}
}

func normalizeKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for i := 0; i < len(key); i++ {
		c := key[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + ('a' - 'A'))
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9'):
			b.WriteByte(c)
		}
	}
	return b.String()
}

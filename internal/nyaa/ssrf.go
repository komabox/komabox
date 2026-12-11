// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/komabox/komabox/internal/logging"
)

var (
	_, cgnatCIDR, _       = net.ParseCIDR("100.64.0.0/10")
	_, thisNetworkCIDR, _ = net.ParseCIDR("0.0.0.0/8")
)

// ValidateIndexerURL ensures rawURL uses http(s) with a non-empty host, and when allowPrivate
// is false, rejects loopback, private, link-local, and special-use IP/hostname targets.
func ValidateIndexerURL(rawURL string, allowPrivate bool) error {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return errors.New("enter a valid http:// or https:// URL")
	}
	if allowPrivate {
		return nil
	}
	host := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	if host == "" {
		return errors.New("enter a valid http:// or https:// URL")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return errors.New("private or loopback indexer hosts are blocked (set KOMABOX_ALLOW_PRIVATE_INDEXER=true to allow)")
	}
	if ip := net.ParseIP(host); ip != nil && isPrivateOrSpecialIP(ip) {
		return errors.New("private or loopback indexer IPs are blocked (set KOMABOX_ALLOW_PRIVATE_INDEXER=true to allow)")
	}
	return nil
}

// NewSafeHTTPClient returns an http.Client that blocks connections and redirects to private,
// loopback, link-local, or metadata IP addresses unless allowPrivate is true.
func NewSafeHTTPClient(base *http.Client, allowPrivate bool) *http.Client {
	if base == nil {
		base = &http.Client{Timeout: 30 * time.Second}
	}
	if allowPrivate {
		return base
	}

	out := *base
	out.Transport = wrapSafeRoundTripper(base.Transport)
	baseCheck := base.CheckRedirect
	out.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		if err := ValidateIndexerURL(req.URL.String(), false); err != nil {
			return err
		}
		if baseCheck != nil {
			return baseCheck(req, via)
		}
		return nil
	}
	return &out
}

func wrapSafeRoundTripper(rt http.RoundTripper) http.RoundTripper {
	safeBase := hardenTransport(rt)
	return &ssrfGuardRoundTripper{base: safeBase}
}

func hardenTransport(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		return cloneWithSafeDialer(http.DefaultTransport)
	}
	if lt, ok := rt.(*logging.HTTPTransport); ok {
		return logging.NewHTTPTransport(hardenTransport(lt.Base))
	}
	if tr, ok := rt.(*http.Transport); ok {
		return cloneWithSafeDialer(tr)
	}
	// Preserve custom RoundTrippers (e.g. unit test mocks); ssrfGuardRoundTripper still validates URLs.
	return rt
}

func cloneWithSafeDialer(rt http.RoundTripper) http.RoundTripper {
	tr, ok := rt.(*http.Transport)
	if !ok || tr == nil {
		tr = http.DefaultTransport.(*http.Transport)
	}
	cloned := tr.Clone()
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   blockPrivateDialControl,
	}
	cloned.DialContext = dialer.DialContext
	return cloned
}

type ssrfGuardRoundTripper struct {
	base http.RoundTripper
}

func (t *ssrfGuardRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil {
		return nil, errors.New("missing request URL")
	}
	if err := ValidateIndexerURL(req.URL.String(), false); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

func blockPrivateDialControl(_ string, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("invalid resolved IP %q", host)
	}
	if isPrivateOrSpecialIP(ip) {
		return errors.New("connection to private or loopback address is blocked (set KOMABOX_ALLOW_PRIVATE_INDEXER=true to allow)")
	}
	return nil
}

func isPrivateOrSpecialIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified() {
		return true
	}
	if cgnatCIDR != nil && cgnatCIDR.Contains(ip) {
		return true
	}
	if thisNetworkCIDR != nil && thisNetworkCIDR.Contains(ip) {
		return true
	}
	return false
}

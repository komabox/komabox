// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package logging

import (
	"log/slog"
	"net/http"
	"strings"
	"time"
)

var httpClientLogger = Module("http.client")

// HTTPTransport wraps an http.RoundTripper to log outgoing HTTP requests at DEBUG
// (and high-frequency Range requests at TRACE) with request ID correlation.
type HTTPTransport struct {
	Base http.RoundTripper
}

// NewHTTPTransport returns an http.RoundTripper that logs outgoing HTTP calls via module "http.client".
func NewHTTPTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &HTTPTransport{Base: base}
}

// RoundTrip executes the HTTP request and emits a DEBUG/TRACE log with timing and status.
func (t *HTTPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}

	ctx := req.Context()
	rangeHdr := strings.TrimSpace(req.Header.Get("Range"))
	isRange := rangeHdr != ""

	// Fast path: skip timing/attribute allocation when neither DEBUG nor TRACE is active.
	if !httpClientLogger.Enabled(ctx, LevelDebug) && !httpClientLogger.Enabled(ctx, LevelTrace) {
		return base.RoundTrip(req)
	}

	start := time.Now()
	resp, err := base.RoundTrip(req)
	durMs := time.Since(start).Milliseconds()

	level := LevelDebug
	if isRange && err == nil && resp != nil && resp.StatusCode < 400 {
		level = LevelTrace
	}
	if !httpClientLogger.Enabled(ctx, level) {
		return resp, err
	}

	host := ""
	reqPath := ""
	if req.URL != nil {
		host = req.URL.Host
		reqPath = req.URL.Path
		if reqPath == "" {
			reqPath = "/"
		}
	}

	attrs := make([]slog.Attr, 0, 7)
	attrs = append(attrs,
		slog.String("method", req.Method),
		slog.String("host", host),
		slog.String("path", reqPath),
		slog.Int64("durationMs", durMs),
	)
	if isRange {
		attrs = append(attrs, slog.String("range", rangeHdr))
	}
	if err != nil {
		attrs = append(attrs, slog.String("err", err.Error()))
	} else if resp != nil {
		attrs = append(attrs, slog.Int("status", resp.StatusCode))
		if resp.ContentLength >= 0 {
			attrs = append(attrs, slog.Int64("contentLength", resp.ContentLength))
		}
	}

	httpClientLogger.LogAttrs(ctx, level, "outgoing http request", attrs...)
	return resp, err
}

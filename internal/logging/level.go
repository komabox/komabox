// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package logging provides structured, module-scoped, redacted logging with
// console formatting (text/json), per-request correlation IDs, an in-memory
// ring buffer, and rolling disk persistence for the Web Admin Dashboard Logs view.
package logging

import (
	"log/slog"
	"strings"
)

const (
	// LevelTrace logs fine-grained diagnostic events below Debug.
	LevelTrace = slog.Level(-8)
	// LevelDebug logs diagnostic details useful for troubleshooting.
	LevelDebug = slog.LevelDebug
	// LevelInfo logs standard operational events.
	LevelInfo = slog.LevelInfo
	// LevelWarn logs recoverable errors or degraded behavior.
	LevelWarn = slog.LevelWarn
	// LevelError logs failures affecting operations or requests.
	LevelError = slog.LevelError
	// LevelFatal logs unrecoverable startup or runtime failures.
	LevelFatal = slog.Level(12)
	// LevelSilent disables console log emission.
	LevelSilent = slog.Level(100)

	// FormatText outputs human-readable aligned console log lines.
	FormatText = "text"
	// FormatJSON outputs single-line structured JSON log objects.
	FormatJSON = "json"
)

// ParseLevel maps a string log level name to a slog.Level.
// Accepts levels used across AIOStreams, AIOMetadata, and PostersPlus.
func ParseLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "trace", "silly":
		return LevelTrace
	case "debug", "verbose":
		return LevelDebug
	case "info", "http":
		return LevelInfo
	case "warn", "warning":
		return LevelWarn
	case "error", "err":
		return LevelError
	case "fatal", "crit", "critical":
		return LevelFatal
	case "silent", "off", "none":
		return LevelSilent
	default:
		return LevelInfo
	}
}

// NormalizeLevel returns the canonical lowercase name for a log level string.
func NormalizeLevel(raw string) string {
	return LevelName(ParseLevel(raw))
}

// NormalizeFormat returns the canonical log format ("text" or "json").
func NormalizeFormat(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case FormatJSON:
		return FormatJSON
	default:
		return FormatText
	}
}

// LevelName returns the lowercase canonical name for a slog.Level.
func LevelName(l slog.Level) string {
	switch {
	case l >= LevelSilent:
		return "silent"
	case l >= LevelFatal:
		return "fatal"
	case l >= LevelError:
		return "error"
	case l >= LevelWarn:
		return "warn"
	case l >= LevelInfo:
		return "info"
	case l >= LevelDebug:
		return "debug"
	default:
		return "trace"
	}
}

// LevelLabel returns the uppercase 5-character label used in aligned text output.
func LevelLabel(l slog.Level) string {
	switch {
	case l >= LevelFatal:
		return "FATAL"
	case l >= LevelError:
		return "ERROR"
	case l >= LevelWarn:
		return "WARN "
	case l >= LevelInfo:
		return "INFO "
	case l >= LevelDebug:
		return "DEBUG"
	default:
		return "TRACE"
	}
}

// AllLevels returns the ordered list of queryable log level names.
func AllLevels() []string {
	return []string{"trace", "debug", "info", "warn", "error", "fatal"}
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package version exposes build-time version metadata.
//
// Values are injected via -ldflags, for example:
//
//	-X github.com/komabox/komabox/internal/version.Version=1.2.3
//	-X github.com/komabox/komabox/internal/version.Commit=abc1234
package version

// Version is the SemVer release (without leading "v"), or "dev" for local builds.
var Version = "dev"

// Commit is the short git commit hash, or "unknown" for local builds.
var Commit = "unknown"

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import "errors"

const (
	largeTorrentMaxBytes int64 = 100 << 30
	largeTorrentMaxFiles       = 5000
	largeTorrentMaxUnits       = 500
)

// ErrTorrentTooLarge reports a torrent whose metainfo or release units exceed
// the catalog safety limits.
var ErrTorrentTooLarge = errors.New("torrent is too large to expand")

func isLargeTorrentSize(size int64) bool {
	return size > largeTorrentMaxBytes
}

func tooManyReleaseUnits(d discoveredReleaseUnits) bool {
	return len(d.archives)+len(d.folders) > largeTorrentMaxUnits
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"context"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type archiveFileCandidate struct {
	ID        string
	Path      string
	ShortName string
	Size      int64
	Index     int
}

func isArchiveExt(name string) bool {
	switch strings.ToLower(path.Ext(strings.TrimSpace(name))) {
	case ".cbz", ".zip", ".cbr", ".rar":
		return true
	default:
		return false
	}
}

func normalizeArchivePath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	return strings.TrimLeft(p, "/")
}

func selectArchiveFile(files []archiveFileCandidate, targetPath string) (archiveFileCandidate, error) {
	if len(files) == 0 {
		return archiveFileCandidate{}, errors.New("torrent contains no files")
	}
	normTarget := normalizeArchivePath(targetPath)
	if normTarget != "" {
		targetBase := path.Base(normTarget)
		for _, f := range files {
			normPath := normalizeArchivePath(f.Path)
			normShort := normalizeArchivePath(f.ShortName)
			if normPath == normTarget || (normShort != "" && normShort == normTarget) {
				return f, nil
			}
		}
		for _, f := range files {
			normPath := normalizeArchivePath(f.Path)
			if strings.HasSuffix(normPath, "/"+normTarget) {
				return f, nil
			}
		}
		for _, f := range files {
			normPath := normalizeArchivePath(f.Path)
			if path.Base(normPath) == targetBase {
				return f, nil
			}
		}
	}

	var best *archiveFileCandidate
	for i := range files {
		f := &files[i]
		if isArchiveExt(f.Path) {
			if best == nil || f.Size > best.Size {
				best = f
			}
		}
	}
	if best != nil {
		return *best, nil
	}
	return files[0], nil
}

func magnetDisplayName(magnet string) string {
	u, err := url.Parse(magnet)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Query().Get("dn"))
}

func extractInfoHashFromMagnet(magnet string) string {
	u, err := url.Parse(strings.TrimSpace(magnet))
	if err != nil {
		return ""
	}
	for _, xt := range u.Query()["xt"] {
		lower := strings.ToLower(strings.TrimSpace(xt))
		const prefix = "urn:btih:"
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		raw := strings.TrimSpace(xt[len(prefix):])
		if len(raw) == 40 {
			if _, err := hex.DecodeString(raw); err == nil {
				return strings.ToLower(raw)
			}
		}
		if len(raw) == 32 {
			decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(raw))
			if err == nil && len(decoded) == 20 {
				return hex.EncodeToString(decoded)
			}
		}
	}
	return ""
}

func normalizeProgress(p float64) float64 {
	if p < 0 {
		return 0
	}
	if p > 1 && p <= 100 {
		return p / 100
	}
	if p > 1 {
		return 1
	}
	return p
}

// flexInt64 decodes JSON numbers, quoted numeric strings, empty strings, or null into int64.
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) && strings.HasSuffix(trimmed, `"`) {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			*f = flexInt64(v)
			return nil
		}
		if fv, err := strconv.ParseFloat(s, 64); err == nil {
			*f = flexInt64(fv)
			return nil
		}
		return strconv.ErrSyntax
	}
	var n int64
	if err := json.Unmarshal(data, &n); err == nil {
		*f = flexInt64(n)
		return nil
	}
	var fv float64
	if err := json.Unmarshal(data, &fv); err != nil {
		return err
	}
	*f = flexInt64(fv)
	return nil
}

func cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

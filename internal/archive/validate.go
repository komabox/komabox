// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// ValidateLocalArchive performs a fast structural readability check for a local
// CBZ/ZIP/CBR/RAR file. It verifies the central directory/headers and that each
// page's local header can be opened, without reading every page's full payload.
// Non-archive files return nil.
func ValidateLocalArchive(filePath string) error {
	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".cbz", ".zip":
		arc, err := OpenLocalZIP(filePath)
		if err != nil {
			return err
		}
		defer arc.Close()
		for i := 0; i < arc.PageCount(); i++ {
			rc, _, _, err := arc.OpenPage(context.Background(), i)
			if err != nil {
				return fmt.Errorf("validate page %d: %w", i, err)
			}
			_ = rc.Close()
		}
		return nil
	case ".cbr", ".rar":
		arc, err := OpenRAR(filePath)
		if err != nil {
			return err
		}
		return arc.Close()
	default:
		return nil
	}
}

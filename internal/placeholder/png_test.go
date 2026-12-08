// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package placeholder

import (
	"bytes"
	"image/png"
	"testing"
)

func TestRenderStatusPNG(t *testing.T) {
	data, err := RenderStatusPNG(Status{
		Provider: "P2P",
		Title:    "Sample Series Vol. 01",
		State:    "Downloading",
		Progress: 0.42,
		SpeedBps: 2 * 1024 * 1024,
		Peers:    5,
		Seeders:  12,
	})
	if err != nil {
		t.Fatalf("RenderStatusPNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if img.Bounds().Dx() != 720 || img.Bounds().Dy() != 1080 {
		t.Fatalf("unexpected PNG dimensions: %v", img.Bounds())
	}
}

func TestRenderBlankPNG(t *testing.T) {
	data, err := RenderBlankPNG()
	if err != nil {
		t.Fatalf("RenderBlankPNG failed: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode failed: %v", err)
	}
	if img.Bounds().Dx() != 720 || img.Bounds().Dy() != 1080 {
		t.Fatalf("unexpected blank PNG dimensions: %v", img.Bounds())
	}
}

// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"runtime"
	"testing"

	"github.com/kolesa-team/go-webp/v2/decoder"
	"github.com/kolesa-team/go-webp/v2/encoder"
	"github.com/kolesa-team/go-webp/v2/webp"
)

func patternImage(w, h int, withAlpha bool) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	state := uint32(0x12345678)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state = state*1664525 + 1013904223
			a := uint8(255)
			if withAlpha {
				a = uint8((x*3 + y*5) % 256)
			}
			i := y*img.Stride + x*4
			img.Pix[i] = uint8(state >> 24)
			img.Pix[i+1] = uint8(state >> 16)
			img.Pix[i+2] = uint8(state >> 8)
			img.Pix[i+3] = a
		}
	}
	return img
}

func mustJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, patternImage(w, h, false), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func mustPNGWithAlpha(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, patternImage(w, h, true)); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func grayscalePalette() color.Palette {
	pal := make(color.Palette, 256)
	for i := 0; i < 256; i++ {
		pal[i] = color.RGBA{uint8(i), uint8(i), uint8(i), 255}
	}
	return pal
}

func gifFrame(w, h, seed int) *image.Paletted {
	frame := image.NewPaletted(image.Rect(0, 0, w, h), grayscalePalette())
	state := uint32(seed)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state = state*1664525 + 1013904223
			frame.SetColorIndex(x, y, uint8(state>>24))
		}
	}
	return frame
}

func mustStaticGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, gifFrame(w, h, 1), nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	return buf.Bytes()
}

func mustAnimatedGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	g := &gif.GIF{
		Image: []*image.Paletted{gifFrame(w, h, 1), gifFrame(w, h, 2)},
		Delay: []int{10, 10},
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode animated gif: %v", err)
	}
	return buf.Bytes()
}

func mustManyFrameGIF(t *testing.T, w, h, frames int) []byte {
	t.Helper()
	g := &gif.GIF{Delay: make([]int, frames)}
	for f := 0; f < frames; f++ {
		frame := image.NewPaletted(image.Rect(0, 0, w, h), grayscalePalette())
		for i := range frame.Pix {
			frame.Pix[i] = uint8(f)
		}
		g.Image = append(g.Image, frame)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("encode many-frame gif: %v", err)
	}
	return buf.Bytes()
}

func mustWebP(t *testing.T, w, h int) []byte {
	t.Helper()
	opts, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, 80)
	if err != nil {
		t.Fatalf("webp options: %v", err)
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, patternImage(w, h, false), opts); err != nil {
		t.Fatalf("encode webp: %v", err)
	}
	return buf.Bytes()
}

// withEXIFOrientation inserts a minimal APP1 EXIF segment with orientation tag after JPEG SOI.
func withEXIFOrientation(t *testing.T, jpegData []byte, orientation uint16) []byte {
	t.Helper()
	if len(jpegData) < 2 || jpegData[0] != 0xFF || jpegData[1] != 0xD8 {
		t.Fatal("not a JPEG")
	}
	tiff := make([]byte, 0, 26)
	tiff = append(tiff, 'I', 'I')
	tiff = binary.LittleEndian.AppendUint16(tiff, 42)
	tiff = binary.LittleEndian.AppendUint32(tiff, 8)
	tiff = binary.LittleEndian.AppendUint16(tiff, 1)
	tiff = binary.LittleEndian.AppendUint16(tiff, 0x0112)
	tiff = binary.LittleEndian.AppendUint16(tiff, 3)
	tiff = binary.LittleEndian.AppendUint32(tiff, 1)
	tiff = binary.LittleEndian.AppendUint16(tiff, orientation)
	tiff = append(tiff, 0, 0)
	tiff = binary.LittleEndian.AppendUint32(tiff, 0)

	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	seg = append(seg, payload...)

	out := make([]byte, 0, len(jpegData)+len(seg))
	out = append(out, jpegData[:2]...)
	out = append(out, seg...)
	out = append(out, jpegData[2:]...)
	return out
}

func decodeWebP(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := webp.Decode(bytes.NewReader(data), &decoder.Options{})
	if err != nil {
		t.Fatalf("decode webp: %v", err)
	}
	return img
}

func TestDownscalePortraitJPEGToWebP(t *testing.T) {
	src := mustJPEG(t, 1200, 1600)
	res := Downscale(context.Background(), src, "image/jpeg")
	if !res.Transformed || res.ContentType != "image/webp" {
		t.Fatalf("expected transformed webp, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	img := decodeWebP(t, res.Data)
	if got := img.Bounds().Dx(); got != 1080 {
		t.Fatalf("expected width 1080, got %d", got)
	}
	if got := img.Bounds().Dy(); got != 1440 {
		t.Fatalf("expected height 1440, got %d", got)
	}
}

func TestDownscaleLandscapeSpreadToWebP(t *testing.T) {
	src := mustJPEG(t, 3200, 2400)
	res := Downscale(context.Background(), src, "image/jpeg")
	if !res.Transformed || res.ContentType != "image/webp" {
		t.Fatalf("expected transformed webp, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	img := decodeWebP(t, res.Data)
	if img.Bounds().Dx() != 2160 || img.Bounds().Dy() != 1620 {
		t.Fatalf("expected 2160x1620, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}

	underCap := mustJPEG(t, 2000, 1500)
	res = Downscale(context.Background(), underCap, "image/jpeg")
	if res.Transformed || !bytes.Equal(res.Data, underCap) {
		t.Fatal("landscape image at or below 2160px should pass through")
	}
}

func TestDownscaleNarrowJPEGPassThrough(t *testing.T) {
	src := mustJPEG(t, 800, 600)
	res := Downscale(context.Background(), src, "image/jpeg")
	if res.Transformed {
		t.Fatal("narrow JPEG should pass through")
	}
	if res.ContentType != "image/jpeg" {
		t.Fatalf("expected image/jpeg, got %q", res.ContentType)
	}
	if !bytes.Equal(res.Data, src) {
		t.Fatal("pass-through bytes changed")
	}
}

func TestDownscalePNGPreservesAlpha(t *testing.T) {
	src := mustPNGWithAlpha(t, 1200, 1600)
	res := Downscale(context.Background(), src, "image/png")
	if !res.Transformed || res.ContentType != "image/webp" {
		t.Fatalf("expected transformed webp, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	img := decodeWebP(t, res.Data)
	if img.Bounds().Dx() != 1080 {
		t.Fatalf("expected width 1080, got %d", img.Bounds().Dx())
	}
	foundAlpha := false
	for y := 0; y < img.Bounds().Dy() && !foundAlpha; y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a < 0xFFFF {
				foundAlpha = true
				break
			}
		}
	}
	if !foundAlpha {
		t.Fatal("expected alpha channel to be preserved")
	}
}

func TestDownscaleStaticGIF(t *testing.T) {
	src := mustStaticGIF(t, 1200, 1600)
	res := Downscale(context.Background(), src, "image/gif")
	if !res.Transformed || res.ContentType != "image/webp" {
		t.Fatalf("expected transformed webp, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	img := decodeWebP(t, res.Data)
	if img.Bounds().Dx() != 1080 {
		t.Fatalf("expected width 1080, got %d", img.Bounds().Dx())
	}
}

func TestDownscaleAnimatedGIFPassThrough(t *testing.T) {
	src := mustAnimatedGIF(t, 1200, 1600)
	res := Downscale(context.Background(), src, "image/gif")
	if res.Transformed || res.ContentType != "image/gif" || !bytes.Equal(res.Data, src) {
		t.Fatalf("animated GIF should pass through, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
}

func TestDownscaleAnimatedGIFDoesNotDecodeAllFrames(t *testing.T) {
	src := mustManyFrameGIF(t, 1100, 1200, 30)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	res := Downscale(context.Background(), src, "image/gif")
	runtime.ReadMemStats(&after)
	if res.Transformed || res.ContentType != "image/gif" || !bytes.Equal(res.Data, src) {
		t.Fatalf("animated GIF should pass through, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	if delta := after.TotalAlloc - before.TotalAlloc; delta > 4<<20 {
		t.Fatalf("animated GIF pass-through allocated %d bytes; expected early pass-through", delta)
	}
}

func TestDownscaleWebPSource(t *testing.T) {
	src := mustWebP(t, 1200, 1600)
	res := Downscale(context.Background(), src, "image/webp")
	if !res.Transformed || res.ContentType != "image/webp" {
		t.Fatalf("expected transformed webp, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	img := decodeWebP(t, res.Data)
	if img.Bounds().Dx() != 1080 {
		t.Fatalf("expected width 1080, got %d", img.Bounds().Dx())
	}
}

func TestDownscaleUsesDisplayedWidthForEXIFOrientation(t *testing.T) {
	// Stored 1600x800 with orientation 6 displays as 800x1600: width 800, pass through.
	narrowDisplayed := withEXIFOrientation(t, mustJPEG(t, 1600, 800), 6)
	res := Downscale(context.Background(), narrowDisplayed, "image/jpeg")
	if res.Transformed || !bytes.Equal(res.Data, narrowDisplayed) {
		t.Fatalf("displayed width <= 1080 should pass through, got transformed=%v", res.Transformed)
	}

	// Stored 800x1600 with orientation 6 displays as 1600x800: landscape under the spread cap, pass through.
	landscapeUnderCap := withEXIFOrientation(t, mustJPEG(t, 800, 1600), 6)
	res = Downscale(context.Background(), landscapeUnderCap, "image/jpeg")
	if res.Transformed || !bytes.Equal(res.Data, landscapeUnderCap) {
		t.Fatalf("displayed landscape width <= 2160 should pass through, got transformed=%v", res.Transformed)
	}

	// Stored 1200x3000 with orientation 6 displays as 3000x1200: landscape spread downscales to 2160x864.
	wideDisplayed := withEXIFOrientation(t, mustJPEG(t, 1200, 3000), 6)
	res = Downscale(context.Background(), wideDisplayed, "image/jpeg")
	if !res.Transformed || res.ContentType != "image/webp" {
		t.Fatalf("expected transformed webp, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
	img := decodeWebP(t, res.Data)
	if img.Bounds().Dx() != 2160 || img.Bounds().Dy() != 864 {
		t.Fatalf("expected 2160x864, got %dx%d", img.Bounds().Dx(), img.Bounds().Dy())
	}
}

func TestDownscalePassesThroughCorruptAndOversized(t *testing.T) {
	corrupt := []byte("not-an-image")
	res := Downscale(context.Background(), corrupt, "image/jpeg")
	if res.Transformed || res.ContentType != "image/jpeg" || !bytes.Equal(res.Data, corrupt) {
		t.Fatalf("corrupt input should pass through unchanged, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	oversized := buf.Bytes()
	// PNG signature (8) + chunk length/type (8) + IHDR data starts at offset 16.
	binary.BigEndian.PutUint32(oversized[16:20], 20000)
	binary.BigEndian.PutUint32(oversized[20:24], 10000)
	crc := crc32.ChecksumIEEE(oversized[12:29])
	binary.BigEndian.PutUint32(oversized[29:33], crc)

	res = Downscale(context.Background(), oversized, "image/png")
	if res.Transformed || res.ContentType != "image/png" || !bytes.Equal(res.Data, oversized) {
		t.Fatalf("oversized input should pass through unchanged, got transformed=%v contentType=%q", res.Transformed, res.ContentType)
	}
}

func TestSelectResultFallsBackWhenEncodedNotSmaller(t *testing.T) {
	original := []byte("original")
	res := selectResult(original, "image/jpeg", []byte("larger-or-equal"))
	if res.Transformed || res.ContentType != "image/jpeg" || !bytes.Equal(res.Data, original) {
		t.Fatalf("expected original fallback, got %+v", res)
	}
	res = selectResult(original, "image/jpeg", []byte("tiny"))
	if !res.Transformed || res.ContentType != "image/webp" || string(res.Data) != "tiny" {
		t.Fatalf("expected transformed webp, got %+v", res)
	}
}

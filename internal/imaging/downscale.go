// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package imaging provides opt-in server-side page image downscaling and WebP encoding.
package imaging

import (
	"bytes"
	"context"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"runtime"

	"github.com/kolesa-team/go-webp/v2/decoder"
	"github.com/kolesa-team/go-webp/v2/encoder"
	"github.com/kolesa-team/go-webp/v2/webp"
	"golang.org/x/image/draw"

	"github.com/komabox/komabox/internal/logging"
)

var logger = logging.Module("imaging")

const (
	MaxWidth       = 1080
	MaxSpreadWidth = MaxWidth * 2
	MaxPixels      = 100_000_000
	WebPQuality    = 80
)

// Result is the page bytes and content type after optional downscaling.
type Result struct {
	Data        []byte
	ContentType string
	Transformed bool
}

var codecSem = make(chan struct{}, max(1, runtime.GOMAXPROCS(0)))

// Downscale returns a downscaled WebP Result when data is a still image whose
// displayed width exceeds MaxWidth; otherwise it returns data/contentType unchanged.
func Downscale(ctx context.Context, data []byte, contentType string) Result {
	original := Result{Data: data, ContentType: contentType}
	if len(data) == 0 || ctx.Err() != nil {
		return original
	}

	select {
	case codecSem <- struct{}{}:
		defer func() { <-codecSem }()
	case <-ctx.Done():
		return original
	}

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return original
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return original
	}

	displayedW, displayedH := cfg.Width, cfg.Height
	orientation := 1
	if format == "jpeg" {
		orientation = jpegOrientation(data)
		if orientation >= 5 && orientation <= 8 {
			displayedW, displayedH = cfg.Height, cfg.Width
		}
	}
	maxWidth := MaxWidth
	if displayedW > displayedH {
		maxWidth = MaxSpreadWidth
	}
	if displayedW <= maxWidth {
		return original
	}

	var src image.Image
	switch format {
	case "jpeg":
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			logger.DebugContext(ctx, "downscale decode failed", "format", format, "err", err)
			return original
		}
		src = applyOrientation(img, orientation)
	case "png":
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			logger.DebugContext(ctx, "downscale decode failed", "format", format, "err", err)
			return original
		}
		src = img
	case "gif":
		if isAnimatedGIF(data) {
			return original
		}
		img, err := gif.Decode(bytes.NewReader(data))
		if err != nil {
			logger.DebugContext(ctx, "downscale decode failed", "format", format, "err", err)
			return original
		}
		src = img
	case "webp":
		img, err := webp.Decode(bytes.NewReader(data), &decoder.Options{})
		if err != nil {
			logger.DebugContext(ctx, "downscale decode failed", "format", format, "err", err)
			return original
		}
		src = img
	default:
		return original
	}

	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 || srcW <= maxWidth {
		return original
	}
	targetH := int(math.Round(float64(srcH) * float64(maxWidth) / float64(srcW)))
	if targetH < 1 {
		targetH = 1
	}
	if int64(maxWidth)*int64(targetH) > MaxPixels {
		return original
	}

	dst := image.NewNRGBA(image.Rect(0, 0, maxWidth, targetH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)

	opts, err := encoder.NewLossyEncoderOptions(encoder.PresetDefault, WebPQuality)
	if err != nil {
		logger.DebugContext(ctx, "downscale encoder options failed", "err", err)
		return original
	}
	var buf bytes.Buffer
	if err := webp.EncodeContext(ctx, &buf, dst, opts); err != nil {
		logger.DebugContext(ctx, "downscale encode failed", "err", err)
		return original
	}
	return selectResult(data, contentType, buf.Bytes())
}

// isAnimatedGIF scans GIF block structure without decoding pixels and reports
// whether the file contains more than one image descriptor.
func isAnimatedGIF(data []byte) bool {
	if len(data) < 13 {
		return false
	}
	sig := string(data[:6])
	if sig != "GIF87a" && sig != "GIF89a" {
		return false
	}
	i := 13
	if data[10]&0x80 != 0 {
		i += 3 << ((data[10] & 0x07) + 1)
	}
	frames := 0
	for i < len(data) {
		switch data[i] {
		case 0x3B:
			return frames > 1
		case 0x21:
			i += 2
			for i < len(data) {
				n := int(data[i])
				i++
				if n == 0 {
					break
				}
				i += n
			}
		case 0x2C:
			frames++
			if frames > 1 {
				return true
			}
			if i+10 > len(data) {
				return false
			}
			localPacked := data[i+9]
			i += 10
			if localPacked&0x80 != 0 {
				i += 3 << ((localPacked & 0x07) + 1)
			}
			if i >= len(data) {
				return false
			}
			i++ // LZW minimum code size
			for i < len(data) {
				n := int(data[i])
				i++
				if n == 0 {
					break
				}
				i += n
			}
		default:
			return frames > 1
		}
	}
	return frames > 1
}

func selectResult(original []byte, contentType string, encoded []byte) Result {
	if len(encoded) > 0 && len(encoded) < len(original) {
		return Result{Data: encoded, ContentType: "image/webp", Transformed: true}
	}
	return Result{Data: original, ContentType: contentType}
}

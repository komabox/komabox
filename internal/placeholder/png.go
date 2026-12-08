// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package placeholder renders dynamic PNG status images while P2P or Debrid downloads initialize.
package placeholder

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"sync"
)

// Status describes the live download status rendered onto a placeholder PNG page.
type Status struct {
	Provider string  // "P2P" or "TorBox"
	Title    string  // Release or series title
	State    string  // e.g. "Downloading", "Resolving", "Preparing archive"
	Progress float64 // 0.0 .. 1.0
	SpeedBps int64   // bytes/sec
	Peers    int
	Seeders  int
	Detail   string
}

var (
	bgColor     = color.RGBA{R: 18, G: 21, B: 28, A: 255}
	cardColor   = color.RGBA{R: 28, G: 33, B: 44, A: 255}
	borderColor = color.RGBA{R: 58, G: 69, B: 92, A: 255}
	accentColor = color.RGBA{R: 99, G: 102, B: 241, A: 255}
	barBgColor  = color.RGBA{R: 42, G: 48, B: 64, A: 255}
	textColor   = color.RGBA{R: 236, G: 240, B: 248, A: 255}
	mutedColor  = color.RGBA{R: 156, G: 166, B: 188, A: 255}
)

var (
	blankOnce sync.Once
	blankPNG  []byte
	blankErr  error
)

// RenderBlankPNG returns a 720x1080 solid-background PNG for trailing placeholder pages.
func RenderBlankPNG() ([]byte, error) {
	blankOnce.Do(func() {
		const width, height = 720, 1080
		img := image.NewPaletted(image.Rect(0, 0, width, height), color.Palette{bgColor})
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			blankErr = err
			return
		}
		blankPNG = buf.Bytes()
	})
	if blankErr != nil {
		return nil, blankErr
	}
	return blankPNG, nil
}

// RenderStatusPNG generates a 720x1080 PNG status page for active P2P or Debrid transfers.
func RenderStatusPNG(st Status) ([]byte, error) {
	const width, height = 720, 1080
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: bgColor}, image.Point{}, draw.Src)

	// Center status card.
	card := image.Rect(48, 220, width-48, height-220)
	fillRect(img, card, cardColor)
	strokeRect(img, card, borderColor, 2)

	// Top header + provider badge.
	drawText(img, 84, 264, "KOMABOX STREAMING", 3, accentColor)
	provider := strings.ToUpper(strings.TrimSpace(st.Provider))
	if provider == "" {
		provider = "P2P"
	}
	drawText(img, 84, 316, "SOURCE: "+provider, 3, mutedColor)

	// Wrapped release title.
	title := strings.TrimSpace(st.Title)
	if title == "" {
		title = "Preparing Manga Release"
	}
	lines := wrapText(title, 26, 3)
	y := 390
	for _, line := range lines {
		drawText(img, 84, y, line, 3, textColor)
		y += 38
	}

	// Progress bar.
	pct := st.Progress
	if pct < 0 {
		pct = 0
	}
	if pct > 1 {
		pct = 1
	}
	barRect := image.Rect(84, 560, width-84, 594)
	fillRect(img, barRect, barBgColor)
	fillWidth := int(float64(barRect.Dx()) * pct)
	if fillWidth > 0 {
		fillRect(img, image.Rect(barRect.Min.X, barRect.Min.Y, barRect.Min.X+fillWidth, barRect.Max.Y), accentColor)
	}
	strokeRect(img, barRect, borderColor, 1)

	stateLabel := strings.TrimSpace(st.State)
	if stateLabel == "" {
		stateLabel = "Downloading"
	}
	drawText(img, 84, 622, fmt.Sprintf("%s  %.0f%%", strings.ToUpper(stateLabel), pct*100), 3, textColor)

	metaLine := fmt.Sprintf("SPEED: %s", formatRate(st.SpeedBps))
	if st.Peers > 0 || st.Seeders > 0 {
		metaLine += fmt.Sprintf("   PEERS: %d  SEEDS: %d", st.Peers, st.Seeders)
	}
	drawText(img, 84, 672, metaLine, 2, mutedColor)

	detail := strings.TrimSpace(st.Detail)
	if detail == "" {
		detail = "Reopen or refresh chapter in a few seconds"
	}
	for i, line := range wrapText(detail, 38, 2) {
		drawText(img, 84, 740+i*28, line, 2, mutedColor)
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func formatRate(bps int64) string {
	if bps <= 0 {
		return "--"
	}
	if bps >= 1024*1024 {
		return fmt.Sprintf("%.1f MB/S", float64(bps)/(1024*1024))
	}
	return fmt.Sprintf("%.0f KB/S", float64(bps)/1024)
}

func wrapText(s string, maxChars, maxLines int) []string {
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := ""
	for _, w := range words {
		if len(w) > maxChars {
			w = w[:maxChars]
		}
		if cur == "" {
			cur = w
			continue
		}
		if len(cur)+1+len(w) <= maxChars {
			cur += " " + w
		} else {
			lines = append(lines, cur)
			cur = w
			if len(lines) == maxLines-1 {
				break
			}
		}
	}
	if cur != "" && len(lines) < maxLines {
		lines = append(lines, cur)
	}
	return lines
}

func fillRect(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	draw.Draw(img, r, &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func strokeRect(img *image.RGBA, r image.Rectangle, c color.RGBA, thickness int) {
	fillRect(img, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+thickness), c)
	fillRect(img, image.Rect(r.Min.X, r.Max.Y-thickness, r.Max.X, r.Max.Y), c)
	fillRect(img, image.Rect(r.Min.X, r.Min.Y, r.Min.X+thickness, r.Max.Y), c)
	fillRect(img, image.Rect(r.Max.X-thickness, r.Min.Y, r.Max.X, r.Max.Y), c)
}

func drawText(img *image.RGBA, x, y int, s string, scale int, c color.RGBA) {
	cx := x
	for _, r := range strings.ToUpper(s) {
		glyph, ok := font5x7[r]
		if !ok {
			glyph = font5x7[' ']
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for col := 0; col < 5; col++ {
				if (bits>>(4-col))&1 == 1 {
					fillRect(img, image.Rect(
						cx+col*scale,
						y+row*scale,
						cx+(col+1)*scale,
						y+(row+1)*scale,
					), c)
				}
			}
		}
		cx += 6 * scale
	}
}

// Compact 5x7 bitmap font for uppercase ASCII, digits, and basic punctuation.
var font5x7 = map[rune][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	',': {0x00, 0x00, 0x00, 0x00, 0x00, 0x06, 0x0C},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'/': {0x01, 0x02, 0x04, 0x04, 0x08, 0x10, 0x00},
	'%': {0x19, 0x19, 0x02, 0x04, 0x08, 0x13, 0x13},
	'[': {0x0E, 0x08, 0x08, 0x08, 0x08, 0x08, 0x0E},
	']': {0x0E, 0x02, 0x02, 0x02, 0x02, 0x02, 0x0E},
	'(': {0x04, 0x08, 0x10, 0x10, 0x10, 0x08, 0x04},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
}

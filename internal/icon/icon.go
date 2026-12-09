// Package icon draws the app icon in code, so the tray needs no image files.
package icon

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
)

// State colours.
var (
	Green = color.NRGBA{0x22, 0xC5, 0x5E, 0xFF}
	Amber = color.NRGBA{0xF5, 0x9E, 0x0B, 0xFF}
	Grey  = color.NRGBA{0x71, 0x71, 0x7A, 0xFF}
	Red   = color.NRGBA{0xEF, 0x44, 0x44, 0xFF}
	Brand = color.NRGBA{0x63, 0x66, 0xF1, 0xFF}
)

// Draw renders the mark: a rounded shield with a broken-wall notch, filled
// with c, anti-aliased by supersampling.
func Draw(size int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	const ss = 4
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			var cov, white int
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					u := (float64(x) + (float64(sx)+0.5)/ss) / float64(size)
					v := (float64(y) + (float64(sy)+0.5)/ss) / float64(size)
					if inShield(u, v) {
						cov++
						if inMark(u, v) {
							white++
						}
					}
				}
			}
			if cov == 0 {
				continue
			}
			a := float64(cov) / ss / ss
			w := float64(white) / float64(cov)
			r := float64(c.R)*(1-w) + 255*w
			g := float64(c.G)*(1-w) + 255*w
			b := float64(c.B)*(1-w) + 255*w
			img.SetNRGBA(x, y, color.NRGBA{uint8(r), uint8(g), uint8(b), uint8(a * 255)})
		}
	}
	return img
}

// inShield: a shield shape in unit coordinates.
func inShield(u, v float64) bool {
	x := u - 0.5
	if v < 0.08 || v > 0.95 {
		return false
	}
	if v < 0.55 {
		half := 0.40
		if v < 0.16 { // rounded top corners
			dy := 0.16 - v
			half = 0.40 - (0.08 - math.Sqrt(math.Max(0, 0.08*0.08-dy*dy)))
		}
		return math.Abs(x) <= half
	}
	// lower half tapers to a point
	t := (v - 0.55) / 0.40
	half := 0.40 * math.Sqrt(math.Max(0, 1-t*t))
	return math.Abs(x) <= half
}

// inMark: an upward chevron ("pass through") in white.
func inMark(u, v float64) bool {
	x := math.Abs(u - 0.5)
	top := 0.30 + x*0.9
	return v >= top && v <= top+0.15 && x <= 0.24
}

// PNG encodes the icon as PNG.
func PNG(size int, c color.NRGBA) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, Draw(size, c))
	return b.Bytes()
}

// IconResource returns the icon in the in-memory resource format accepted by
// Win32 CreateIconFromResourceEx: a BITMAPINFOHEADER (double height), 32-bit
// BGRA rows bottom-up, then a 1-bit AND mask.
func IconResource(size int, c color.NRGBA) []byte {
	img := Draw(size, c)
	maskRow := ((size + 31) / 32) * 4
	var b bytes.Buffer
	hdr := struct {
		Size, Width, Height    int32
		Planes, BitCount       uint16
		Compression, SizeImage uint32
		XPPM, YPPM             int32
		ClrUsed, ClrImportant  uint32
	}{40, int32(size), int32(size * 2), 1, 32, 0, uint32(size*size*4 + maskRow*size), 0, 0, 0, 0}
	_ = binary.Write(&b, binary.LittleEndian, hdr)
	for y := size - 1; y >= 0; y-- {
		for x := 0; x < size; x++ {
			p := img.NRGBAAt(x, y)
			// premultiplied-free BGRA; Windows uses the alpha channel directly
			b.Write([]byte{p.B, p.G, p.R, p.A})
		}
	}
	b.Write(make([]byte, maskRow*size))
	return b.Bytes()
}

// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

package gif_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
gif rgb8 101x67 = 40389d21
gif bgr8 101x67 -gifflags 0 = e261c9bb
gif rgb4_byte 101x67 -gifflags -transdiff = 766dc66f
gif bgr4_byte 101x67 -gifflags -offsetting = a98e0dc8
gif gray 101x67 = 84db545a
gif gray 101x67 -global_palette 0 -gifflags 0 = cd3030e5
gif gray 1x1 = b19bea11
gif pal8 101x67 = acbd05dc
gif pal8 101x67 -gifimage 1 = a39bfdfc
gif pal8 101x67 -gifimage 1 -global_palette 0 = f538dc16
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, "gif rgb8 1x1 = 0\ngif gray 1x1 -gifflags 0 = 0")
}

// checkRoundTrip encodes pictures with a palette, decodes them and compares the colors. The colors of transparent pixels are
// not important.
//
// Parameters:
//   - t: the test.
//   - options: the options of the encoder.
//   - frames: the pictures.
func checkRoundTrip(t *testing.T, options string, frames []*avutil.Frame) {
	t.Helper()
	packets, stream := codectest.EncodeVideo(t, "gif", options, frames)
	decoded := codectest.DecodePictures(t, stream, packets)
	if len(decoded) != len(frames) {
		t.Fatalf("%q: got %d pictures, want %d", options, len(decoded), len(frames))
	}
	for i, f := range frames {
		palette, different := avutil.View[uint32](f.Data[1]), 0
		for y := range f.Height {
			row := avutil.View[uint32](decoded[i].Data[0][y*decoded[i].Linesize[0]:][:4*f.Width])
			for x, v := range f.Data[0][y*f.Linesize[0]:][:f.Width] {
				if want := palette[v]; want>>31 != row[x]>>31 || want>>31 == 1 && want<<8 != row[x]<<8 {
					different++
				}
			}
		}
		if different != 0 {
			t.Errorf("%q: the picture %d has %d different pixels", options, i, different)
		}
	}
}

// TestRoundTrip decodes pictures with different palettes.
func TestRoundTrip(t *testing.T) {
	frames := codectest.StillPictures(avutil.PixelFormatPAL8, 101, 67, 6)
	for _, f := range frames {
		palette := avutil.View[uint32](f.Data[1])
		palette[1] = palette[70] // Two numbers have the same color.
	}
	avutil.View[uint32](frames[4].Data[1])[80] ^= 0xFF
	for _, options := range []string{"", "-gifflags 0", "-global_palette 0", "-gifimage 1", "-gifflags -offsetting"} {
		checkRoundTrip(t, options, frames)
	}
}

// TestTransparent decodes pictures in which the transparent pixels change. Then there is a picture without transparent pixels.
func TestTransparent(t *testing.T) {
	const transparent, opaque = 0, 90
	frames := codectest.StillPictures(avutil.PixelFormatPAL8, 40, 30, 6)
	for i, f := range frames {
		for y := range f.Height {
			for x := range f.Width {
				// The rectangle moves, and one of them has additional pixels only in the last row.
				hidden := x < 5*i || x > 5*i+9 || y < 4 || y > 20
				if i == 2 && y == f.Height-1 {
					hidden = false
				}
				if i < 4 && hidden {
					f.Data[0][y*f.Linesize[0]+x] = transparent
				} else if v := &f.Data[0][y*f.Linesize[0]+x]; *v == transparent {
					*v = opaque
				}
			}
		}
	}
	for _, options := range []string{"", "-gifflags 0", "-global_palette 0"} {
		checkRoundTrip(t, options, frames)
	}
}

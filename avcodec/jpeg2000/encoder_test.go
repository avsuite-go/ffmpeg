// Tests for the JPEG 2000 encoder
//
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

package jpeg2000

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
jpeg2000 yuv420p 354x202 -flags +bitexact = 7e665765
jpeg2000 yuv420p 354x202 -flags +bitexact -pred 1 = 80c6f270
jpeg2000 rgb24 354x202 -flags +bitexact -q 3 = 7b1824b7
jpeg2000 pal8 101x67 -flags +bitexact = 51d0af8a
jpeg2000 gray 101x67 -flags +bitexact -format j2k = 2874e0b0
jpeg2000 ya8 101x67 -flags +bitexact -sop 1 -eph 1 = 7869aede
jpeg2000 gray16le 101x67 -flags +bitexact -pred 1 = 2a7d397a
jpeg2000 ya16le 101x67 -flags +bitexact -q 5 = 24797fc8
jpeg2000 rgb48le 101x67 -flags +bitexact -q 2 = 2f3e67b7
jpeg2000 rgba 101x67 -flags +bitexact -pred 1 = 70e875d2
jpeg2000 rgba64le 101x67 -flags +bitexact -q 10 = 2eaf33ea
jpeg2000 gbrp10le 101x67 -flags +bitexact -pred 1 = 52699881
jpeg2000 gbrap12le 101x67 -flags +bitexact -q 1 = b02f209a
jpeg2000 yuv422p10le 354x202 -flags +bitexact -q 4 = 266e0313
jpeg2000 yuva444p16le 101x67 -flags +bitexact = 75017b24
jpeg2000 yuv410p 101x67 -flags +bitexact -pred 1 = 27164e7c
jpeg2000 yuv440p12le 101x67 -flags +bitexact = c268e4fa
jpeg2000 yuv420p 354x202 -flags +bitexact -prog rlcp -layer_rates 60,20,5 = da911020
jpeg2000 yuv420p 354x202 -flags +bitexact -prog rpcl -layer_rates 50,10,1 -sop 1 = 68d02916
jpeg2000 yuv420p 354x202 -flags +bitexact -prog pcrl -layer_rates 30 = 7a5a6bb6
jpeg2000 yuv420p 354x202 -flags +bitexact -prog cprl -layer_rates 40,8 -pred 1 = 6b5d9e8f
jpeg2000 yuv422p 354x202 -flags +bitexact -tile_width 100 -tile_height 77 -pred 1 = 6dc14be5
jpeg2000 yuv444p 101x67 -flags +bitexact -tile_width 7 -tile_height 5 = 6fe45dda
jpeg2000 yuv420p 354x202 -flags +bitexact -tile_width 1024 -tile_height 1024 -q 8 = d689a264
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
jpeg2000 yuv422p 1x1 = 0
jpeg2000 yuv422p 1x1 -pred 1 = 0
jpeg2000 yuv422p 1x1 -q 5 = 0
jpeg2000 yuv422p 1x1 -layer_rates 20,10 = 0`)
}

// checkLossless encodes and decodes a picture without loss, and compares the samples.
//
// Parameters:
//   - format: the format.
//   - options: the options.
//   - width, height: the size.
//   - sample: returns a sample of a plane. The function removes the bits that the format does not have.
func checkLossless(t *testing.T, format avutil.PixelFormat, options string, width, height int, sample func() uint16) {
	t.Helper()
	frames := codectest.Pictures(format, width, height, 1)
	depth := format.Descriptor().Component[0].Depth
	for i, plane := range frames[0].Data {
		if format == avutil.PixelFormatPAL8 && i == 1 {
			for j, c := range avutil.View[uint32](plane) {
				avutil.View[uint32](plane)[j] = c | 0xFF<<24 // The files have no transparent colors.
			}
			continue
		}
		if depth <= 8 {
			for j := range plane {
				plane[j] = byte(sample() & 0xFF)
			}
			continue
		}
		for j := range avutil.View[uint16](plane) {
			avutil.View[uint16](plane)[j] = sample() & (1<<depth - 1)
		}
	}
	packets, stream := codectest.EncodeVideo(t, "jpeg2000", "-pred 1 "+options, frames)
	decoded := codectest.DecodePictures(t, stream, packets)
	if len(decoded) != 1 || !codectest.SamePixels(frames[0], decoded[0]) {
		t.Fatalf("%v %dx%d %s: the samples changed", format, width, height, options)
	}
}

// losslessFormats has formats with all numbers of components.
var losslessFormats = []avutil.PixelFormat{
	avutil.PixelFormatGRAY8, avutil.PixelFormatYA8, avutil.PixelFormatRGB24, avutil.PixelFormatPAL8, avutil.PixelFormatYUV420P,
	avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUVA444P16LE, avutil.PixelFormatRGB48LE,
}

// TestLossless decodes pictures with equal samples, with small differences, and with noise. The noise needs more guard bits.
func TestLossless(t *testing.T) {
	samples := map[string]func(r *rand.Rand) uint16{
		"zero":     func(*rand.Rand) uint16 { return 0 },
		"small":    func(r *rand.Rand) uint16 { return uint16(r.IntN(4)) },
		"noise":    func(r *rand.Rand) uint16 { return uint16(r.Uint32()) },
		"extremes": func(r *rand.Rand) uint16 { return -uint16(r.IntN(2)) },
	}
	for name, sample := range samples {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(1, 2))
			for _, format := range losslessFormats {
				for _, options := range []string{"", "-tile_width 34 -tile_height 20"} {
					checkLossless(t, format, options, 90, 47, func() uint16 { return sample(random) })
				}
			}
		})
	}
}

// FuzzEncoders encodes pictures with any samples and compares the decoded samples.
func FuzzEncoders(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(0), uint8(0), uint8(255), []byte{1, 2, 3, 200, 255, 0, 9})
	f.Add(uint8(5), uint8(3), uint8(16), uint8(33), uint8(9), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	f.Fuzz(func(t *testing.T, format, order, width, height, tile uint8, data []byte) {
		if len(data) == 0 {
			return
		}
		at := 0
		options := fmt.Sprintf("-prog %d -tile_width %d -tile_height %d", order%5, 4+int(tile)&^3, 4+int(tile/2)&^3)
		checkLossless(t, losslessFormats[int(format)%len(losslessFormats)], options, int(width%64)&^1+2, int(height%64)&^1+2, func() uint16 {
			at++
			return uint16(data[at%len(data)]) * 257
		})
	})
}

// Tests for the TIFF encoder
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

package tiff

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
tiff rgb24 354x202 -flags +bitexact = de154817
tiff rgb24 354x202 -flags +bitexact -compression_algo raw = 41afa701
tiff rgb48le 101x67 -flags +bitexact -compression_algo deflate = e45b4932
tiff rgba 101x67 -flags +bitexact -compression_algo lzw = 9d47228b
tiff rgba64le 101x67 -flags +bitexact = ff678d99
tiff pal8 354x202 -flags +bitexact = 8506d1e9
tiff gray 101x67 -flags +bitexact -compression_algo lzw -dpi 300 = ed6e1801
tiff ya8 101x67 -flags +bitexact = b8a2ae7a
tiff gray16le 354x202 -flags +bitexact -compression_algo deflate = b80c7c98
tiff ya16le 101x67 -flags +bitexact = 3859cb7e
tiff monob 101x67 -flags +bitexact = 15d3af10
tiff monow 354x202 -flags +bitexact -compression_algo lzw = 4b4939d3
tiff yuv420p 354x202 -flags +bitexact = 0ae0b907
tiff yuv420p 101x67 -flags +bitexact -compression_algo deflate = 90349485
tiff yuv422p 101x67 -flags +bitexact -compression_algo lzw = c1f3bd71
tiff yuv440p 101x67 -flags +bitexact -compression_algo raw = d48210ea
tiff yuv444p 101x67 -flags +bitexact = f3b6f93a
tiff yuv410p 101x67 -flags +bitexact = 40365258
tiff yuv411p 101x67 -flags +bitexact -compression_algo lzw = 99c45fa4
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
tiff rgb24 1x1 = 0
tiff rgb24 1x1 -compression_algo lzw = 0
tiff rgb24 1x1 -compression_algo deflate = 0
tiff yuv420p 1x1 = 0`)
}

// checkLossless encodes and decodes a picture, and compares the samples.
//
// Parameters:
//   - format: the format.
//   - method: the value of the option compression_algo.
//   - width, height: the size. A decoder can read some files only if the height is a multiple of the chroma subsampling.
//   - fill: changes the bytes of a plane.
func checkLossless(t *testing.T, format avutil.PixelFormat, method string, width, height int, fill func(plane []byte)) {
	frames := codectest.Pictures(format, width, height, 1)
	if format == avutil.PixelFormatPAL8 {
		fill(frames[0].Data[0])
		palette := avutil.View[uint32](frames[0].Data[1])
		for i := range palette {
			palette[i] |= 0xFF << 24 // The files have no transparent colors.
		}
	} else {
		for _, plane := range frames[0].Data {
			fill(plane)
		}
	}
	packets, stream := codectest.EncodeVideo(t, "tiff", "-compression_algo "+method, frames)
	decoded := codectest.DecodePictures(t, stream, packets)
	if len(decoded) != 1 || !codectest.SamePixels(frames[0], decoded[0]) {
		t.Fatalf("%v %dx%d %s: the samples changed", format, width, height, method)
	}
}

// methods has the values of the option compression_algo.
var methods = []string{"raw", "packbits", "lzw", "deflate"}

// losslessFormats returns the formats of the encoder that keep all bytes. The other ones have unused bits at the end of a row.
func losslessFormats() (list []avutil.PixelFormat) {
	for format := range encoderFormats {
		if format != avutil.PixelFormatMONOBLACK && format != avutil.PixelFormatMONOWHITE {
			list = append(list, format)
		}
	}
	slices.Sort(list)
	return list
}

// TestLossless decodes pictures with equal bytes, with short groups of equal bytes, and with noise.
func TestLossless(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, mask := range []byte{0, 1, 0xFF} {
		for _, format := range losslessFormats() {
			for _, method := range methods {
				checkLossless(t, format, method, 301, 40, func(plane []byte) {
					for i := range plane {
						plane[i] = byte(random.Uint32()) & mask
					}
				})
			}
		}
	}
}

// FuzzEncoders encodes pictures with any samples and compares the decoded samples.
func FuzzEncoders(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(0), uint8(0), []byte{1, 2, 3, 200, 255, 0, 9})
	f.Add(uint8(13), uint8(1), uint8(16), uint8(33), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	formats := losslessFormats()
	f.Fuzz(func(t *testing.T, format, method, width, height uint8, data []byte) {
		if len(data) == 0 {
			return
		}
		at := 0
		checkLossless(t, formats[int(format)%len(formats)], methods[int(method)%len(methods)], int(width)+1, int(height)&^3+4, func(plane []byte) {
			for i := range plane {
				plane[i] = data[at%len(data)]
				at++
			}
		})
	})
}

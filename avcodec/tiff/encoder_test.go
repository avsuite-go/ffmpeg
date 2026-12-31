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
	"testing"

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

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
tiff rgb24,rgb48le,rgba,rgba64le,pal8,gray,ya8,gray16le,ya16le,monob,yuv420p,yuv422p,yuv440p,yuv444p,yuv410p,yuv411p -compression_algo raw
tiff rgb24,rgb48le,rgba,rgba64le,pal8,gray,ya8,gray16le,ya16le,monob,yuv420p,yuv422p,yuv440p,yuv444p,yuv410p,yuv411p -compression_algo packbits
tiff rgb24,rgb48le,rgba,rgba64le,pal8,gray,ya8,gray16le,ya16le,monob,yuv420p,yuv422p,yuv440p,yuv444p,yuv410p,yuv411p -compression_algo lzw
tiff rgb24,rgb48le,rgba,rgba64le,pal8,gray,ya8,gray16le,ya16le,monob,yuv420p,yuv422p,yuv440p,yuv444p,yuv410p,yuv411p -compression_algo deflate
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 1) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

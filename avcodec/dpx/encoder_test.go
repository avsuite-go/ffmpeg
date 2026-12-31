// Tests of the encoder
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

package dpx

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
dpx gray 101x67 -flags +bitexact = ff92db83
dpx rgb24 354x202 -flags +bitexact = 829b8227
dpx rgba 101x67 -flags +bitexact = 177ed6ac
dpx abgr 354x202 -flags +bitexact = 55468559
dpx gray16le 101x67 -flags +bitexact = a0071bd3
dpx gray16be 354x202 -flags +bitexact = 4a9deca6
dpx rgb48le 101x67 -flags +bitexact = 5b5197d3
dpx rgb48be 354x202 -flags +bitexact = d4195682
dpx rgba64le 101x67 -flags +bitexact = a76fd313
dpx rgba64be 354x202 -flags +bitexact = e4d0adb4
dpx gbrp10le 101x67 -flags +bitexact = 4ec2034e
dpx gbrp10be 354x202 -flags +bitexact = b6808e5d
dpx gbrp12le 101x67 -flags +bitexact = 6ddfbcef
dpx gbrp12be 354x202 -flags +bitexact = 035dc62c
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
dpx gray,rgb24,rgba,abgr,gray16le,gray16be,rgb48le,rgb48be,rgba64le,rgba64be,gbrp10le,gbrp12le -flags +bitexact
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 1) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
dpx rgb24 1x1 = 0
dpx gbrp10le 1x1 = 0
dpx gbrp12le 1x1 = 0`)
}

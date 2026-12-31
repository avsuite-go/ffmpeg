// Tests of the HuffYUV encoders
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

package huffyuv

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
huffyuv yuv422p 354x202 = 9d59d2a5
huffyuv yuv422p 354x202 -pred plane = d22e07ce
huffyuv yuv422p 354x202 -pred median = 1757326d
huffyuv yuv422p 354x202 -flags +ilme -pred median = 8e966af4
huffyuv rgb24 101x67 = cd166e60
huffyuv bgra 101x67 -pred plane = 5bd3667b
ffvhuff yuv420p 354x202 -pred median -flags +ilme = 0b8448e3
ffvhuff yuv420p 354x204 -context 1 = a55473d7
ffvhuff yuv444p 101x67 -pred plane -context 1 = 3cf4f4df
ffvhuff yuv411p 352x20 = ece8f130
ffvhuff yuv410p 352x20 -pred plane = 73af3a1e
ffvhuff gray 101x67 -pred median = 68bff07b
ffvhuff gbrap 101x67 -pred plane = 4b5a7055
ffvhuff yuva420p10le 354x202 -pred median = c8a717b1
ffvhuff yuv422p14le 354x202 -context 1 = 771d8659
ffvhuff gbrp12le 101x67 -pred plane = 9955d3ec
ffvhuff gray16le 101x67 = 58921c3c
ffvhuff yuv444p16le 101x67 -pred median = 42c6ba76
ffvhuff rgb24 101x67 -pred plane = dd180fc2
ffvhuff bgra 101x67 = 1929f3e6
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
huffyuv yuv422p 1x1 = 0
huffyuv yuv422p 1x1 -pred median = 0
huffyuv bgra 1x1 = 0
ffvhuff yuv420p 1x1 -pred median = 0
ffvhuff yuv422p10le 1x1 -pred median = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
ffvhuff yuv444p,gbrp,gbrp9le,gbrp10le,gbrp12le,gbrp14le,gbrp16le,gray,gray16le,yuva444p,gbrap,yuv444p9le,yuv444p10le,yuv444p12le,yuv444p14le,yuv444p16le,yuva444p9le,yuva444p10le,yuva444p16le,rgb24,bgra -pred left -context 0
ffvhuff yuv444p,gbrp,gbrp9le,gbrp10le,gbrp12le,gbrp14le,gbrp16le,gray,gray16le,yuva444p,gbrap,yuv444p9le,yuv444p10le,yuv444p12le,yuv444p14le,yuv444p16le,yuva444p9le,yuva444p10le,yuva444p16le,rgb24,bgra -pred plane -context 1
ffvhuff yuv444p,gbrp,gbrp9le,gbrp10le,gbrp12le,gbrp14le,gbrp16le,gray,gray16le,yuva444p,gbrap,yuv444p9le,yuv444p10le,yuv444p12le,yuv444p14le,yuv444p16le,yuva444p9le,yuva444p10le,yuva444p16le -pred median -context 0
huffyuv rgb24,bgra -pred plane
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

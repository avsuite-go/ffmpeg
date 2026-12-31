// Tests of the MagicYUV encoder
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

package magicyuv

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
magicyuv gbrp 101x67 = 88013f19
magicyuv gbrp 101x67 -pred median -slices 3 = 7f00b571
magicyuv gbrap 101x67 -pred gradient = 216fd604
magicyuv yuv422p 354x202 -pred median = 1043d6db
magicyuv yuv420p 354x202 -slices 5 -pred gradient = 9f6063fc
magicyuv yuv420p 354x202 = 2d6a5d43
magicyuv yuv444p 101x67 -pred gradient = b6b2f683
magicyuv yuva444p 101x67 -pred median = 2ff93889
magicyuv gray 101x67 -slices 8 = 9425a0d0
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
magicyuv gbrp 1x1 = 0
magicyuv yuv420p 1x1 -pred median = 0
magicyuv yuv422p 1x1 -pred gradient = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
magicyuv gbrp,gbrap,yuv444p,yuva444p,gray -pred left -slices 1
magicyuv gbrp,gbrap,yuv444p,yuva444p,gray -pred gradient -slices 3
magicyuv gbrp,gbrap,yuv444p,yuva444p,gray -pred median -slices 2
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

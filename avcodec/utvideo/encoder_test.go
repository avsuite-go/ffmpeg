// Tests of the Ut Video encoder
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

package utvideo

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
utvideo yuv420p 354x202 = f16d1b5c
utvideo yuv420p 354x202 -pred median -slices 7 = 5143bee6
utvideo yuv422p 354x202 -pred none = d1d8f1cd
utvideo yuv422p 354x202 -pred median -slices 101 = 1c057a88
utvideo yuv444p 101x67 -slices 3 = 116af30f
utvideo gbrp 101x67 -pred median = 46140fc5
utvideo gbrap 101x67 -pred left -slices 5 = a19235bf
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
utvideo yuv420p 1x1 = 0
utvideo yuv422p 1x1 -pred median = 0
utvideo gbrp 1x1 = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
utvideo yuv444p,gbrp,gbrap -pred none
utvideo yuv444p,gbrp,gbrap -pred left -slices 3
utvideo yuv444p,gbrp,gbrap -pred median -slices 2
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

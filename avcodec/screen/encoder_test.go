// Tests of the encoders for screen recordings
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

package screen

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
flashsv bgr24 354x202 = 35871bcf
flashsv bgr24 101x67 -g 2 -compression_level 1 = b446b1de
flashsv2 bgr24 354x202 = c13f50fa
flashsv2 bgr24 101x67 -g 2 -q 3 = 64a0d40d
zmbv pal8 354x202 = 0d527e7b
zmbv rgb555le 101x67 -me_range 4 = adb660d6
zmbv rgb565le 101x67 -keyint_min 2 = e5e0b817
zmbv bgr0 354x202 -compression_level 9 = 3cc22f2c
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
flashsv bgr24 1x1 = 0
flashsv2 bgr24 1x1 = 0
zmbv bgr0 1x1 = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
flashsv bgr24
zmbv pal8,rgb555le,rgb565le,bgr0
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

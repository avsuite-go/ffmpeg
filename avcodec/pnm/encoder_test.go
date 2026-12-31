// Tests of the encoders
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

package pnm_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
pgm gray 101x67 = 4e498607
pgm gray16be 354x202 = 422281a7
ppm rgb24 101x67 = a0c8cce7
ppm rgb48be 354x202 = 0f70784a
pbm monow 101x67 = 05bf2a8d
pgmyuv yuv420p 354x202 = f5b5d855
pgmyuv yuv420p16be 354x202 = 75c9c4dd
pfm gbrpf32le 101x67 = f7933c7d
pfm grayf32le 354x202 = 78f76f7e
pfm gbrpf32be 101x67 = 42848ff4
pfm grayf32be 354x202 = 34fc3cb0
phm gbrpf32le 101x67 = 97ec8f4e
phm grayf32le 354x202 = dd1593be
pam rgb24 101x67 = cb759551
pam rgba 354x202 = 433c29ef
pam rgb48be 101x67 = 999eb071
pam rgba64be 354x202 = fcf96a33
pam gray 101x67 = 31ec7ba1
pam ya8 354x202 = 713d4c38
pam gray16be 101x67 = a7e19bf0
pam ya16be 354x202 = ec764d08
pam monob 101x67 = 8a76c525
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
pam rgb24,rgba,gray,ya8,monob
pbm monow
pgm gray
ppm rgb24
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 1) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
pam monob 1x1 = 0
pfm gbrpf32le 1x1 = 0
phm gbrpf32le 1x1 = 0
ppm rgb24 1x1 = 0`)
}

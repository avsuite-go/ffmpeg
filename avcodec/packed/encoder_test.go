// Tests of the encoders for uncompressed video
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

package packed

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
v210 yuv422p10le 354x202 = 64f57a1a
v210 yuv422p 102x67 = aec32029
v210 yuv422p10le 2x2 = e70d7667
r210 gbrp10le 101x67 = cb2d5f83
r10k gbrp10le 101x67 = b2206f8d
avrp gbrp10le 101x67 = 5cda856f
y41p yuv411p 352x20 = e0231d65
yuv4 yuv420p 354x202 = c87eca7d
yuv4 yuv420p 354x201 = ce925110
bitpacked yuv422p10le 354x202 = d4664dac
avui uyvy422 720x486 -strict experimental = 7846b6cb
avui uyvy422 720x576 -strict experimental = ec4434ab
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
v210 yuv422p10le 1x1 = 0
v210 yuv422p 1x1 = 0
r210 gbrp10le 1x1 = 0
avrp gbrp10le 1x1 = 0
bitpacked yuv422p10le 1x1 = 0
yuv4 yuv420p 1x1 = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
r210 gbrp10le
r10k gbrp10le
avrp gbrp10le
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

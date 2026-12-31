// Tests of the VC-2 encoder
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

package dirac

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
vc2 yuv420p 352x208 -b 20000000 = 5b2a6126
vc2 yuv422p10le 352x208 -b 20000000 -wavelet_type 5_3 -tolerance 20 = f4d4b58b
vc2 yuv444p12le 352x208 -b 20000000 -wavelet_type haar -wavelet_depth 3 = f31384d0
vc2 yuv422p 352x208 -b 10000000 -wavelet_type haar_noshift -wavelet_depth 5 = 5a319e2e
vc2 yuv420p10le 352x208 -b 10000000 -qm color -slice_height 8 = 20356f3f
vc2 yuv444p 354x202 -b 10000000 -qm flat -slice_width 64 -slice_height 32 -wavelet_depth 1 = a96f38f6
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
vc2 yuv422p10le 1x1 -b 200000000 = 0
vc2 yuv420p 1x1 -b 50000000 -wavelet_type 5_3 = 0`)
}

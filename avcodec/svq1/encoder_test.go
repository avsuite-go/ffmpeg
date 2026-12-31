// Tests of the Sorenson Video 1 encoder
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

package svq1

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
svq1 yuv410p 352x208 = 1c2f89de
svq1 yuv410p 101x67 -g 0 = ed6bfa65
svq1 yuv410p 96x64 -q 2 = 01b89245
svq1 yuv410p 96x64 -q 12 -g 3 = 2a2a40f3
svq1 yuv410p 96x64 -q 5 -motion-est zero = 7a4a6a07
svq1 yuv410p 96x64 -q 5 -motion-est xone -cmp satd -subcmp sse = 8373a7af
svq1 yuv410p 96x64 -q 5 -dia_size 4 -me_range 8 = b38cde83
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
svq1 yuv410p 1x1 -q 5 = 0
svq1 yuv410p 1x1 -q 5 -g 0 = 0`)
}

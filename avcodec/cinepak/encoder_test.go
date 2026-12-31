// Tests of the Cinepak encoder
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

package cinepak

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
cinepak rgb24 352x200 -g 0 = b24c233d
cinepak gray 100x64 -g 3 -q 1 = e4177f83
cinepak rgb24 160x120 -max_strips 12 -min_strips 2 -strip_number_adaptivity 3 -q 20 = eb62d95f
cinepak rgb24 100x64 -skip_empty_cb 1 -max_extra_cb_iterations 0 -q 0.1 = 57436d82
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
cinepak rgb24 1x1 = 0
cinepak gray 1x1 = 0`)
}

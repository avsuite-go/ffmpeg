// Tests of the ASUS encoders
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

package asv

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
asv1 yuv420p 354x202 = 44df0a3a
asv1 yuv420p 101x67 -q 4 = c0a07120
asv1 yuv420p 96x64 -q 31 = 2369d732
asv2 yuv420p 354x202 = 3c5cab65
asv2 yuv420p 101x67 -q 1 = f0be7545
asv2 yuv420p 96x64 -q 31 = 95fcf94d
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
asv1 yuv420p 1x1 = 0
asv2 yuv420p 1x1 = 0`)
}

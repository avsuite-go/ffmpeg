// Tests of the Snow encoder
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

package snow

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
snow yuv420p 352x208 -q 5 = 5c8d0b7a
snow yuv420p 101x67 -q 5 -g 1 = 6809fa07
snow yuv420p 96x64 -q 0 -pred dwt53 = 49101e20
snow yuv444p 96x64 -q 9 -flags mv4 = 8b665ba3
snow yuv410p 96x64 -q 2 -flags qpel+mv4 -refs 3 = 68ab60d3
snow gray 96x64 -b 200000 = bdaf1e36
snow yuv420p 96x64 -b 100000 -flags mv4+psnr -refs 2 -cmp satd -subcmp satd -mbcmp sse = e65c832f
snow yuv420p 96x64 -q 20 -motion_est iter = 155e74e6
snow yuv420p 96x64 -q 9 -motion_est iter -flags mv4+qpel -iterative_dia_size 2 -intra_penalty 500 -cmp satd = ef64ae1e
snow yuv420p 96x64 -q 9 -memc_only 1 -sc_threshold 1000000 = 195b5de8
snow yuv420p 96x64 -q 9 -no_bitstream 1 = 2c925af3
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 4) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
snow yuv420p 1x1 -q 5 = 0
snow yuv420p 1x1 -q 5 -motion_est iter = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
snow yuv420p,yuv444p,yuv410p -q 0 -pred dwt53
snow yuv420p,yuv444p -q 0 -pred dwt53 -flags mv4+qpel -refs 2
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

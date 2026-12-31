// Tests of the QuickTime Animation encoder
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

package quicktime

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
qtrle rgb24 354x202 = fe5db432
qtrle rgb24 101x67 -g 2 = 75df402a
qtrle argb 101x67 = f333c00d
qtrle rgb555be 101x67 -g 0 = c4531673
qtrle gray 352x202 = 1fd8ab2b
qtrle gray 100x67 -g 2 = 676e2074
rpza rgb555le 352x200 = 1fbcaf09
rpza rgb555le 100x68 -skip_frame_thresh 0 = 1412b7ef
rpza rgb555le 100x68 -skip_frame_thresh 4 -start_one_color_thresh 3 -continue_one_color_thresh 4 = ebef053c
smc pal8 352x200 = bd2d2f7c
smc pal8 100x68 -g 2 = c39bbbd5
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
rpza rgb555le 1x1 = 0
smc pal8 1x1 = 0
qtrle rgb24 1x1 = 0
qtrle argb 1x1 = 0
qtrle gray 1x1 = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
qtrle rgb24,argb
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

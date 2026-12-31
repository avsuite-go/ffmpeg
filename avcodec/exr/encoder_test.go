// Tests of the encoder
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

package exr

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
exr grayf32le 101x67 -format half -compression none = fbbca601
exr grayf32le 354x202 -format half -compression rle = fe5857b2
exr grayf32le 101x67 -format half -compression zip1 = bc41d466
exr grayf32le 354x202 -format half -compression zip16 = bdf210a2
exr grayf32le 354x202 -format float -compression none = 0a3ae9ae
exr grayf32le 101x67 -format float -compression rle = d5f5b640
exr grayf32le 354x202 -format float -compression zip1 = 0604c2c8
exr grayf32le 101x67 -format float -compression zip16 = b492e8f8
exr gbrpf32le 354x202 -format half -compression none = 04d9bf7e
exr gbrpf32le 101x67 -format half -compression rle = fd1cfc8a
exr gbrpf32le 354x202 -format half -compression zip1 = 1ad32789
exr gbrpf32le 101x67 -format half -compression zip16 = 29124467
exr gbrpf32le 101x67 -format float -compression none = 0ffd9673
exr gbrpf32le 354x202 -format float -compression rle = be77e230
exr gbrpf32le 101x67 -format float -compression zip1 = 58d99f9c
exr gbrpf32le 354x202 -format float -compression zip16 = 7b0d040f
exr gbrapf32le 101x67 -format half -compression none = 7ef7bfaa
exr gbrapf32le 354x202 -format half -compression rle = 6e6e2ac3
exr gbrapf32le 101x67 -format half -compression zip1 = c7b87674
exr gbrapf32le 354x202 -format half -compression zip16 = e906922a
exr gbrapf32le 354x202 -format float -compression none = 5506e637
exr gbrapf32le 101x67 -format float -compression rle = 5d295f2d
exr gbrapf32le 354x202 -format float -compression zip1 = 19333b74
exr gbrapf32le 101x67 -format float -compression zip16 = 2dfcbc3a
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
exr grayf32le,gbrpf32le,gbrapf32le -compression none
exr grayf32le,gbrpf32le,gbrapf32le -compression rle
exr grayf32le,gbrpf32le,gbrapf32le -compression zip1
exr grayf32le,gbrpf32le,gbrapf32le -compression zip16
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 1) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
exr gbrpf32le 1x1 -format half -compression none = 0
exr gbrpf32le 1x1 -format half -compression rle = 0
exr gbrpf32le 1x1 -format half -compression zip1 = 0
exr gbrpf32le 1x1 -format half -compression zip16 = 0`)
}

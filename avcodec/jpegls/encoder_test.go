// Tests of the JPEG-LS encoder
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

package jpegls_test

import (
	"testing"

	_ "github.com/avsuite-go/ffmpeg/avcodec/mjpeg" // The decoder.
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
jpegls bgr24 101x67 = fa2cd784
jpegls rgb24 354x202 = 9ff56912
jpegls rgb24 101x67 -pred 1 = 9407217c
jpegls gray 354x202 = 4a09c0d8
jpegls gray 101x67 -pred 2 = ca7590f2
jpegls gray16le 101x67 = 428ca20d
jpegls gray16le 354x202 -pred 1 = f56d8eea
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
jpegls rgb24 1x1 = 0
jpegls gray 1x1 = 0
jpegls gray 1x1 -pred 2 = 0
jpegls gray16le 1x1 = 0`)
}

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
jpegls rgb24,bgr24,gray,gray16le
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 3) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

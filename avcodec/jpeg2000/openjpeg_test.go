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

package jpeg2000

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// libraryEncoders has the encoder of OpenJPEG, its options and the checksums. Refer to [codectest.CheckVideoEncoders].
const libraryEncoders = `
libopenjpeg yuv420p 354x202 = a84c3078
libopenjpeg rgb24 101x67 -format j2k = 4af3c303
libopenjpeg rgba 101x67 -numresolution 3 = 357aaec1
libopenjpeg ya8 101x67 -prog_order rlcp = 3a5cf22e
libopenjpeg gray16le 101x67 -prog_order rpcl = dbcf4366
libopenjpeg rgb48le 101x67 -prog_order pcrl -compression_level 8 = e4efa3fa
libopenjpeg rgba64le 101x67 -prog_order cprl = 3cf693ec
libopenjpeg gbrp10le 101x67 -numresolution 0 = 382998af
libopenjpeg yuva444p16le 101x67 -compression_level 20 -irreversible 1 = caab58a8
libopenjpeg yuv410p 101x67 -compression_level 5 -fixed_quality 1 = c40bfec7
libopenjpeg xyz12le 354x202 -cinema_mode 2k_24 = 2da2052b
libopenjpeg xyz12le 354x202 -profile cinema4k = 3e519d19
`

// TestLibraryEncoder compares the packets with the checksums and with the C version.
func TestLibraryEncoder(t *testing.T) { codectest.CheckVideoEncoders(t, libraryEncoders, 2) }

// BenchmarkLibraryEncoder measures the speed.
func BenchmarkLibraryEncoder(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
libopenjpeg yuv422p 1x1 = 0
libopenjpeg yuv422p 1x1 -irreversible 1 -compression_level 10 = 0`)
}

// Tests of the encoders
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

package still_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
alias_pix bgr24 101x67 = 11a6c892
alias_pix gray 354x202 = 2047307f
bmp bgra 101x67 = 78ff19df
bmp bgr24 354x202 = e4a6e753
bmp rgb565le 101x67 = 7c74ae0e
bmp rgb555le 354x202 = 4a1ba95b
bmp rgb444le 101x67 = 787c93e2
bmp rgb8 354x202 = 23fb6cb7
bmp bgr8 101x67 = 777e9282
bmp rgb4_byte 354x202 = 8e37f57b
bmp bgr4_byte 101x67 = 5f33a4cf
bmp gray 354x202 = 0c5c40c3
bmp pal8 101x67 = 248c7b86
bmp monob 354x202 = e4f30ed7
fits gbrap16be 101x67 = 46f07531
fits gbrp16be 354x202 = 44cb702d
fits gbrp 101x67 = fd5aeafb
fits gbrap 354x202 = 4da56186
fits gray16be 101x67 = 906519ca
fits gray 354x202 = fee2fa4a
hdr gbrpf32le 101x67 = 2cc66f79
pcx rgb24 101x67 = 6d4fb418
pcx rgb8 354x202 = de3bff91
pcx bgr8 101x67 = df3e40fc
pcx rgb4_byte 354x202 = e6fef46a
pcx bgr4_byte 101x67 = 105fa798
pcx gray 354x202 = 3b0c0be3
pcx pal8 101x67 = 6e22ea5b
pcx monob 354x202 = 9249bd30
qoi rgba 101x67 = e3656548
qoi rgb24 354x202 = 5eacb998
sgi rgb24 101x67 = f6434af4
sgi rgb24 101x67 -rle 0 = a5e310f1
sgi rgba 354x202 = 4e9a3136
sgi rgba 354x202 -rle 0 = 6b9be745
sgi rgb48le 101x67 = 265c4ef9
sgi rgb48le 101x67 -rle 0 = 81ff1f34
sgi rgb48be 354x202 = e45c7961
sgi rgb48be 354x202 -rle 0 = bd15ec5e
sgi rgba64le 101x67 = 5ab39325
sgi rgba64le 101x67 -rle 0 = 38591ff4
sgi rgba64be 354x202 = 910339d9
sgi rgba64be 354x202 -rle 0 = 22478f2b
sgi gray16le 101x67 = 02a8b210
sgi gray16le 101x67 -rle 0 = 035334fa
sgi gray16be 354x202 = 60f09fa6
sgi gray16be 354x202 -rle 0 = 7371ce2b
sgi gray 101x67 = 9eb49992
sgi gray 101x67 -rle 0 = a693eaa2
sunrast bgr24 101x67 = 953014ae
sunrast bgr24 101x67 -rle 0 = 8b87137c
sunrast pal8 354x202 = 7de1772b
sunrast pal8 354x202 -rle 0 = 0ef37006
sunrast gray 101x67 = cda2d156
sunrast gray 101x67 -rle 0 = 74291026
sunrast monow 354x202 = 8d71557e
sunrast monow 354x202 -rle 0 = caad4962
targa bgr24 101x67 = 827f31fc
targa bgr24 101x67 -rle 0 = 827f31fc
targa bgra 354x202 = bae4e973
targa bgra 354x202 -rle 0 = bae4e973
targa rgb555le 101x67 = 17a04e38
targa rgb555le 101x67 -rle 0 = 17a04e38
targa gray 354x202 = 679eaf87
targa gray 354x202 -rle 0 = 679eaf87
targa pal8 101x67 = 3d88e3e9
targa pal8 101x67 -rle 0 = c199c008
wbmp monob 101x67 = 1dcbc6c2
xbm monow 101x67 = 080845ec
xface monow 48x48 = e371820b
xwd bgra 101x67 = 87a67ac0
xwd rgba 354x202 = 2af7cc21
xwd argb 101x67 = ef586167
xwd abgr 354x202 = 61593f64
xwd rgb24 101x67 = be052f4e
xwd bgr24 354x202 = f311307d
xwd rgb565be 101x67 = 0639aa01
xwd rgb565le 354x202 = 7fa4b412
xwd bgr565be 101x67 = c4a19ac1
xwd bgr565le 354x202 = 8e86ab68
xwd rgb555be 101x67 = e1c7bfbd
xwd rgb555le 354x202 = b315a08b
xwd bgr555be 101x67 = 7a5797f2
xwd bgr555le 354x202 = 0995515a
xwd rgb8 101x67 = 39ee72ea
xwd bgr8 354x202 = fc69947b
xwd rgb4_byte 101x67 = df0fa50c
xwd bgr4_byte 354x202 = de83ea36
xwd pal8 101x67 = e1ed8d44
xwd gray 354x202 = 966a9943
xwd monow 101x67 = c2ad5447
vbn rgba 352x200 = 59436674
vbn rgba 100x64 -format dxt1 = f3d84197
vbn rgb24 100x67 -format raw = 7a843a88
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// lossless has the formats and the options in which the pixels do not change. Refer to [codectest.CheckLossless].
const lossless = `
alias_pix bgr24,gray
bmp bgr24,rgb565le,pal8
pcx rgb24,pal8
qoi rgba,rgb24
sgi rgb24,rgba,rgb48be,rgba64be,gray16be,gray
sgi rgb24,rgba,rgb48be,rgba64be,gray16be,gray -rle 0
sunrast bgr24,pal8,monow
sunrast bgr24,pal8,monow -rle 0
targa bgr24,bgra,gray,pal8
targa bgr24,bgra,gray,pal8 -rle 0
wbmp monob
xbm monow
xwd rgb24,bgr24,rgb565be,rgb565le,bgr565be,bgr565le,pal8,gray,monow
`

// TestLossless decodes the packets.
func TestLossless(t *testing.T) { codectest.CheckLossless(t, lossless, 1) }

// FuzzEncoders encodes pictures with any bytes.
func FuzzEncoders(f *testing.F) { codectest.FuzzLossless(f, lossless) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
bmp bgr24 1x1 = 0
fits gray16be 1x1 = 0
hdr gbrpf32le 1x1 = 0
pcx rgb24 1x1 = 0
qoi rgb24 1x1 = 0
sgi rgb24 1x1 = 0
sgi rgb48le 1x1 = 0
sunrast bgr24 1x1 = 0
targa bgr24 1x1 = 0
xbm monow 1x1 = 0`)
}

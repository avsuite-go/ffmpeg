// WBMP image encoder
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

// Ported to Go from libavcodec/wbmpenc.c in FFmpeg 9.1.

package still

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "wbmp", LongName: "WBMP (Wireless Application Protocol Bitmap) image"},
		picture.Formats(avutil.PixelFormatMONOBLACK), picture.Writer(writeWBMP).Open)
}

// writeWBMP writes a WBMP file. Refer to [picture.Writer].
func writeWBMP(out []byte, f *avutil.Frame) ([]byte, error) {
	size := (f.Width + 7) / 8
	out = appendWBMPNumber(appendWBMPNumber(append(out, 0, 0), uint32(f.Width)), uint32(f.Height))
	return picture.AppendRows(out, f, size, size, false), nil
}

// appendWBMPNumber writes a number. Each byte has 7 bits of it, and the high bit tells that there are more bytes.
//
// Parameters:
//   - out: the function appends the bytes to it.
//   - number: the number.
func appendWBMPNumber(out []byte, number uint32) []byte {
	shift := 0
	for number>>shift > 0x7F {
		shift += 7
	}
	for ; shift > 0; shift -= 7 {
		out = append(out, 0x80|byte(number>>shift))
	}
	return append(out, byte(number&0x7F))
}

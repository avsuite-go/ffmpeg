// FITS image encoder
// Copyright (c) 2017 Paras Chadha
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

// Ported to Go from libavcodec/fitsenc.c in FFmpeg 9.1.

package still

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "fits", LongName: "Flexible Image Transport System"}, picture.Formats(
		avutil.PixelFormatGBRAP16BE, avutil.PixelFormatGBRP16BE, avutil.PixelFormatGBRP, avutil.PixelFormatGBRAP, avutil.PixelFormatGRAY16BE,
		avutil.PixelFormatGRAY8,
	), picture.Writer(writeFITS).Open)
}

// writeFITS writes the values of the pixels. The muxer writes the header. Refer to [picture.Writer].
func writeFITS(out []byte, f *avutil.Frame) ([]byte, error) {
	const unit = 2880 // The size of the data is a multiple of this number.
	d, start := f.PixelFormat.Descriptor(), len(out)
	size := d.Component[0].Depth / 8 * f.Width
	for _, c := range d.Component[:d.Components] {
		for y := f.Height - 1; y >= 0; y-- {
			at := len(out)
			out = append(out, picture.Row(f, c.Plane, y)[:size]...)
			if c.Depth == 16 {
				for i := at; i < len(out); i += 2 {
					out[i] ^= 0x80 // The format has values with a sign. The header has the number to add.
				}
			}
		}
	}
	return append(out, make([]byte, (unit-(len(out)-start)%unit)%unit)...), nil
}

// MSP pictures (Microsoft Paint, version 2)
// Copyright (c) 2020 Peter Ross (pross@xvid.org)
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

// Ported to Go from libavcodec/msp2dec.c in FFmpeg 9.1.

package still

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// readMSP reads the image of a Microsoft Paint file. The size comes from the file format. Refer to [picture.Function].
func readMSP(b *picture.Base, data []byte) (*avutil.Frame, error) {
	height := b.Stream.Height
	if len(data) <= 2*height {
		return nil, picture.Invalid("size of the image")
	}
	b.Stream.PixelFormat = avutil.PixelFormatMONOBLACK
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	sizes, rows := bitio.NewBytes(data[:2*height]), bitio.NewBytes(data[2*height:])
	for y := range height {
		row := picture.Row(f, 0, y)[:(b.Stream.Width+7)/8]
		size := int(sizes.Little16())
		if size == 0 {
			picture.Repeat(row, []byte{0xFF})
			continue
		}
		r := bitio.NewBytes(rows.Next(size))
		for r.Left() > 0 && len(row) > 0 {
			count := int(r.Byte())
			if count > 0 {
				copy(row, r.Next(count))
			} else {
				// A zero starts a run.
				count = int(r.Byte())
				picture.Repeat(row[:min(count, len(row))], []byte{r.Byte()})
			}
			row = row[min(count, len(row)):]
		}
	}
	return f, nil
}

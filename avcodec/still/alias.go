// PIX pictures of Alias/Wavefront
// Copyright (C) 2014 Vittorio Giovara <vittorio.giovara@gmail.com>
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

// Ported to Go from libavcodec/aliaspixdec.c in FFmpeg 9.1.

package still

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// readAlias reads an Alias PIX file. Each run has the number of pixels and one pixel. Refer to [picture.Function].
func readAlias(b *picture.Base, data []byte) (*avutil.Frame, error) {
	r := bitio.NewBytes(data)
	if r.Left() < 10 {
		return nil, picture.Invalid("size of the header")
	}
	width, height := int(r.Big16()), int(r.Big16())
	r.Skip(4) // The position.
	pixelSize := 0
	switch r.Big16() {
	case 24:
		b.Stream.PixelFormat, pixelSize = avutil.PixelFormatBGR24, 3
	case 8:
		b.Stream.PixelFormat, pixelSize = avutil.PixelFormatGRAY8, 1
	default:
		return nil, picture.Invalid("number of bits")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	if r.Left() < width*height/255 {
		return nil, picture.Invalid("size of the image")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	for y := range height {
		for row := picture.Row(f, 0, y)[:width*pixelSize]; len(row) > 0; {
			size := int(r.Byte()) * pixelSize
			if size == 0 || size > len(row) {
				f.Release()
				return nil, picture.Invalid("size of a run")
			}
			var pixel [3]byte
			r.Read(pixel[:pixelSize])
			picture.Repeat(row[:size], pixel[:pixelSize])
			row = row[size:]
		}
	}
	if r.Left() > 0 {
		f.Release()
		return nil, picture.Invalid("size of the file")
	}
	return f, nil
}

// PTX pictures (V.Flash)
// Copyright (c) 2007 Ivo van Poorten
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

// Ported to Go from libavcodec/ptx.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// readPTX reads a picture of the V.Flash game console. Refer to [picture.Function].
func readPTX(b *picture.Base, data []byte) (*avutil.Frame, error) {
	if len(data) < 14 {
		return nil, picture.Invalid("size of the header")
	}
	number := func(at int) int { return int(binary.LittleEndian.Uint16(data[at:])) }
	start, width, height, pixelSize := number(0), number(8), number(10), number(12)>>3
	if pixelSize != 2 {
		return nil, picture.Unsupported("number of bits")
	}
	b.Stream.PixelFormat = avutil.PixelFormatBGR555LE
	size := width * pixelSize
	if len(data) < start+size {
		return nil, picture.Invalid("size of the image")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	r := bitio.NewBytes(data[start:])
	for y := 0; y < height && r.Left() >= size; y++ {
		r.Read(picture.Row(f, 0, y)[:size])
	}
	return f, nil
}

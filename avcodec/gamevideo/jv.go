// Bitmap Brothers JV video decoder
// Copyright (c) 2011 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/jvdec.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// bitmapBrothers decodes the videos of games from "The Bitmap Brothers".
type bitmapBrothers struct{ screen }

func init() {
	register("jv", "jv", "Bitmap Brothers JV video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if (stream.Width|stream.Height)&7 != 0 {
			return nil, picture.Invalid("size of the picture")
		}
		return &bitmapBrothers{newScreen(stream)}, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *bitmapBrothers) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const headerSize = 5
	if len(packet.Data) <= headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	r := bitio.NewBytes(packet.Data)
	size, kind := int(r.Little32()), r.Byte()
	if size > r.Left() {
		return nil, picture.Invalid("size of the picture data")
	}
	if size != 0 {
		switch kind {
		case 0, 1:
			if len(d.pixels)/64 > 4*size {
				return nil, picture.Invalid("size of the picture data")
			}
			bits := bitio.NewReader(r.Next(size))
			for y := 0; y < d.Stream.Height; y += 8 {
				for x := 0; x < d.Stream.Width; x += 8 {
					d.readBlock(&bits, y*d.Stream.Width+x, 8)
				}
			}
		case 2:
			fill(d.pixels, r.Byte())
		default:
			return nil, picture.Unsupported("type of picture")
		}
	}
	if r.Left() >= len(d.palette)*3 {
		for i := range d.palette {
			d.palette[i] = sixBits(r.Big24())
		}
	}
	if size == 0 {
		return nil, nil
	}
	return d.show()
}

// readBlock reads a square block. A block can have four smaller blocks.
//
// Parameters:
//   - r: the data.
//   - at: the position of the block.
//   - size: the number of rows: 8, 4 or 2.
func (d *bitmapBrothers) readBlock(r *bitio.Reader, at, size int) {
	const (
		keep      = 0
		oneColor  = 1
		twoColors = 2
		parts     = 3
	)
	stride := d.Stream.Width
	switch r.Bits(2) {
	case oneColor:
		color := byte(r.Bits(8))
		for y := range size {
			fill(d.pixels[at+y*stride:][:size], color)
		}
	case twoColors:
		colors := [2]byte{byte(r.Bits(8)), byte(r.Bits(8))}
		// The rows go up in a large block. In a block of 4 rows, the two pairs of rows go up.
		order := [...]int{2: 0, 4: 2, 8: 7}[size]
		for y := range size {
			row := d.pixels[at+(y^order)*stride:][:size]
			for x := range row {
				row[x] = colors[r.Bit()]
			}
		}
	case parts:
		half := size / 2
		for i := range 4 {
			if part := at + i>>1*half*stride + i&1*half; half == 1 {
				d.pixels[part] = byte(r.Bits(8))
			} else {
				d.readBlock(r, part, half)
			}
		}
	}
}

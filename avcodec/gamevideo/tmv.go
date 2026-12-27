// 8088flex TMV decoder
// Copyright (c) 2009 Daniel Verkamp <daniel at drv.nu>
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

// Ported to Go from libavcodec/tmv.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/cga"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/pcfont"
)

// textMode decodes the videos of the program "8088flex". They have the characters and the colors for the text mode of a CGA card.
type textMode struct{ screen }

func init() {
	register("tmv", "tmv", "8088flex TMV", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		d := &textMode{newScreen(stream)}
		copy(d.palette[:], cga.Palette[:])
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *textMode) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const size = 8 // The number of rows and columns in a character.
	columns, rows := d.Stream.Width/size, d.Stream.Height/size
	data := packet.Data
	if len(data) < 2*columns*rows {
		return nil, picture.Invalid("size of the packet")
	}
	for y := range rows {
		for x := range columns {
			colors := data[1]
			pcfont.CGA.Draw(d.pixels[y*size*d.Stream.Width+x*size:], d.Stream.Width, data[0], colors&15, colors>>4)
			data = data[2:]
		}
	}
	return d.show()
}

// RL2 video decoder
// Copyright (C) 2008 Sascha Sommer (saschasommer@freenet.de)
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

// Ported to Go from libavcodec/rl2.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// rl2 decodes the videos of the game "Voyeur". A picture can have a background, and it does not depend on other pictures.
type rl2 struct {
	screen
	first      int    // The position of the first pixel that the packets have.
	background []byte // The background, or nil.
}

func init() {
	const width, height = 320, 200
	register("rl2", "rl2", "RL2 video", width, height, func(stream *avcodec.Parameters) (picture.Reader, error) {
		const headerSize = 6 + 256*3
		header := stream.Extradata
		if len(header) < headerSize {
			return nil, picture.Invalid("size of the header")
		}
		d := &rl2{screen: newScreen(stream), first: int(binary.LittleEndian.Uint16(header))}
		if d.first >= len(d.pixels) {
			return nil, picture.Invalid("position of the first pixel")
		}
		r := bitio.NewBytes(header[headerSize-len(d.palette)*3:])
		for i := range d.palette {
			d.palette[i] = r.Big24() | picture.Opaque
		}
		if r.Left() > 0 {
			background := make([]byte, len(d.pixels))
			d.readRuns(background, r)
			d.background = background
		}
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *rl2) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	clear(d.pixels)
	copy(d.pixels, d.background)
	d.readRuns(d.pixels[d.first:], bitio.NewBytes(packet.Data))
	return d.show()
}

// readRuns reads runs of equal pixels. If there is a background, a run with the color 0 does not change it.
//
// Parameters:
//   - dst: the pixels.
//   - r: the data.
func (d *rl2) readRuns(dst []byte, r bitio.Bytes) {
	for r.Left() > 0 && len(dst) > 0 {
		color, count := r.Byte(), 1
		if color >= 0x80 {
			color &= 0x7F
			if count = int(r.Byte()); count == 0 {
				return
			}
		}
		count = min(count, len(dst))
		if d.background == nil {
			fill(dst[:count], color)
		} else if color != 0 {
			fill(dst[:count], color|0x80)
		}
		dst = dst[count:]
	}
}

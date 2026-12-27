// Psygnosis YOP video decoder
// Copyright (C) 2010 Mohamed Naufal Basheer <naufal11@gmail.com>
// Copyright (C) 2009 Thomas P. Higdon <thomas.p.higdon@gmail.com>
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

// Ported to Go from libavcodec/yop.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// yopColors gives the number of the color for three pixels of a block. The first pixel always has the first color.
var yopColors = [15][3]byte{
	{1, 2, 3}, {1, 2, 0}, {1, 2, 1}, {1, 2, 2}, {1, 0, 2}, {1, 0, 0}, {1, 0, 1}, {1, 1, 2},
	{0, 1, 2}, {0, 1, 0}, {1, 1, 0}, {0, 1, 1}, {0, 0, 1}, {0, 0, 0}, {1, 1, 1},
}

// yopVectors gives the horizontal and the vertical distance to a block that a command copies.
var yopVectors = [16][2]int{
	{-4, -4}, {-2, -4}, {0, -4}, {2, -4}, {-4, -2}, {-4, 0}, {-3, -3}, {-1, -3},
	{1, -3}, {3, -3}, {-3, -1}, {-2, -2}, {0, -2}, {2, -2}, {4, -2}, {-2, 0},
}

// psygnosis decodes the videos of games from Psygnosis. A block has two rows and two columns.
type psygnosis struct {
	screen
	colors    int    // The number of colors in a palette.
	first     [2]int // The number of the first color in the palette, for even and odd packets.
	isStarted bool   // There was a correct picture.
}

func init() {
	register("yop", "yop", "Psygnosis YOP Video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if (stream.Width|stream.Height)&1 != 0 {
			return nil, picture.Invalid("size of the picture")
		}
		if len(stream.Extradata) < 3 {
			return nil, picture.Invalid("size of the header")
		}
		d := &psygnosis{screen: newPaddedScreen(stream, avutil.PixelFormatPAL8, 1), colors: int(stream.Extradata[0])}
		for i := range d.first {
			if d.first[i] = int(stream.Extradata[1+i]); d.first[i]+d.colors > len(d.palette) {
				return nil, picture.Invalid("size of the palette")
			}
		}
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *psygnosis) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 4
		isCopy     = 15
	)
	r := bitio.NewBytes(packet.Data)
	if r.Left() < headerSize+3*d.colors {
		return nil, picture.Invalid("size of the packet")
	}
	if !d.isStarted {
		d.palette = [256]uint32{}
	}
	number := r.Byte()
	if number > 1 {
		return nil, picture.Invalid("number of the picture")
	}
	r.Skip(headerSize - 1)
	for i := range d.colors {
		d.palette[d.first[number]+i] = sixBits(r.Big24())
	}
	// Each byte with commands has two commands. The data of the first command comes before the second command.
	var commands byte
	hasCommand := false
	next := func() byte {
		if hasCommand = !hasCommand; hasCommand {
			commands = r.Byte()
			return commands >> 4
		}
		return commands & 15
	}
	for y := 0; y < d.Stream.Height; y += 2 {
		for x := 0; x < d.Stream.Width; x += 2 {
			if r.Left() == 0 {
				return nil, picture.Invalid("size of the packet")
			}
			at := y*d.stride + x
			top, bottom := d.pixels[at:][:2], d.pixels[at+d.stride:][:2]
			if command := next(); command != isCopy {
				numbers := yopColors[command]
				colors := r.Next(int(max(numbers[0], numbers[1], numbers[2])) + 1)
				if len(colors) <= int(max(numbers[0], numbers[1], numbers[2])) {
					return nil, picture.Invalid("size of the packet")
				}
				top[0], top[1], bottom[0], bottom[1] = colors[0], colors[numbers[0]], colors[numbers[1]], colors[numbers[2]]
				continue
			}
			vector := yopVectors[next()]
			from := at + vector[1]*d.stride + vector[0]
			if from < 0 {
				return nil, picture.Invalid("position of a block")
			}
			copy(top, d.pixels[from:])
			copy(bottom, d.pixels[from+d.stride:])
		}
	}
	d.isStarted = true
	return d.show()
}

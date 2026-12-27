// American Laser Games MM video decoder
// Copyright (c) 2006,2008 Peter Ross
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

// Ported to Go from libavcodec/mmvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// laserGames decodes the videos of games from "American Laser Games".
type laserGames struct{ screen }

func init() {
	register("mmvideo", "mmvideo", "American Laser Games MM Video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if (stream.Width|stream.Height)&1 != 0 {
			return nil, picture.Invalid("size of the picture")
		}
		return &laserGames{newScreen(stream)}, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *laserGames) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize   = 6
		plain        = 0x02
		change       = 0x05
		complete     = 0x08
		completeWide = 0x0C // Each pixel has two columns.
		changeWide   = 0x0D
		completeBig  = 0x0E // Each pixel has two rows and two columns.
		changeBig    = 0x0F
		newPalette   = 0x31
	)
	if len(packet.Data) < headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	r := bitio.NewBytes(packet.Data)
	kind := r.Little16()
	r.Skip(headerSize - 2)
	isCorrect := false
	switch kind {
	case plain:
		if isCorrect = r.Left() >= len(d.pixels); isCorrect {
			r.Read(d.pixels)
		}
	case newPalette:
		first, count := int(r.Little16()), int(r.Little16())
		for i := range count {
			d.palette[(first+i)%len(d.palette)] = r.Big24()<<2 | picture.Opaque
		}
		return nil, nil
	case complete:
		isCorrect = d.readRuns(&r, 1, 1)
	case completeWide:
		isCorrect = d.readRuns(&r, 2, 1)
	case completeBig:
		isCorrect = d.readRuns(&r, 2, 2)
	case change:
		isCorrect = d.readChanges(&r, 1, 1)
	case changeWide:
		isCorrect = d.readChanges(&r, 2, 1)
	case changeBig:
		isCorrect = d.readChanges(&r, 2, 2)
	}
	if !isCorrect {
		return nil, picture.Invalid("data of the picture")
	}
	return d.show()
}

// draw draws a rectangle with one color. The part of it that is below the picture has no effect.
//
// Parameters:
//   - x, y: the position.
//   - width, height: the size.
//   - color: the color.
func (d *laserGames) draw(x, y, width, height int, color byte) {
	for i := y; i < min(y+height, d.Stream.Height); i++ {
		fill(d.row(i)[x:][:width], color)
	}
}

// readRuns reads runs of equal pixels. The pixels with the color 0 do not change. It returns false if a run is too long.
//
// Parameters:
//   - r: the data.
//   - width, height: the size of a pixel.
func (d *laserGames) readRuns(r *bitio.Bytes, width, height int) bool {
	for x, y := 0, 0; r.Left() > 0 && y < d.Stream.Height; {
		color, count := r.Byte(), 1
		if color < 0x80 {
			count, color = int(color)+2, r.Byte()
		}
		count *= width
		if count > d.Stream.Width-x {
			return false
		}
		if color != 0 {
			d.draw(x, y, count, height, color)
		}
		if x += count; x >= d.Stream.Width {
			x, y = 0, y+height
		}
	}
	return true
}

// readChanges reads the pixels that change. It returns false if the data is too short.
//
// Parameters:
//   - r: the data. The commands and the flags for the pixels are first, then the colors.
//   - width, height: the size of a pixel.
func (d *laserGames) readChanges(r *bitio.Bytes, width, height int) bool {
	size := int(r.Little16())
	if r.Left() < size {
		return false
	}
	colors, end := bitio.NewBytes(r.Rest()[size:]), r.Position()+size
	for y := 0; r.Position() < end; {
		command, x := int(r.Byte()), int(r.Byte())
		count := command & 0x7F
		x += command & 0x80 << 1
		if count == 0 {
			y += x // The command goes to a different row.
			continue
		}
		if y+height > d.Stream.Height {
			break
		}
		for range count {
			flags := r.Byte()
			for i := 0; i < 8 && x+width <= d.Stream.Width; i++ {
				if flags<<i&0x80 != 0 {
					d.draw(x, y, width, height, colors.Byte())
				}
				x += width
			}
		}
		y += height
	}
	return true
}

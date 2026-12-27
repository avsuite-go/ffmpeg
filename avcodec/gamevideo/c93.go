// Interplay C93 decoder
// Copyright (c) 2007 Anssi Hannula <anssi.hannula@gmail.com>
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

// Ported to Go from libavcodec/c93.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the sizes in a picture of the game "Cyberia".
const (
	c93Width  = 320
	c93Height = 192
)

// c93 decodes the videos of the game "Cyberia". It has two screens, and it draws each picture on the screen that is not visible.
type c93 struct {
	screen        // The screen for the next picture.
	other  screen // The screen with the last picture.
	isUsed bool   // There is a last picture.
}

func init() {
	register("c93", "c93", "Interplay C93", c93Width, c93Height, func(stream *avcodec.Parameters) (picture.Reader, error) {
		return &c93{screen: newScreen(stream), other: newScreen(stream)}, nil
	})
}

// copyBlock copies a square from a different position. It returns false if the position is not correct.
//
// Parameters:
//   - at: the position on the screen.
//   - src: the pixels to copy.
//   - offset: the position in src. A block that goes out on the right side comes in again on the left side of the same row.
//   - size: the number of pixels on each side.
func (d *c93) copyBlock(at int, src []byte, offset, size int) bool {
	x, y := offset%c93Width, offset/c93Width
	if y+size > c93Height {
		return false
	}
	width := min(size, c93Width-x)
	for i := range size {
		copy(d.pixels[at+i*c93Width+width:][:size-width], src[(y+i)*c93Width:])
	}
	for i := range size {
		copy(d.pixels[at+i*c93Width:][:width], src[(y+i)*c93Width+x:])
	}
	return true
}

// draw draws a rectangle with some colors.
//
// Parameters:
//   - at: the position on the screen.
//   - width, height: the size.
//   - colors: the colors. There are two or four.
//   - bits: the number of the color for each pixel, from the low bits to the high bits.
func (d *c93) draw(at, width, height int, colors []byte, bits uint32) {
	size := len(colors) / 2 // The number of bits for each pixel.
	for y := range height {
		row := d.pixels[at+y*c93Width:][:width]
		for x := range row {
			row[x] = colors[bits&(1<<size-1)]
			bits >>= size
		}
	}
}

// ReadPicture implements [picture.Reader].
func (d *c93) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		hasPalette = 1
		isFirst    = 2
		blockSize  = 8
	)
	defer func() { d.screen, d.other, d.isUsed = d.other, d.screen, true }()
	r := bitio.NewBytes(packet.Data)
	flags := r.Byte()
	kinds := byte(0) // The types of the next two blocks.
	for y := 0; y < c93Height; y += blockSize {
		for x := 0; x < c93Width; x += blockSize {
			if kinds == 0 {
				kinds = r.Byte()
			}
			if !d.readBlock(kinds&15, x, y, &r) {
				return nil, picture.Invalid("block")
			}
			kinds >>= 4
		}
	}
	if flags&hasPalette != 0 {
		for i := range d.palette {
			d.palette[i] = r.Big24() | picture.Opaque
		}
	} else if d.isUsed {
		d.palette = d.other.palette
	}
	return d.showAs(flags&isFirst != 0)
}

// readBlock reads a block with 8 rows and 8 columns. It returns false if the data is not correct.
//
// Parameters:
//   - kind: the type of the block.
//   - x, y: the position.
//   - r: the data.
func (d *c93) readBlock(kind byte, x, y int, r *bitio.Bytes) bool {
	const (
		copyLast   = 0x02 // Pixels from the last picture.
		copyLast4  = 0x06 // Four blocks from the last picture.
		copyNew4   = 0x07 // Four blocks from this picture.
		twoColors  = 0x08 // Two colors for each row.
		twoColors4 = 0x0A // Two colors for each of four blocks.
		groups4    = 0x0B // One color for each pair of rows and one color for each pair of columns, for each of four blocks.
		colors4    = 0x0D // Four colors for each of four blocks.
		keep       = 0x0E // The pixels do not change.
		plain      = 0x0F // New pixels.
	)
	at := y*c93Width + x
	switch kind {
	case copyLast:
		offset := int(r.Little16())
		return !d.isUsed || d.copyBlock(at, d.other.pixels, offset, 8)
	case twoColors:
		if r.Left() < 2 {
			return false
		}
		colors := r.Next(2)
		for i := range 8 {
			d.draw(at+i*c93Width, 8, 1, colors, uint32(r.Byte()))
		}
		return true
	case keep:
		return true
	case plain:
		for i := range 8 {
			r.Read(d.pixels[at+i*c93Width:][:8])
		}
		return true
	case copyLast4, copyNew4, twoColors4, groups4, colors4:
	default:
		return false
	}
	for i := range 4 {
		left, top := x+i&1*4, y+i>>1*4
		at := top*c93Width + left
		size := 4 // The number of colors.
		switch kind {
		case copyLast4, copyNew4:
			offset, src := int(r.Little16()), d.pixels
			if kind == copyLast4 {
				if !d.isUsed {
					continue
				}
				src = d.other.pixels
			} else if distance := abs(offset%c93Width - left); offset/c93Width == top && (distance < 4 || distance > c93Width-4) {
				return false
			}
			if !d.copyBlock(at, src, offset, 4) {
				return false
			}
			continue
		case twoColors4:
			size = 2
		}
		if r.Left() < size {
			return false
		}
		switch colors := r.Next(size); kind {
		case twoColors4:
			d.draw(at, 4, 4, colors, uint32(r.Little16()))
		case colors4:
			d.draw(at, 4, 4, colors, r.Little32())
		case groups4:
			bits := uint32(r.Little16())
			for j := range 8 {
				// Each pair of pixels has the color of the rows and the color of the columns.
				d.draw(at+j/2*c93Width+j%2*2, 2, 1, []byte{colors[j/4*3], colors[j%2+1]}, bits>>(2*j))
			}
		}
	}
	return true
}

// abs returns the absolute value.
//
// Parameters:
//   - v: the value.
func abs(v int) int { return max(v, -v) }

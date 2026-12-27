// Amazing Studio PAF video decoder
// Copyright (c) 2012 Paul B Mahol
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

// Ported to Go from libavcodec/pafvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// amazingStudio decodes the videos of games from "Amazing Studio". It has four pages, and each picture goes to the next page.
type amazingStudio struct {
	screen
	pages   [4][]byte // The number of rows is a multiple of 256.
	current int
}

func init() {
	register("paf_video", "paf_video", "Amazing Studio Packed Animation File Video", 0, 0,
		func(stream *avcodec.Parameters) (picture.Reader, error) {
			if (stream.Width|stream.Height)&3 != 0 {
				return nil, picture.Invalid("size of the picture")
			}
			height := (stream.Height + 255) &^ 255
			if err := avutil.CheckImageSize(stream.Width, height); err != nil {
				return nil, err
			}
			d := &amazingStudio{screen: newScreen(stream)}
			for i := range d.pages {
				d.pages[i] = make([]byte, stream.Width*height)
			}
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *amazingStudio) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		types      = 0x0F
		isAligned  = 0x10
		isKey      = 0x20
		hasPalette = 0x40
		blocks     = 0
		plain      = 1
		copyPage   = 2
		runs       = 4
	)
	if len(packet.Data) < 2 {
		return nil, picture.Invalid("size of the packet")
	}
	r := bitio.NewBytes(packet.Data)
	flags := r.Byte()
	kind := flags & types
	if kind > runs || kind == copyPage+1 {
		return nil, picture.Unsupported("type of compression")
	}
	// The usual limit of FFmpeg for damaged pictures is 95 percent.
	if size := len(d.pixels) / 32; kind == blocks && size-r.Left() > size*95/100 {
		return nil, picture.Invalid("size of the packet")
	}
	if flags&isKey != 0 {
		d.palette, d.current = [256]uint32{}, 0
	}
	if flags&hasPalette != 0 {
		first, count := int(r.Byte()), int(r.Byte())+1
		if first+count > len(d.palette) || r.Left() < 3*count {
			return nil, picture.Invalid("size of the palette")
		}
		for i := range count {
			color := r.Big24()
			d.palette[first+i] = sixBits(color) | color>>4&0x0C0C0C
		}
	}
	if flags&isKey != 0 {
		for _, page := range d.pages {
			clear(page)
		}
	}
	page, isCorrect := d.pages[d.current], true
	switch kind {
	case blocks:
		isCorrect = d.readTiles(&r, flags&isAligned != 0) && d.copyTiles(&r) && d.readChanges(&r)
	case plain:
		r.Skip(2)
		if isCorrect = r.Left() >= len(d.pixels); isCorrect {
			r.Read(page[:len(d.pixels)])
		}
	case copyPage:
		number := int(r.Byte())
		if isCorrect = number < len(d.pages); isCorrect {
			copy(page, d.pages[number])
		}
	case runs:
		r.Skip(2)
		isCorrect = readPAFRuns(&r, page[:len(d.pixels)])
	}
	if !isCorrect {
		return nil, picture.Invalid("data of the picture")
	}
	copy(d.pixels, page)
	d.current = (d.current + 1) % len(d.pages)
	return d.showAs(flags&isKey != 0)
}

// readPAFRuns reads pixels, or runs of equal pixels. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - dst: the pixels.
func readPAFRuns(r *bitio.Bytes, dst []byte) bool {
	for len(dst) > 0 {
		if r.Left() < 2 {
			return false
		}
		code := int(int8(r.Byte()))
		count := abs(code) + 1
		if count > len(dst) {
			return false
		}
		if code < 0 {
			fill(dst[:count], r.Byte())
		} else {
			r.Read(dst[:count])
		}
		dst = dst[count:]
	}
	return true
}

// readPosition reads a position. The result is a page, the position on it, and the column.
//
// Parameters:
//   - r: the data.
func (d *amazingStudio) readPosition(r *bitio.Bytes) (page, at, column int) {
	v := int(r.Big16())
	column = v & 0x7F * 2
	return v >> 14, v>>7&0x7F*2*d.Stream.Width + column, column
}

// isTile tells if a block of 4 rows and 4 columns is in a page.
//
// Parameters:
//   - at: the position of the block.
func (d *amazingStudio) isTile(at int) bool { return at+3*d.Stream.Width+4 <= len(d.pages[0]) }

// nextTile returns the position of the next block. A row of blocks always has 64 blocks.
//
// Parameters:
//   - at: the position of the current block.
//   - number: the number of the next block.
func (d *amazingStudio) nextTile(at, number int) int {
	if number&0x3F == 0 {
		at += 3 * d.Stream.Width
	}
	return at + 4
}

// readTiles reads new blocks for all pages. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - isAligned: the data starts at a multiple of 4 bytes.
func (d *amazingStudio) readTiles(r *bitio.Bytes, isAligned bool) bool {
	groups := r.Byte()
	if groups != 0 && isAligned {
		r.Skip(-r.Position() & 3)
	}
	for range groups {
		number, at, column := d.readPosition(r)
		page := d.pages[number]
		first := column & 0x7F * 2 // The number of the first block, for the length of the row.
		count := int(r.Little16())
		if r.Left() < count*16 {
			return false
		}
		for i := range max(count, 1) {
			if !d.isTile(at) {
				return false
			}
			for y := range 4 {
				r.Read(page[at+y*d.Stream.Width:][:4])
			}
			at = d.nextTile(at, first+i+1)
		}
	}
	return true
}

// copyTiles copies all blocks of the current page from positions on the pages. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *amazingStudio) copyTiles(r *bitio.Bytes) bool {
	width, page := d.Stream.Width, d.pages[d.current]
	for i, at := 0, 0; i < len(d.pixels)/16; i++ {
		number, from, _ := d.readPosition(r)
		if !d.isTile(from) || !d.isTile(at) || r.Left() < 4 {
			return false
		}
		for y := range 4 {
			copy(page[at+y*width:][:4], d.pages[number][from+y*width:])
		}
		at = d.nextTile(at, i+1)
	}
	return true
}

// pafCommands has the commands for each type of change in a block. Refer to [amazingStudio.change].
var pafCommands = [16]string{
	"", "\x02", "\x05\x07", "\x05", "\x06", "\x05\x07\x05\x07", "\x05\x07\x05", "\x05\x07\x06",
	"\x05\x05", "\x03", "\x06\x06", "\x02\x04", "\x02\x04\x05\x07", "\x02\x04\x05", "\x02\x04\x06", "\x02\x04\x05\x07\x05\x07",
}

// readChanges reads the pixels that change after the copy. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data. The types of the changes are first, then the other data.
func (d *amazingStudio) readChanges(r *bitio.Bytes) bool {
	size := int(r.Little16())
	r.Skip(2)
	if r.Left() < size {
		return false
	}
	types := bitio.NewBytes(r.Rest())
	r.Skip(size)
	c := pafChange{amazingStudio: d, Bytes: r}
	for y := 0; y < d.Stream.Height; y += 4 {
		for x := 0; x < d.Stream.Width; x += 4 {
			if types.Position() > size {
				return false
			}
			kind := types.PeekByte()
			if x&4 == 0 {
				kind >>= 4
			} else {
				types.Skip(1)
			}
			for _, command := range []byte(pafCommands[kind&15]) {
				if !c.change(y*d.Stream.Width+x, command) {
					return false
				}
			}
		}
	}
	return true
}

// pafChange has the values that a command can use again.
type pafChange struct {
	*amazingStudio
	*bitio.Bytes
	color    byte
	page, at int // The position to copy from.
}

// change does one command. It changes some pixels in two rows of a block. It returns false if the data is not correct.
//
// Parameters:
//   - at: the position of the block.
//   - command: the command.
func (c *pafChange) change(at int, command byte) bool {
	const (
		colorTop    = 2 // A new color for the first two rows.
		colorBottom = 3 // A new color for the last two rows.
		sameColor   = 4 // The same color for the last two rows.
		copyTop     = 5 // Pixels from a new position for the first two rows.
		copyBottom  = 6
		sameCopy    = 7 // Pixels from the same position for the last two rows.
	)
	width := c.Stream.Width
	offset := 2 * width
	if command == colorTop || command == copyTop {
		offset = 0
	}
	at += offset
	from := c.pages[c.current]
	switch command {
	case colorTop, colorBottom:
		c.color = c.Byte()
	case copyTop, copyBottom:
		c.page, c.at, _ = c.readPosition(c.Bytes)
	}
	isCopy := command >= copyTop
	if isCopy {
		if c.at+offset+width+4 > len(from) {
			return false
		}
		from = c.pages[c.page][c.at+offset:]
	}
	page, mask := c.pages[c.current][at:], c.Byte()
	// The order is important if the two positions overlap: each column has its two rows, then the next column follows.
	for i := range 8 {
		column, row := i>>1, i&1
		if mask<<(4*row+column)&0x80 == 0 {
			continue
		}
		position := row*width + column
		if isCopy {
			page[position] = from[position]
		} else {
			page[position] = c.color
		}
	}
	return true
}

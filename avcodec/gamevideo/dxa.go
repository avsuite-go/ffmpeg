// ScummVM DXA decoder
// Copyright (c) 2007 Konstantin Shishkov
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

// Ported to Go from libavcodec/dxa.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/inflate"
)

// dxa decodes the videos of "The Feeble Files" and of other games that ScummVM can play.
type dxa struct {
	screen
	last   []byte // The pixels of the last picture, or nil.
	stream inflate.Decoder
	data   []byte // The data after the decompression, with some zero bytes after it.
}

func init() {
	register("dxa", "dxa", "Feeble Files/ScummVM DXA", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if stream.Width%4 != 0 || stream.Height%4 != 0 {
			return nil, picture.Unsupported("size of the picture")
		}
		return &dxa{screen: newScreen(stream), data: make([]byte, 2*stream.Width*stream.Height+dxaPadding)}, nil
	})
}

// dxaPadding is the number of bytes that a block can read after the end of the data.
const dxaPadding = 16

// ReadPicture implements [picture.Reader].
func (d *dxa) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		keep       = -1
		complete   = 2
		change     = 3
		complete4  = 4 // The same as complete, but the packet has no data.
		change5    = 5
		blocks12   = 12
		blocks13   = 13
		paletteTag = "CMAP"
		keepTag    = "NULL"
	)
	r := bitio.NewBytes(packet.Data)
	if len(packet.Data) >= 4 && string(packet.Data[:4]) == paletteTag {
		r.Skip(4)
		for i := range d.palette {
			d.palette[i] = r.Big24() | picture.Opaque
		}
	}
	kind := keep
	if string(r.Next(4)) != keepTag {
		kind = int(r.Byte())
	}
	size := len(d.data) - dxaPadding
	if kind != complete4 && kind != keep {
		r.Skip(4)
		var err error
		if size, err = d.stream.Whole(d.data[:size], r.Rest()); err != nil {
			return nil, picture.Invalid("compressed data")
		}
		clear(d.data[size:][:dxaPadding])
	}
	switch kind {
	case keep:
		if d.last != nil {
			copy(d.pixels, d.last)
		} else {
			clear(d.pixels)
		}
	case complete, complete4:
		copy(d.pixels, d.data)
	case change, change5:
		if d.last == nil {
			return nil, picture.Invalid("first picture")
		}
		for i, v := range d.last {
			d.pixels[i] = d.data[i] ^ v
		}
	case blocks12, blocks13:
		if d.last == nil {
			return nil, picture.Invalid("first picture")
		}
		clear(d.pixels)
		d.readBlocks(size)
	default:
		return nil, picture.Invalid("type of compression")
	}
	f, err := d.showAs(kind == complete || kind == complete4 || kind == keep && d.last == nil)
	if err != nil {
		return nil, err
	}
	if d.last == nil {
		d.last = make([]byte, len(d.pixels))
	}
	d.pixels, d.last = d.last, d.pixels
	return f, nil
}

// dxaBlocks has the parts of the data for the pictures with blocks. The padding after the data is sufficient for one block.
type dxaBlocks struct {
	*dxa
	codes, colors, vectors, masks []byte
	x, y                          int // The position of the block.
}

// readBlocks reads a picture with blocks of 4 rows and 4 columns. If the data is not correct, the last blocks stay black.
//
// Parameters:
//   - size: the number of bytes in the data.
func (d *dxa) readBlocks(size int) {
	const headerSize = 12
	count := len(d.pixels) / 16
	colorSize, vectorSize := int(binary.BigEndian.Uint32(d.data)), int(binary.BigEndian.Uint32(d.data[4:]))
	// The C version uses the sum of the two sizes as a number with 32 bits.
	if headerSize+count+colorSize+vectorSize > size {
		return
	}
	data := d.data[headerSize:]
	b := dxaBlocks{dxa: d, codes: data, colors: data[count:]}
	b.vectors = b.colors[colorSize:]
	b.masks = b.vectors[vectorSize:]
	// The bytes after the start of each part are more than the padding if the start is in the data.
	after := len(d.data) - size
	for b.y = 0; b.y < d.Stream.Height; b.y += 4 {
		for b.x = 0; b.x < d.Stream.Width; b.x += 4 {
			if min(len(b.colors), len(b.vectors), len(b.masks)) < after || !b.read() {
				return
			}
		}
	}
}

// next removes a byte from the start of a part of the data.
//
// Parameters:
//   - data: the part.
func next(data *[]byte) byte {
	v := (*data)[0]
	*data = (*data)[1:]
	return v
}

// move reads a vector and copies pixels from the last picture. It returns false if the vector is not correct.
//
// Parameters:
//   - x, y: the position.
//   - size: the number of rows and columns.
func (b *dxaBlocks) move(x, y, size int) bool {
	v := int(next(&b.vectors))
	moveX, moveY := v>>4, v&15
	if moveX >= 8 {
		moveX = 8 - moveX
	}
	if moveY >= 8 {
		moveY = 8 - moveY
	}
	moveX, moveY = moveX+x, moveY+y
	if moveX < 0 || moveX > b.Stream.Width-size || moveY < 0 || moveY > b.Stream.Height-size {
		return false
	}
	b.copy(x, y, moveX, moveY, size)
	return true
}

// copy copies pixels from the last picture.
//
// Parameters:
//   - x, y: the position.
//   - fromX, fromY: the position in the last picture.
//   - size: the number of rows and columns.
func (b *dxaBlocks) copy(x, y, fromX, fromY, size int) {
	for i := range size {
		copy(b.row(y + i)[x:][:size], b.last[(fromY+i)*b.Stream.Width+fromX:])
	}
}

// read reads one block. It returns false if the data is not correct.
func (b *dxaBlocks) read() bool {
	const (
		keep       = 0
		change     = 1
		oneColor   = 2
		plain      = 3
		move       = 4
		keep5      = 5
		parts      = 8
		halfChange = 10 // There are 6 types, for different positions of the 8 pixels that can change.
		two        = 32 // Two colors.
		three      = 33 // Three colors, and the next type is four colors.
		four       = 34
	)
	kind := next(&b.codes)
	switch kind {
	case keep, keep5:
		b.copy(b.x, b.y, b.x, b.y, 4)
	case move:
		return b.move(b.x, b.y, 4)
	case oneColor:
		color := next(&b.colors)
		for i := range 4 {
			fill(b.row(b.y + i)[b.x:][:4], color)
		}
	case plain:
		for i := range 4 {
			copy(b.row(b.y + i)[b.x:][:4], b.colors[4*i:])
		}
		b.colors = b.colors[16:]
	case change, halfChange, halfChange + 1, halfChange + 2, halfChange + 3, halfChange + 4, halfChange + 5:
		mask := uint32(next(&b.masks))
		if kind == change {
			mask = mask<<8 | uint32(next(&b.masks))
		} else {
			first := [6]uint{0, 8, 8, 8, 4, 4}[kind-halfChange]
			second := [6]uint{0, 0, 8, 4, 0, 4}[kind-halfChange]
			mask = mask&0xF0<<first | mask&0x0F<<second
		}
		b.copy(b.x, b.y, b.x, b.y, 4)
		for i := range 16 {
			if mask<<i&0x8000 != 0 {
				b.row(b.y + i/4)[b.x+i%4] = next(&b.colors)
			}
		}
	case two, three, four:
		var mask uint32
		bits, count := 1, 2
		if kind == two {
			mask = uint32(binary.BigEndian.Uint16(b.masks))
		} else {
			mask = binary.BigEndian.Uint32(b.masks)
			bits, count = 2, int(kind)-30
		}
		b.masks = b.masks[2*bits:]
		for i := range 16 {
			b.row(b.y + i/4)[b.x+i%4] = b.colors[mask>>(bits*i)&(1<<bits-1)]
		}
		b.colors = b.colors[count:]
	case parts:
		return b.readParts()
	default:
		return false
	}
	return true
}

// readParts reads a block that has four parts with 2 rows and 2 columns. It returns false if the data is not correct.
func (b *dxaBlocks) readParts() bool {
	const (
		keep     = 0
		oneColor = 1
		move     = 2
		plain    = 3
	)
	kinds := next(&b.masks)
	for i := range 4 {
		x, y := b.x+i&1*2, b.y+i&2
		switch kinds >> (6 - 2*i) & 3 {
		case keep:
			b.copy(x, y, x, y, 2)
		case oneColor:
			color := next(&b.colors)
			fill(b.row(y)[x:][:2], color)
			fill(b.row(y + 1)[x:][:2], color)
		case move:
			if !b.move(x, y, 2) {
				return false
			}
		case plain:
			copy(b.row(y)[x:][:2], b.colors)
			copy(b.row(y + 1)[x:][:2], b.colors[2:])
			b.colors = b.colors[4:]
		}
	}
	return true
}

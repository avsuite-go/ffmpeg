// Karl Morton video decoder
// Copyright (c) 2006 Konstantin Shishkov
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

// Ported to Go from libavcodec/kmvc.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the sizes of the pages of [karlMorton].
const (
	kmvcWidth  = 320
	kmvcHeight = 200
)

// karlMorton decodes the videos of the game "Worms". The picture is a part of a page.
type karlMorton struct {
	screen
	page, last []byte // The current page and the page before it.
	colors     int    // The number of colors in a new palette.
}

func init() {
	register("kmvc", "kmvc", "Karl Morton's video codec", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		const (
			headerSize    = 12
			defaultColors = 127
		)
		if stream.Width > kmvcWidth || stream.Height > kmvcHeight {
			return nil, picture.Unsupported("size of the picture")
		}
		d := &karlMorton{screen: newScreen(stream), colors: defaultColors}
		d.page, d.last = make([]byte, kmvcWidth*kmvcHeight), make([]byte, kmvcWidth*kmvcHeight)
		header := stream.Extradata
		if len(header) >= headerSize {
			if d.colors = int(binary.LittleEndian.Uint16(header[10:])); d.colors >= len(d.palette) {
				return nil, picture.Invalid("size of the palette")
			}
		}
		hasPalette := len(header) == headerSize+4*len(d.palette)
		for i := range d.palette {
			if d.palette[i] = uint32(i)*0x010101 | picture.Opaque; hasPalette {
				d.palette[i] = binary.LittleEndian.Uint32(header[headerSize+4*i:])
			}
		}
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *karlMorton) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		isKey         = 0x80
		hasPalette    = 0x40
		methods       = 0x0F
		keep          = 0
		keepPixels    = 1
		complete      = 3
		change        = 4
		blockSize     = 8
		paletteChange = 127 // This is not a size. It shows that the packet changes a part of the palette.
	)
	picture.UpdatePalette(&d.palette, packet)
	r := bitio.NewBytes(packet.Data)
	header := r.Byte()
	if r.PeekByte() == paletteChange {
		r.Skip(3)
		for i := range paletteChange {
			d.palette[i+int(header&0x81)] = r.Big24() | picture.Opaque
			r.Skip(1)
		}
		r.Seek(max(r.Position()-paletteChange*4-3, 0))
	}
	if header&hasPalette != 0 {
		for i := range d.colors {
			d.palette[i+1] = r.Big24() | picture.Opaque
		}
	}
	if size := r.Byte(); size != blockSize && size != paletteChange {
		return nil, picture.Invalid("size of the blocks")
	}
	// An error in the blocks is not an error of the picture. The other blocks stay black.
	clear(d.page)
	switch header & methods {
	case keep, keepPixels:
		copy(d.page, d.last)
	case complete, change:
		b := kmvcBlocks{Bytes: &r, dst: d.page, src: d.page, sign: -1}
		if header&methods == change {
			b.src, b.sign, b.isChange = d.last, 1, true
		}
		b.bits = uint32(r.Byte()) | 1<<8
		b.read(d.Stream.Width, d.Stream.Height)
	default:
		return nil, picture.Unsupported("method of compression")
	}
	for y := range d.Stream.Height {
		copy(d.row(y), d.page[y*kmvcWidth:])
	}
	d.page, d.last = d.last, d.page
	return d.showAs(header&isKey != 0)
}

// kmvcBlocks reads the blocks of a picture. The bytes with flags are between the other data.
type kmvcBlocks struct {
	*bitio.Bytes
	bits     uint32 // The next flags, from bit 7 to bit 0. The bits before them show how many are left.
	dst, src []byte // The page, and the page that the vectors refer to.
	sign     int    // The sign of the vectors.
	isChange bool   // The picture has only the differences.
}

// flag reads one flag. The next byte with flags comes immediately after the last flag.
func (b *kmvcBlocks) flag() bool {
	v := b.bits&0x80 != 0
	b.bits <<= 1
	// Bit 8 goes up to bit 16 after 8 flags.
	if b.bits&(1<<16) != 0 {
		b.bits = uint32(b.Byte()) | 1<<8
	}
	return v
}

// read reads all blocks, until the data is not correct.
//
// Parameters:
//   - width, height: the size of the picture.
func (b *kmvcBlocks) read(width, height int) {
	for y := 0; y < height; y += 8 {
		for x := 0; x < width; x += 8 {
			at := y*kmvcWidth + x
			if !b.isChange && b.Left() == 0 {
				return
			}
			switch {
			case b.flag():
				if b.isChange && b.Left() == 0 || !b.readParts(at, 4) {
					return
				}
			case b.isChange && b.flag():
				b.move(at, at, 8)
			default:
				if b.isChange && b.Left() == 0 {
					return
				}
				b.fill(at, 8)
			}
		}
	}
}

// fill reads a color and draws a block.
//
// Parameters:
//   - at: the position.
//   - size: the number of rows and columns.
func (b *kmvcBlocks) fill(at, size int) {
	color := b.Byte()
	for y := range size {
		fill(b.dst[at+y*kmvcWidth:][:size], color)
	}
}

// move copies a block. If the two blocks overlap, the pixels repeat.
//
// Parameters:
//   - at, from: the positions of the new block and of the initial block.
//   - size: the number of rows and columns.
func (b *kmvcBlocks) move(at, from, size int) {
	for y := range size {
		dst, src := b.dst[at+y*kmvcWidth:][:size], b.src[from+y*kmvcWidth:][:size]
		for x := range dst {
			dst[x] = src[x]
		}
	}
}

// readParts reads the four parts of a block. It returns false if a vector is not correct.
//
// Parameters:
//   - at: the position of the block.
//   - size: the number of rows and columns of a part.
func (b *kmvcBlocks) readParts(at, size int) bool {
	for i := range 4 {
		part := at + i>>1*size*kmvcWidth + i&1*size
		switch {
		case size == 1:
			b.dst[part] = b.Byte()
		case b.flag():
			if !b.readParts(part, size/2) {
				return false
			}
		case b.flag():
			vector := int(b.Byte())
			x, y := vector&15, vector>>4
			if b.isChange {
				x, y = x-8, y-8
			}
			from := part + b.sign*(y*kmvcWidth+x)
			if from < 0 || from > kmvcWidth*(kmvcHeight-size+1)-size {
				return false
			}
			b.move(part, from, size)
		default:
			b.fill(part, size)
		}
	}
	return true
}

// Electronic Arts TGV video decoder
// Copyright (c) 2007-2008 Peter Ross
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

// Ported to Go from libavcodec/eatgv.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// tgv decodes the videos of older games from Electronic Arts. A key picture has compressed pixels. The other pictures have blocks of
// 4x4 pixels, which come from the last picture or from the packet.
type tgv struct {
	screen
	key    []byte // The pixels of the last key picture.
	last   []byte // The pixels of the last picture.
	isOpen bool   // There is a last picture.
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "tgv", Name: "eatgv", LongName: "Electronic Arts TGV video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &tgv{screen: screen{Base: picture.NewBase(stream)}}
			d.Stream.PixelFormat = avutil.PixelFormatPAL8
			d.start(0, 0)
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err == nil {
				d.start(stream.Width, stream.Height)
			}
			return d, nil
		})
}

// start clears the memory when the size changes.
//
// Parameters:
//   - width, height: the new size.
func (d *tgv) start(width, height int) {
	size := width * height
	d.SetSize(width, height)
	d.stride, d.isOpen = width, false
	d.pixels, d.key, d.last = make([]byte, size), make([]byte, size), make([]byte, size)
}

// ReadPicture implements [picture.Reader].
func (d *tgv) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const keyPicture = 'k' | 'V'<<8 | 'G'<<16 | 'T'<<24
	r := bitio.NewBytes(packet.Data)
	if r.Left() < 8 {
		return nil, picture.Invalid("size of the packet")
	}
	isKey := r.Little32() == keyPicture
	r.Skip(4)
	if isKey {
		if err := d.readHeader(&r); err != nil {
			return nil, err
		}
		if !unpackRef(d.key, &r) {
			return nil, picture.Invalid("size of the packet")
		}
		copy(d.pixels, d.key)
	} else {
		if err := avutil.CheckImageSize(d.Stream.Width, d.Stream.Height); err != nil {
			return nil, err
		}
		if !d.isOpen {
			return nil, nil
		}
		clear(d.pixels)
		if !d.readBlocks(&r) {
			return nil, picture.Invalid("size of the packet")
		}
	}
	f, err := d.showAs(isKey)
	d.isOpen = true
	d.pixels, d.last = d.last, d.pixels
	return f, err
}

// readHeader reads the size and the palette of a key picture.
//
// Parameters:
//   - r: the packet.
func (d *tgv) readHeader(r *bitio.Bytes) error {
	if r.Left() < 12 {
		return picture.Invalid("size of the packet")
	}
	width, height := int(r.Little16()), int(r.Little16())
	if width != d.Stream.Width || height != d.Stream.Height {
		if err := avutil.CheckImageSize(width, height); err != nil {
			d.start(0, 0)
			return err
		}
		d.start(width, height)
	}
	r.Skip(2)
	colors := int(r.Little16())
	r.Skip(4)
	for i := range min(colors, len(d.palette), r.Left()/3) {
		d.palette[i] = picture.Opaque | r.Big24()
	}
	if r.Left() < 5 {
		return picture.Invalid("size of the packet")
	}
	return nil
}

// unpackRef decompresses a key picture. The commands are the same as for [unpackXan], but there is a header with the size. It returns
// false if there is no header.
//
// Parameters:
//   - dst: the pixels. If the data ends too early, the last pixels do not change.
//   - r: the data.
func unpackRef(dst []byte, r *bitio.Bytes) bool {
	if skip := 2; r.PeekByte()&1 != 0 {
		r.Skip(skip + 3)
	} else {
		r.Skip(skip)
	}
	if r.Left() < 3 {
		return false
	}
	for at, left := 0, int(r.Big24()); left > 0 && at < len(dst); {
		c := readXanCommand(r)
		if !c.isCorrect || c.size > r.Left() {
			break
		}
		size := min(c.size, len(dst)-at)
		r.Read(dst[at:][:size])
		if at += size; at < c.back {
			break
		}
		count := min(c.count, len(dst)-at)
		repeat(dst, at, c.back, count)
		at += count
		left -= c.size + c.count
	}
	return true
}

// readBlocks reads a picture with blocks. It returns false if the packet is too short.
//
// Parameters:
//   - r: the packet.
func (d *tgv) readBlocks(r *bitio.Bytes) bool {
	const (
		blockSize  = 4
		pixels     = blockSize * blockSize
		vectorBits = 10
		packedSize = 8  // The number of bytes in a compressed block: four colors, and two bits for each pixel.
		mostBits   = 25 // The C version cannot read more bits together.
	)
	if r.Left() < 12 {
		return false
	}
	vectors, plain, packed, bits := int(r.Little16()), int(r.Little16()), int(r.Little16()), int(r.Little16())
	r.Skip(4)
	vectorSize := (vectors*2*vectorBits + 31) / 32 * 4
	if bits == 0 || bits > mostBits || r.Left() < vectorSize+pixels*plain+packedSize*packed {
		return false
	}
	v := bitio.NewLittleReader(r.Next(vectorSize))
	moves := make([][2]int, vectors)
	for i := range moves {
		for j := range moves[i] {
			moves[i][j] = int(int32(v.Bits(vectorBits)) << (32 - vectorBits) >> (32 - vectorBits))
		}
	}
	blocks := append([]byte(nil), r.Next(pixels*plain)...)
	for range packed {
		colors, numbers := r.Next(4), r.Little32()
		for i := range pixels {
			blocks = append(blocks, colors[numbers>>(2*(pixels-1-i))&3])
		}
	}
	width, height := d.Stream.Width, d.Stream.Height
	columns, rows := width/blockSize, height/blockSize
	if 8*r.Left() < bits*columns*rows {
		return false
	}
	numbers := bitio.NewLittleReader(r.Rest())
	for i := range columns * rows {
		x, y := i%columns*blockSize, i/columns*blockSize
		number := int(numbers.Bits(bits))
		src, stride := blocks, blockSize
		if number < vectors {
			fromX, fromY := x+moves[number][0], y+moves[number][1]
			if fromX < 0 || fromX+blockSize > width || fromY < 0 || fromY+blockSize > height {
				continue
			}
			src, stride = d.last[fromY*width+fromX:], width
		} else if number -= vectors; number < plain+packed {
			src = blocks[number*pixels:]
		} else {
			continue
		}
		for row := range blockSize {
			copy(d.pixels[(y+row)*width+x:][:blockSize], src[row*stride:])
		}
	}
	return true
}

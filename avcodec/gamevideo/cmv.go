// Electronic Arts CMV decoder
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

// Ported to Go from libavcodec/eacmv.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// cmv decodes the videos of games from Electronic Arts. A block of 4 rows and 4 columns comes from one of the last two pictures.
type cmv struct {
	screen
	last      [2][]byte // The last picture and the picture before it, or nil.
	hasHeader bool
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "cmv", Name: "eacmv", LongName: "Electronic Arts CMV video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &cmv{screen: screen{Base: picture.NewBase(stream)}}
			d.Stream.PixelFormat = avutil.PixelFormatPAL8
			return d, nil
		})
}

// readHeader reads the size of the pictures and the palette.
//
// Parameters:
//   - data: the header.
func (d *cmv) readHeader(data []byte) error {
	const headerSize = 16
	if len(data) < headerSize {
		return picture.Invalid("size of the header")
	}
	field := func(at int) int { return int(binary.LittleEndian.Uint16(data[at:])) }
	if width, height := field(4), field(6); !d.hasHeader || width != d.Stream.Width || height != d.Stream.Height {
		d.hasHeader, d.last = false, [2][]byte{}
		if err := d.SetSize(width, height); err != nil {
			return err
		}
		d.hasHeader, d.pixels, d.stride = true, make([]byte, width*height), width
	}
	if rate := field(10); rate > 0 {
		d.Stream.FrameRate = avutil.Rational{Num: rate, Den: 1}
	}
	first, count := field(12), field(14)
	r := bitio.NewBytes(data[headerSize:])
	for i := first; i < min(first+count, len(d.palette)) && r.Left() >= 3; i++ {
		d.palette[i] = r.Big24() | picture.Opaque
	}
	return nil
}

// ReadPicture implements [picture.Reader].
func (d *cmv) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const chunkHeader = 8 // The type and the size.
	data := packet.Data
	if len(data) < chunkHeader {
		return nil, picture.Invalid("size of the packet")
	}
	if tag := string(data[:4]); tag == "MVIh" || tag == "hIVM" {
		size := int(binary.LittleEndian.Uint32(data[4:]))
		if err := d.readHeader(data[chunkHeader:]); err != nil {
			return nil, err
		}
		if size > len(data)-chunkHeader {
			return nil, picture.Invalid("size of the header")
		}
		data = data[size:]
	}
	if !d.hasHeader {
		return nil, picture.Invalid("header")
	}
	data = data[chunkHeader:]
	isChange := len(data) > 0 && data[0]&1 != 0
	// The usual limit of FFmpeg for damaged pictures is 95 percent.
	if !isChange && len(data) < len(d.pixels)*5/100 {
		return nil, picture.Invalid("size of the picture")
	}
	data = data[min(2, len(data)):]
	clear(d.pixels)
	if isChange {
		d.readChanges(data)
	} else {
		copy(d.pixels, data[:min(len(data), len(d.pixels))/d.Stream.Width*d.Stream.Width])
	}
	f, err := d.showAs(!isChange)
	if err != nil {
		return nil, err
	}
	old := d.last[1]
	if old == nil {
		old = make([]byte, len(d.pixels))
	}
	d.last[0], d.last[1], d.pixels = d.pixels, d.last[0], old
	return f, nil
}

// readChanges reads the blocks. Each block has a vector for the last picture. The vector 0xFF shows that there is one more byte, with a
// vector for the picture before the last one, or with the start of new pixels.
//
// Parameters:
//   - data: the vectors for the last picture, then the other data.
func (d *cmv) readChanges(data []byte) {
	const other, blockSize = 0xFF, 16
	width, height := d.Stream.Width, d.Stream.Height
	r := bitio.NewBytes(data)
	r.Skip(width * height / blockSize)
	i := 0
	for y := 0; y+4 <= height; y += 4 {
		for x := 0; x+4 <= width && i < len(data); x += 4 {
			vector, last := data[i], d.last[0]
			i++
			if vector == other {
				if r.Left() == 0 {
					continue
				}
				if vector = r.Byte(); vector == other && r.Left() >= blockSize {
					for j := range 4 {
						r.Read(d.row(y + j)[x:][:4])
					}
					continue
				}
				last = d.last[1]
			}
			if last != nil {
				d.move(last, x, y, int(vector&15)-7, int(vector>>4)-7)
			}
		}
	}
}

// move copies a block from a different picture. The pixels outside that picture are black.
//
// Parameters:
//   - src: the picture.
//   - x, y: the position of the block.
//   - moveX, moveY: the vector.
func (d *cmv) move(src []byte, x, y, moveX, moveY int) {
	width, height := d.Stream.Width, d.Stream.Height
	for i := y; i < y+4; i++ {
		row := d.row(i)
		for j := x; j < x+4; j++ {
			if fromX, fromY := j+moveX, i+moveY; fromX >= 0 && fromX < width && fromY >= 0 && fromY < height {
				row[j] = src[fromY*width+fromX]
			}
		}
	}
}

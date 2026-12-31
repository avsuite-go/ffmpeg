// Simple video codecs of capture cards
// Copyright (c) 2003 Alex Beregszaszi
// Copyright (C) 2003 The FFmpeg project
// Copyright (c) 2004 Konstantin Shishkov
// Copyright (c) 2003 Michael Niedermayer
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

// Ported to Go from libavcodec/cljrdec.c and libavcodec/aura.c and libavcodec/cyuv.c and libavcodec/xl.c and libavcodec/vcr1.c in FFmpeg 9.1.

// Package capturecard decodes the simple video formats of old capture cards and graphics workstations. It also encodes
// Cirrus Logic AccuPak. All pictures are independent.
//
// Most of these formats keep the difference between a sample and the sample on its left. A small table gives the size of the difference.
package capturecard

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// reader is a decoder in which all packets are independent.
type reader struct {
	picture.Base
	read picture.Function
}

// ReadPicture implements [picture.Reader].
func (r *reader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	return r.read(&r.Base, packet.Data)
}

// register adds a decoder.
//
// Parameters:
//   - name: the name.
//   - longName: the description.
//   - format: the pixel format.
//   - columns, rows: the size of a picture must be a multiple of these numbers.
//   - read: the function that decodes a packet.
func register(name, longName string, format avutil.PixelFormat, columns, rows int, read picture.Function) {
	id := avcodec.ID(name)
	if name == "xl" {
		id = "vixl"
	}
	picture.Register(avcodec.Descriptor{ID: id, Name: name, LongName: longName},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			if stream.Width%columns != 0 || stream.Height%rows != 0 {
				return nil, picture.Invalid("size of the picture")
			}
			r := &reader{Base: picture.NewBase(stream), read: read}
			if format != avutil.PixelNone {
				r.Stream.PixelFormat = format
			}
			return r, nil
		})
}

func init() {
	register("cljr", "Cirrus Logic AccuPak", avutil.PixelFormatYUV411P, 1, 1, readAccuPak)
	register("aura", "Auravision AURA", avutil.PixelNone, 4, 1, func(b *picture.Base, data []byte) (*avutil.Frame, error) {
		return readCreative(b, data, 16, 32)
	})
	register("cyuv", "Creative YUV (CYUV)", avutil.PixelNone, 4, 1, func(b *picture.Base, data []byte) (*avutil.Frame, error) {
		return readCreative(b, data, 0, 16)
	})
	register("aura2", "Auravision Aura 2", avutil.PixelFormatYUV422P, 4, 1, readAura2)
	register("xl", "Miro VideoXL", avutil.PixelFormatYUV411P, 4, 1, readVideoXL)
	register("vcr1", "ATI VCR1", avutil.PixelFormatYUV410P, 8, 4, readVCR1)
}

// readAccuPak reads 4 pixels from each 32 bits. Refer to [picture.Function].
func readAccuPak(b *picture.Base, data []byte) (*avutil.Frame, error) {
	if b.Stream.Width <= 0 || b.Stream.Height <= 0 || len(data)/b.Stream.Height < b.Stream.Width {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	src := bitio.NewBytes(data)
	for y := range f.Height {
		luma, u, v := picture.Row(f, 0, y)[:f.Width], picture.Row(f, 1, y), picture.Row(f, 2, y)
		for x := 0; x < len(luma); x += 4 {
			word := src.Big32()
			var group [4]uint8
			for i := range group {
				group[i] = uint8(word >> (12 + 5*i) & 31 * 33 >> 2)
			}
			copy(luma[x:], group[:])
			u[x/4], v[x/4] = uint8(word>>6&63<<2), uint8(word&63<<2)
		}
	}
	return f, nil
}

// headerSize is the size of the three tables at the start of an Auravision or Creative picture. Each table has 16 differences.
const headerSize = 48

// readCreative reads groups of 4 pixels from 3 bytes. A picture of the correct size can also be UYVY without compression.
//
// Parameters:
//   - b: the decoder.
//   - data: the packet.
//   - first, second: the position of the table for the first component, and of the table for the second one. The table for the third
//     component is at position 32.
func readCreative(b *picture.Base, data []byte, first, second int) (*avutil.Frame, error) {
	width, height := b.Stream.Width, b.Stream.Height
	size, raw := width/4*3, 2*width
	switch len(data) {
	case headerSize + size*height:
		b.Stream.PixelFormat = avutil.PixelFormatYUV411P
	case raw * height:
		b.Stream.PixelFormat = avutil.PixelFormatUYVY422
	default:
		return nil, picture.Invalid("size of the packet")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	if b.Stream.PixelFormat == avutil.PixelFormatUYVY422 {
		for y := range height {
			copy(picture.Row(f, 0, height-1-y), data[raw*y:][:raw])
		}
		return f, nil
	}
	lumaTable, uTable, vTable := (*[16]uint8)(data[first:]), (*[16]uint8)(data[second:]), (*[16]uint8)(data[32:])
	for y := range height {
		src := data[headerSize+size*y:][:size]
		luma, u, v := picture.Row(f, 0, y)[:width], picture.Row(f, 1, y)[:width/4], picture.Row(f, 2, y)[:width/4]
		var last, lastU, lastV uint8
		for x := range u {
			group, out := src[3*x:3*x+3], luma[4*x:4*x+4]
			if x == 0 {
				last, lastU, lastV = group[0]<<4, group[0]&0xF0, group[1]&0xF0
			} else {
				last, lastU, lastV = last+lumaTable[group[0]&15], lastU+uTable[group[0]>>4], lastV+vTable[group[1]>>4]
			}
			u[x], v[x], out[0] = lastU, lastV, last
			out[1] = out[0] + lumaTable[group[1]&15]
			out[2] = out[1] + lumaTable[group[2]&15]
			last = out[2] + lumaTable[group[2]>>4]
			out[3] = last
		}
	}
	return f, nil
}

// readAura2 reads pairs of pixels from 2 bytes. Refer to [picture.Function].
func readAura2(b *picture.Base, data []byte) (*avutil.Frame, error) {
	width, height := b.Stream.Width, b.Stream.Height
	if len(data) != headerSize+width*height {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	table := (*[16]uint8)(data[16:])
	for y := range height {
		src := data[headerSize+width*y:][:width]
		luma, u, v := picture.Row(f, 0, y)[:width], picture.Row(f, 1, y)[:width/2], picture.Row(f, 2, y)[:width/2]
		var last, lastU, lastV uint8
		for x := range u {
			group, out := src[2*x:2*x+2], luma[2*x:2*x+2]
			if x == 0 {
				last, lastU, lastV = group[0]<<4, group[0]&0xF0, group[1]&0xF0
			} else {
				last, lastU, lastV = last+table[group[0]&15], lastU+table[group[0]>>4], lastV+table[group[1]>>4]
			}
			u[x], v[x], out[0] = lastU, lastV, last
			last += table[group[1]&15]
			out[1] = last
		}
	}
	return f, nil
}

// videoXLTable has the differences between two samples of Miro VideoXL. The samples have 7 bits.
var videoXLTable = [32]uint8{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 12, 15, 20, 25, 34, 46,
	64, 82, 94, 103, 108, 113, 116, 119, 120, 121, 122, 123, 124, 125, 126, 127,
}

// readVideoXL reads groups of 4 pixels. The groups of a row are in reverse order. Refer to [picture.Function].
func readVideoXL(b *picture.Base, data []byte) (*avutil.Frame, error) {
	width, height := b.Stream.Width, b.Stream.Height
	if len(data) < width*height {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	for y := range height {
		src := data[width*y:][:width]
		luma, u, v := picture.Row(f, 0, y)[:width], picture.Row(f, 1, y)[:width/4], picture.Row(f, 2, y)[:width/4]
		var last, lastU, lastV uint8
		for x := range u {
			group, out := src[width-4-4*x:], luma[4*x:4*x+4]
			low, high := binary.LittleEndian.Uint16(group[2:]), binary.LittleEndian.Uint16(group)
			if x == 0 {
				last, lastU, lastV = uint8(low&31<<2), uint8(high>>5&31<<2), uint8(high>>10&31<<2)
			} else {
				last += videoXLTable[low&31]
				lastU += videoXLTable[high>>5&31]
				lastV += videoXLTable[high>>10&31]
			}
			out[0] = last << 1
			last += videoXLTable[low>>5&31]
			out[1] = last << 1
			last += videoXLTable[low>>10&31]
			out[2] = last << 1
			last += videoXLTable[high&31]
			out[3], u[x], v[x] = last<<1, lastU<<1, lastV<<1
		}
	}
	return f, nil
}

// readVCR1 reads groups of 4 rows. The first row of a group also has the other two components. Refer to [picture.Function].
func readVCR1(b *picture.Base, data []byte) (*avutil.Frame, error) {
	width, height := b.Stream.Width, b.Stream.Height
	if len(data) < 32+height+width*height*5/8 {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	var table [16]uint8
	for i := range table {
		table[i] = data[2*i]
	}
	data = data[32:]
	var offsets [4]uint8
	for y := range height {
		luma := picture.Row(f, 0, y)[:width]
		// The order of the bytes in a word with 4 bytes.
		order, columns := [4]int{2, 3, 0, 1}, width/2
		if y&3 == 0 {
			copy(offsets[:], data)
			data = data[4:]
			u, v := picture.Row(f, 1, y/4), picture.Row(f, 2, y/4)
			for x := range width / 4 {
				u[x], v[x] = data[4*x+3], data[4*x+1]
			}
			order, columns = [4]int{2, 0, 6, 4}, width
		}
		last := offsets[y&3]
		size := columns * 8 / width // The number of bytes for 8 pixels.
		for x := 0; x < width; x += 8 {
			group, out := data[x/8*size:][:size], luma[x:x+8]
			for i, position := range order {
				codes := group[position]
				if x != 0 || i != 0 {
					last += table[codes&15] // The first sample in a row has no difference.
				}
				out[2*i] = last
				last += table[codes>>4]
				out[2*i+1] = last
			}
		}
		data = data[columns:]
	}
	return f, nil
}

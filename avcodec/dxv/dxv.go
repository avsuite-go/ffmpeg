// Resolume DXV decoder
// Copyright (C) 2015 Vittorio Giovara <vittorio.giovara@gmail.com>
// Copyright (C) 2018 Paul B Mahol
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

// Ported to Go from libavcodec/dxv.c in FFmpeg 9.1.

// Package dxv decodes and encodes the video codec DXV of the program Resolume. A picture is a texture of a graphics card with a second compression.
package dxv

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/texture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "dxv", LongName: "Resolume DXV", Options: []string{"threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
				return nil, err
			}
			d := &decoder{Base: picture.NewBase(stream), threads: picture.ReadThreads(options)}
			d.width, d.height = (stream.Width+15)&^15, (stream.Height+3)&^3
			return d, options.Err()
		})
}

// errData is the error for a packet with incorrect data.
var errData = picture.Invalid("DXV data")

// decoder decodes DXV.
type decoder struct {
	picture.Base
	threads       picture.Threads
	width, height int // The size with complete blocks.
	// These are the blocks for the first component (or for all colors), and those for the color differences. The memory keeps the data of the
	// last picture, because some data leave blocks without a change.
	texture, chroma blocks
}

// blocks is the memory for a texture.
type blocks struct {
	data []byte
	size int // The number of bytes that the picture uses.
}

// padding is the number of additional bytes after a texture. A writer can go over the end by one block.
const padding = 64

// resize makes sure that the memory has sufficient space, and keeps the data.
//
// Parameters:
//   - size: the number of bytes.
func (b *blocks) resize(size int) {
	if b.size = size; len(b.data) < size+padding {
		b.data = append(b.data, make([]byte, size+padding-len(b.data))...)
	}
}

// layout is a type of picture.
type layout struct {
	*texture.Format
	pixels     avutil.PixelFormat
	space      avutil.ColorSpace
	decompress func(d *decoder, r *bitio.Bytes) error
}

// layouts are the types of pictures with a new header.
var layouts = map[string]layout{
	"1TXD": {texture.DXT1, avutil.PixelFormatRGBA, avutil.SpaceRGB, (*decoder).decompressDXT1},
	// The colors include a multiplication with alpha.
	"5TXD": {texture.DXT4, avutil.PixelFormatRGBA, avutil.SpaceRGB, (*decoder).decompressDXT5},
	"6GCY": {texture.Gray, avutil.PixelFormatYUV420P, avutil.SpaceYCgCo, (*decoder).decompressYCG6},
	"01GY": {texture.Gray2A, avutil.PixelFormatYUVA420P, avutil.SpaceYCgCo, (*decoder).decompressYG10},
}

// readHeader reads the header and selects the layout.
//
// Parameters:
//   - r: the packet.
func readHeader(r *bitio.Bytes) (l layout, err error) {
	tag := r.Next(4)
	if len(tag) < 4 {
		return l, errData
	}
	l, isNew := layouts[string(tag)]
	size := 0
	if isNew {
		r.Skip(2) // The version.
		if r.Byte() != 0 {
			l.decompress = (*decoder).copyTexture
		}
		r.Skip(1)
		size = int(int32(r.Little32()))
	} else {
		// The old header has only a size and the type.
		size = int(tag[0]) | int(tag[1])<<8 | int(tag[2])<<16
		switch kind := tag[3]; {
		case kind&0x40 != 0:
			l = layouts["5TXD"]
		case kind&0x20 != 0 || kind&0x0F == 2:
			l = layouts["1TXD"]
		default:
			return l, picture.Unsupported("header")
		}
		if l.decompress = (*decoder).decompressLZF; tag[3]&0x80 != 0 {
			l.decompress = (*decoder).copyTexture
		}
	}
	if size != r.Left() {
		return l, errData
	}
	return l, nil
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	l, err := readHeader(&r)
	if err != nil {
		return nil, err
	}
	columns, rows := d.width/texture.Size, d.height/texture.Size
	if rows < 2 {
		return nil, errData
	}
	d.Stream.PixelFormat, d.Stream.Color.Space = l.pixels, l.space
	d.texture.resize(columns * rows * l.BlockSize)
	hasChroma := l.pixels != avutil.PixelFormatRGBA
	if hasChroma {
		d.chroma.resize(columns / 2 * d.height / 2 / texture.Size * texture.Gray2A.BlockSize)
	}
	if err := l.decompress(d, &r); err != nil {
		return nil, err
	}
	f, err := d.NewBlockFrame(d.Stream.Width, d.Stream.Height)
	if err != nil {
		return nil, err
	}
	unpack := func(plane int, format *texture.Format, b *blocks, columns, rows int) {
		format.Unpack(f.Data[plane], f.Linesize[plane], b.data, columns, rows, d.threads)
	}
	unpack(0, l.Format, &d.texture, columns, rows)
	if hasChroma {
		unpack(2, texture.Gray2A, &d.chroma, columns/2, rows/2)
		unpack(1, texture.Gray2B, &d.chroma, columns/2, rows/2)
	}
	if l.pixels == avutil.PixelFormatYUVA420P {
		unpack(3, texture.Gray2B, &d.texture, columns, rows)
	}
	return f, nil
}

// copyTexture reads a texture without a second compression.
//
// Parameters:
//   - r: the packet.
func (d *decoder) copyTexture(r *bitio.Bytes) error {
	if r.Read(d.texture.data[:d.texture.size]) != d.texture.size {
		return errData
	}
	return nil
}

// decompressLZF reads a texture with the compression LZF.
//
// Parameters:
//   - r: the packet.
func (d *decoder) decompressLZF(r *bitio.Bytes) error {
	const longest = 7 // The value for a length that continues in the next byte.
	b := &d.texture
	at := 0
	for r.Left() > 2 {
		code := int(r.Byte())
		if code < 32 {
			count := code + 1
			b.resize(at + count)
			if r.Read(b.data[at:][:count]) != count {
				return errData
			}
			at += count
			continue
		}
		count, offset := code>>5, code&31<<8
		if count == longest {
			count += int(r.Byte())
		}
		count += 2
		offset += int(r.Byte()) + 1
		if offset > at {
			return errData
		}
		b.resize(at + count)
		repeat(b.data, at, offset, count)
		at += count
	}
	clear(b.data[at:][:min(padding, len(b.data)-at)])
	return nil
}

// repeat copies bytes from an earlier position. The two areas can overlap.
//
// Parameters:
//   - data: the memory.
//   - at: the position of the copy.
//   - offset: the distance to the earlier position.
//   - count: the number of bytes.
func repeat(data []byte, at, offset, count int) {
	from, to := data[at-offset:][:count], data[at:][:count]
	for i := range to {
		to[i] = from[i]
	}
}

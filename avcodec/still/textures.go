// Pictures with compressed textures: TXD (RenderWare) and VBN (Vizrt)
// Copyright (c) 2007 Ivo van Poorten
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

// Ported to Go from libavcodec/txd.c and libavcodec/vbndec.c in FFmpeg 9.1.

package still

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/texture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "vbn", LongName: "Vizrt Binary Image", Options: []string{"threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			return &vbnReader{Base: picture.NewBase(stream), threads: picture.ReadThreads(options)}, nil
		})
}

// blockCount returns the number of blocks for a number of pixels.
//
// Parameters:
//   - pixels: the number of pixels in one direction.
func blockCount(pixels int) int { return (pixels + texture.Size - 1) / texture.Size }

// readTXD reads a texture from a RenderWare file. Refer to [picture.Function].
func readTXD(b *picture.Base, data []byte) (*avutil.Frame, error) {
	r := bitio.NewBytes(data)
	if r.Left() < 88 {
		return nil, picture.Invalid("size of the header")
	}
	version := r.Little32()
	r.Skip(72)
	code := string(r.Next(4))
	width, height, depth := int(r.Little16()), int(r.Little16()), r.Byte()
	r.Skip(2)
	flags := r.Byte()
	if version != 8 && version != 9 {
		return nil, picture.Unsupported("version")
	}

	var format *texture.Format
	size := 0
	b.Stream.PixelFormat = avutil.PixelFormatRGBA
	switch {
	case depth == 8:
		b.Stream.PixelFormat, size = avutil.PixelFormatPAL8, width*height+4*256
	case depth == 16 && (code == "DXT1" || code == "\x00\x00\x00\x00" && flags&1 != 0):
		format = texture.DXT1
	case depth == 16 && code == "DXT3":
		format = texture.DXT3
	case depth == 32 && (code == "\x15\x00\x00\x00" || code == "\x16\x00\x00\x00"):
		size = width * height * 4
	default:
		return nil, picture.Unsupported("pixel format")
	}
	columns, rows := blockCount(width), blockCount(height)
	if format != nil {
		size = columns*rows*format.BlockSize + 4
	}
	if r.Left() < size {
		return nil, picture.Invalid("size of the image")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	f, err := b.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	if format != nil {
		r.Skip(4)
		format.Unpack(f.Data[0], f.Linesize[0], r.Rest(), columns, rows, 1)
		return f, nil
	}
	size = 4 * width
	if depth == 8 {
		palette := picture.Palette(f)
		for i := range 256 {
			palette[i] = bits.RotateLeft32(r.Big32(), -8) // The last byte is alpha.
		}
		r.Skip(4)
		size = width
	}
	for y := range height {
		r.Read(picture.Row(f, 0, y)[:size])
	}
	return f, nil
}

const vbnHeaderSize = 192

// vbnReader decodes the pictures of the graphics systems of Vizrt.
type vbnReader struct {
	picture.Base
	threads picture.Threads
}

// ReadPicture implements [picture.Reader].
func (d *vbnReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	if r.Left() < vbnHeaderSize || r.Little32() != 0x900DF11E || r.Little32() != 3 || r.Little32() != 4 {
		return nil, picture.Invalid("signature")
	}
	width, height := int(int32(r.Little32())), int(int32(r.Little32()))
	components, kind, colors := r.Little32(), r.Little32(), r.Little32()
	r.Skip(4)
	size := int(r.Little32())
	r.Seek(vbnHeaderSize)
	const rgb, rgba = 3, 5 // The types of colors.
	if size != r.Left() {
		return nil, picture.Invalid("size of the packet")
	}
	if colors != rgb && colors != rgba {
		return nil, picture.Unsupported("type of the colors")
	}
	if err := d.SetSize(width, height); err != nil {
		return nil, err
	}

	var format *texture.Format
	d.Stream.PixelFormat = avutil.PixelFormatRGBA
	rowSize := 4 * width
	switch low := kind & 0xFF; {
	case low == 0 && colors == rgb && components == 3:
		d.Stream.PixelFormat, rowSize = avutil.PixelFormatRGB24, 3*width
	case low == 0 && colors == rgba && components == 4:
	case low == 2:
		format = texture.DXT1
	case low == 3:
		format = texture.DXT5
	default:
		return nil, picture.Unsupported("format")
	}
	size = rowSize * height
	if format != nil {
		if width%texture.Size != 0 || height%texture.Size != 0 {
			return nil, picture.Invalid("size of the picture")
		}
		size = width / texture.Size * (height / texture.Size) * format.BlockSize
	}
	if kind>>8 != 0 {
		return nil, picture.Unsupported("compression")
	}
	if r.Left() < size {
		return nil, picture.Invalid("size of the image")
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	// The file starts with the lowest row.
	if format == nil {
		for y := height - 1; y >= 0; y-- {
			r.Read(picture.Row(f, 0, y)[:rowSize])
		}
		return f, nil
	}
	format.Unpack(f.Data[0], f.Linesize[0], r.Rest(), width/texture.Size, height/texture.Size, d.threads)
	defer f.Release()
	return d.NewFlipped(f, 0, 0)
}

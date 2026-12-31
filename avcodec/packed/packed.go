// Raw video with an unusual order of the samples
// Copyright (c) 2009 Reimar Doeffinger <Reimar.Doeffinger@gmx.de>
// Copyright (c) 2012 Paul B Mahol
// Copyright (c) 2011 Carl Eugen Hoyos
// Copyright (c) 2017 Savoir-faire Linux, Inc
// Copyright (c) 2012 Carl Eugen Hoyos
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

// Ported to Go from libavcodec/r210dec.c and libavcodec/y41pdec.c and libavcodec/yuv4dec.c and libavcodec/bitpacked_dec.c and libavcodec/targa_y216dec.c in FFmpeg 9.1.

// Package packed decodes and encodes raw video in which the samples have an unusual order or an unusual number of bits. Editing systems and capture
// cards make most of these formats.
package packed

import (
	"encoding/binary"
	"math/bits"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// reader is a decoder in which all packets are independent and have the same format.
type reader struct {
	picture.Base
	read picture.Function
}

// ReadPicture implements [picture.Reader].
func (r *reader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	return r.read(&r.Base, packet.Data)
}

// register adds a decoder with a fixed pixel format.
//
// Parameters:
//   - name: the name.
//   - longName: the description.
//   - format: the pixel format.
//   - depth: the number of important bits in a sample, or zero.
//   - read: the function that decodes a packet.
func register(name, longName string, format avutil.PixelFormat, depth int, read picture.Function) {
	picture.Register(avcodec.Descriptor{Name: name, LongName: longName},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			r := &reader{Base: picture.NewBase(stream), read: read}
			r.Stream.PixelFormat = format
			if depth != 0 {
				r.Stream.BitsPerRawSample = depth
			}
			return r, nil
		})
}

func init() {
	register("r210", "Uncompressed RGB 10-bit", avutil.PixelFormatGBRP10LE, 10, readColors)
	register("r10k", "AJA Kona 10-bit RGB Codec", avutil.PixelFormatGBRP10LE, 10, readColors)
	register("avrp", "Avid 1:1 10-bit RGB Packer", avutil.PixelFormatGBRP10LE, 10, readColors)
	register("y41p", "Uncompressed YUV 4:1:1 12-bit", avutil.PixelFormatYUV411P, 12, readY41P)
	register("yuv4", "Uncompressed packed 4:2:0", avutil.PixelFormatYUV420P, 0, readYUV4)
	register("targa_y216", "Pinnacle TARGA CineWave YUV16", avutil.PixelFormatYUV422P16LE, 14, readY216)
	register("012v", "Uncompressed 4:2:2 10-bit", avutil.PixelFormatYUV422P16LE, 10, read012V)
	register("avui", "Avid Meridien Uncompressed", avutil.PixelFormatYUVA422P, 0, readAVUI)
	picture.Register(avcodec.Descriptor{Name: "bitpacked", LongName: "Bitpacked"}, openBits)
}

// newFrame returns a frame after it examines the size of the packet.
//
// Parameters:
//   - b: the decoder.
//   - data: the packet.
//   - size: the number of bytes that the picture needs.
func newFrame(b *picture.Base, data []byte, size int) (*avutil.Frame, error) {
	if len(data) < size {
		return nil, picture.Invalid("size of the packet")
	}
	return b.NewFrame()
}

// align returns the next multiple of a number.
//
// Parameters:
//   - v: the value.
//   - unit: the number.
func align(v, unit int) int { return (v + unit - 1) / unit * unit }

// readColors reads words with 10 bits for each color. Refer to [picture.Function].
func readColors(b *picture.Base, data []byte) (*avutil.Frame, error) {
	s := &b.Stream
	columns, extradata := s.Width, s.Extradata
	if s.ID != "r10k" {
		columns = align(columns, 64)
	}
	f, err := newFrame(b, data, 4*columns*s.Height)
	if err != nil {
		return nil, err
	}
	isReversed := strings.HasPrefix(b.Tag(), "r10\x00")
	isLittle := s.ID == "avrp" || isReversed ||
		b.Tag() == "R10k" && len(extradata) >= 12 && string(extradata[4:8]) == "DpxE" && extradata[11] == 0
	red, green, blue := 22, 12, 2 // The position of each color in a word.
	switch {
	case s.ID == "r210":
		red, green, blue = 20, 10, 0
	case isReversed:
		red, green, blue = 0, 10, 20
	}
	for y := range f.Height {
		var colors [3][]uint16
		for i := range colors {
			colors[i] = avutil.View[uint16](picture.Row(f, i, y))[:f.Width]
		}
		src := data[4*columns*y:]
		for x := range colors[0] {
			v := binary.LittleEndian.Uint32(src[4*x:])
			if !isLittle {
				v = bits.ReverseBytes32(v)
			}
			colors[0][x] = uint16(v >> (green & 31) & 0x3FF)
			colors[1][x] = uint16(v >> (blue & 31) & 0x3FF)
			colors[2][x] = uint16(v >> (red & 31) & 0x3FF)
		}
	}
	return f, nil
}

// readY41P reads groups of 8 pixels. The picture starts with the lowest row. Refer to [picture.Function].
func readY41P(b *picture.Base, data []byte) (*avutil.Frame, error) {
	const group = 12                                // The number of bytes in a group.
	positions := [8]uint8{1, 3, 5, 7, 8, 9, 10, 11} // The positions of the first component in a group.
	size := align(b.Stream.Width, 8) / 8 * group
	f, err := newFrame(b, data, size*b.Stream.Height)
	if err != nil {
		return nil, err
	}
	for y := range f.Height {
		src, line := data[size*y:], f.Height-1-y
		luma, u, v := picture.Row(f, 0, line)[:f.Width], picture.Row(f, 1, line), picture.Row(f, 2, line)
		for x := range luma {
			luma[x] = src[x>>3*group+int(positions[x&7])]
		}
		for x := range (f.Width + 3) / 4 {
			at := x>>1*group + x&1*4
			u[x], v[x] = src[at], src[at+2]
		}
	}
	return f, nil
}

// readYUV4 reads groups of 4 pixels: two in each of two rows. Refer to [picture.Function].
func readYUV4(b *picture.Base, data []byte) (*avutil.Frame, error) {
	columns, rows := (b.Stream.Width+1)/2, (b.Stream.Height+1)/2
	f, err := newFrame(b, data, 6*columns*rows)
	if err != nil {
		return nil, err
	}
	for y := range rows {
		src := data[6*columns*y:][:6*columns]
		u, v := picture.Row(f, 1, y)[:columns], picture.Row(f, 2, y)[:columns]
		for x := range u {
			u[x], v[x] = src[6*x]^0x80, src[6*x+1]^0x80
		}
		for line := 2 * y; line < min(2*y+2, f.Height); line++ {
			luma := picture.Row(f, 0, line)[:f.Width]
			for x := range luma {
				luma[x] = src[x>>1*6+2+line&1*2+x&1]
			}
		}
	}
	return f, nil
}

// readY216 reads samples with 14 bits. Refer to [picture.Function].
func readY216(b *picture.Base, data []byte) (*avutil.Frame, error) {
	size := align(b.Stream.Width, 4) * 4
	f, err := newFrame(b, data, size*b.Stream.Height)
	if err != nil {
		return nil, err
	}
	for y := range f.Height {
		src := data[size*y:][:size]
		luma, u, v := avutil.View[uint16](picture.Row(f, 0, y)), avutil.View[uint16](picture.Row(f, 1, y)), avutil.View[uint16](picture.Row(f, 2, y))
		for x := range f.Width / 2 {
			sample := func(i int) uint16 { return bits.RotateLeft16(binary.LittleEndian.Uint16(src[8*x+2*i:]), 2) }
			u[x], luma[2*x], v[x], luma[2*x+1] = sample(0), sample(1), sample(2), sample(3)
		}
	}
	return f, nil
}

// openBits makes a decoder for the raw video of RFC 4175. The sample size is that in the stream.
//
// Parameters:
//   - stream: the format of the stream.
func openBits(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
	r := &reader{Base: picture.NewBase(stream)}
	if r.Tag() != "UYVY" || stream.Width == 0 || stream.Height == 0 {
		return nil, picture.Invalid("format of the stream")
	}
	switch {
	case stream.BitsPerCodedSample == 16 && stream.PixelFormat == avutil.PixelFormatUYVY422:
		r.read = readUYVY
	case stream.BitsPerCodedSample == 20 && stream.PixelFormat == avutil.PixelFormatYUV422P10LE:
		r.read = readBits
	default:
		return nil, picture.Invalid("pixel format")
	}
	return r, nil
}

// readUYVY copies the pixels. Refer to [picture.Function].
func readUYVY(b *picture.Base, data []byte) (*avutil.Frame, error) {
	size := align(b.Stream.Width, 2) * 2
	f, err := newFrame(b, data, size*b.Stream.Height)
	if err != nil {
		return nil, err
	}
	for y := range f.Height {
		copy(picture.Row(f, 0, y), data[size*y:][:size])
	}
	return f, nil
}

// readBits reads groups of 4 samples with 10 bits. Refer to [picture.Function].
func readBits(b *picture.Base, data []byte) (*avutil.Frame, error) {
	size := b.Stream.Width * 5 / 2
	if len(data) < size*b.Stream.Height {
		return nil, picture.Invalid("size of the packet")
	}
	if b.Stream.Width%2 != 0 {
		return nil, picture.Unsupported("odd number of columns")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	for y := range f.Height {
		src := data[size*y:][:size]
		luma := avutil.View[uint16](picture.Row(f, 0, y))
		u := avutil.View[uint16](picture.Row(f, 1, y))[:f.Width/2]
		v := avutil.View[uint16](picture.Row(f, 2, y))[:len(u)]
		for x := range u {
			group := src[5*x : 5*x+5]
			word := binary.BigEndian.Uint32(group)
			u[x], luma[2*x], v[x] = uint16(word>>22), uint16(word>>12&0x3FF), uint16(word>>2&0x3FF)
			luma[2*x+1] = uint16(word&3)<<8 | uint16(group[4])
		}
	}
	return f, nil
}

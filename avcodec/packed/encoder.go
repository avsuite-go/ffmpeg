// Encoders for raw video with an unusual order of the samples
// Copyright (c) 2012 Paul B Mahol
// Copyright (c) 2011 Carl Eugen Hoyos
// Copyright (c) 2021 Limin Wang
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

// Ported to Go from libavcodec/r210enc.c, libavcodec/y41penc.c, libavcodec/yuv4enc.c and libavcodec/bitpacked_enc.c in FFmpeg 9.1.

package packed

import (
	"encoding/binary"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// rows writes pictures in which each group of rows is independent.
type rows struct {
	size int // The number of bytes of a group. This includes the padding.
	step int // The number of rows in a group.

	// write writes a group. The memory contains zeros.
	//
	// Parameters:
	//   - dst: the group.
	//   - f: the frame.
	//   - y: the number of the group.
	write func(dst []byte, f *avutil.Frame, y int)
}

// encode writes a packet. Refer to [picture.Writer].
func (r rows) encode(out []byte, f *avutil.Frame) ([]byte, error) {
	count := (f.Height + r.step - 1) / r.step
	start := len(out)
	out = append(out, make([]byte, r.size*count)...)
	for y := range count {
		r.write(out[start+r.size*y:][:r.size], f, y)
	}
	return out, nil
}

func init() {
	for name, longName := range map[string]string{
		"r210": "Uncompressed RGB 10-bit",
		"r10k": "AJA Kona 10-bit RGB Codec",
		"avrp": "Avid 1:1 10-bit RGB Packer",
	} {
		picture.RegisterWriter(avcodec.Descriptor{Name: name, LongName: longName}, picture.Formats(avutil.PixelFormatGBRP10LE),
			func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
				return openColors(stream, name), nil
			})
	}
	picture.RegisterWriter(avcodec.Descriptor{Name: "y41p", LongName: "Uncompressed YUV 4:1:1 12-bit"},
		picture.Formats(avutil.PixelFormatYUV411P), openY41P)
	picture.RegisterWriter(avcodec.Descriptor{Name: "yuv4", LongName: "Uncompressed packed 4:2:0"}, picture.Formats(avutil.PixelFormatYUV420P),
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
			return rows{size: 6 * ((stream.Width + 1) / 2), step: 2, write: writeYUV4}.encode, nil
		})
	picture.RegisterWriter(avcodec.Descriptor{Name: "bitpacked", LongName: "Bitpacked"}, picture.Formats(avutil.PixelFormatYUV422P10LE), openBitWriter)
}

// openColors makes a writer for words with 10 bits for each color.
//
// Parameters:
//   - stream: the format of the frames. The function sets the properties of the packets.
//   - name: the name of the encoder.
func openColors(stream *avcodec.Parameters, name string) picture.Writer {
	columns := stream.Width
	if name != "r10k" {
		columns = align(columns, 64)
	}
	stream.BitsPerCodedSample = 32
	if stream.Width > 0 {
		stream.BitRate = avutil.Rescale(stream.RawBitRate(), int64(columns), int64(stream.Width), avutil.RoundNearest)
	}
	shift := 2 // The position of the lowest color in a word.
	if name == "r210" {
		shift = 0
	}
	isBig := name != "avrp"
	return rows{size: 4 * columns, step: 1, write: func(dst []byte, f *avutil.Frame, y int) {
		green, blue, red := planes16(f, y)
		blue, red = blue[:len(green)], red[:len(green)]
		for x, g := range green {
			v := (uint32(red[x])<<20 | uint32(g)<<10 | uint32(blue[x])) << (shift & 31)
			if isBig {
				v = bits.ReverseBytes32(v)
			}
			binary.LittleEndian.PutUint32(dst[4*x:], v)
		}
	}}.encode
}

// planes16 returns a row of each of the first three planes. The samples have 16 bits.
//
// Parameters:
//   - f: the picture.
//   - y: the number of the row.
func planes16(f *avutil.Frame, y int) (a, b, c []uint16) {
	return avutil.View[uint16](picture.Row(f, 0, y))[:f.Width], avutil.View[uint16](picture.Row(f, 1, y)), avutil.View[uint16](picture.Row(f, 2, y))
}

// openY41P makes a writer for groups of 8 pixels. Refer to [picture.OpenWriter].
func openY41P(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
	const pixels, size = 8, 12 // The size of a group in pixels and in bytes.
	if stream.Width%pixels != 0 {
		return nil, picture.Invalid("width, which must be a multiple of 8")
	}
	stream.BitsPerCodedSample = 12
	stream.BitRate = stream.RawBitRate()
	return rows{size: stream.Width / pixels * size, step: 1, write: func(dst []byte, f *avutil.Frame, y int) {
		y = f.Height - 1 - y // The lowest row is the first one.
		luma, u, v := picture.Row(f, 0, y), picture.Row(f, 1, y), picture.Row(f, 2, y)
		for x := range f.Width / pixels {
			group, l := dst[size*x:][:size], luma[pixels*x:][:pixels]
			copy(group, []byte{u[2*x], l[0], v[2*x], l[1], u[2*x+1], l[2], v[2*x+1], l[3], l[4], l[5], l[6], l[7]})
		}
	}}.encode, nil
}

// writeYUV4 writes groups of 4 pixels: two in each of two rows. If the second row does not exist, the function writes the first one again.
// The parameters are those of the function in [rows].
func writeYUV4(dst []byte, f *avutil.Frame, y int) {
	u, v := picture.Row(f, 1, y), picture.Row(f, 2, y)
	first := picture.Row(f, 0, 2*y)
	second := first
	if 2*y+1 < f.Height {
		second = picture.Row(f, 0, 2*y+1)
	}
	for x := range (f.Width + 1) / 2 {
		right := min(2*x+1, len(first)-1)
		copy(dst[6*x:][:6], []byte{u[x] ^ 0x80, v[x] ^ 0x80, first[2*x], first[right], second[2*x], second[right]})
	}
}

// openBitWriter makes a writer for the raw video of RFC 4175. Refer to [picture.OpenWriter].
func openBitWriter(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
	const largest = 1<<10 - 1
	if stream.Width%2 != 0 {
		return nil, picture.Invalid("odd number of columns")
	}
	stream.BitsPerCodedSample = 20
	stream.BitRate = stream.RawBitRate()
	return rows{size: stream.Width / 2 * 5, step: 1, write: func(dst []byte, f *avutil.Frame, y int) {
		luma, u, v := planes16(f, y)
		for x := range f.Width / 2 {
			first, second := min(luma[2*x], largest), min(luma[2*x+1], largest)
			word := uint32(min(u[x], largest))<<22 | uint32(first)<<12 | uint32(min(v[x], largest))<<2 | uint32(second>>8)
			binary.BigEndian.PutUint32(dst[5*x:], word)
			dst[5*x+4] = byte(second)
		}
	}}.encode, nil
}

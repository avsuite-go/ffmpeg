// Words with three samples of 10 bits: v210, v210x and 012v
// Copyright (C) 2009 Michael Niedermayer <michaelni@gmx.at>
// Copyright (c) 2009 Baptiste Coudurier <baptiste dot coudurier at gmail dot com>
// Copyright (C) 2012 Carl Eugen Hoyos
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

// Ported to Go from libavcodec/v210dec.c and libavcodec/v210x.c and libavcodec/012v.c in FFmpeg 9.1.

package packed

import (
	"encoding/binary"
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const (
	groupPixels = 6  // The number of pixels in a group. A group has 6 samples of the first component and 3 of each other one.
	groupSize   = 16 // The number of bytes in a group: 4 words with 3 samples.
)

// layout tells where the samples are in a word.
type layout struct {
	isBig  bool
	shifts [3]uint8 // The position of each sample.
	scale  uint8    // The number of bits that the decoder adds to a sample.
}

// These are the layouts.
var (
	layoutV210  = layout{shifts: [3]uint8{0, 10, 20}}
	layoutV210X = layout{isBig: true, shifts: [3]uint8{22, 12, 2}, scale: 6}
	layout012V  = layout{shifts: [3]uint8{0, 10, 20}, scale: 6}
)

// samples returns the samples in a word.
//
// Parameters:
//   - src: the word.
func (l *layout) samples(src []byte) (a, b, c uint16) {
	const mask = 0x3FF
	v, scale := binary.LittleEndian.Uint32(src), l.scale&15
	if l.isBig {
		v = bits.ReverseBytes32(v)
	}
	return uint16(v>>(l.shifts[0]&31)&mask) << scale, uint16(v>>(l.shifts[1]&31)&mask) << scale, uint16(v>>(l.shifts[2]&31)&mask) << scale
}

// unpack reads pixels.
//
// Parameters:
//   - y, u, v: the destinations. The size of y is the number of pixels.
//   - src: the words. They must be sufficient for all pixels, but the last group does not need all words.
func (l *layout) unpack(y, u, v []uint16, src []byte) {
	for len(y) >= groupPixels && len(src) >= groupSize {
		y0, u0, v0, words := y[:6:6], u[:3:3], v[:3:3], src[:groupSize]
		u0[0], y0[0], v0[0] = l.samples(words)
		y0[1], u0[1], y0[2] = l.samples(words[4:])
		v0[1], y0[3], u0[2] = l.samples(words[8:])
		y0[4], v0[2], y0[5] = l.samples(words[12:])
		y, u, v, src = y[6:], u[3:], v[3:], src[groupSize:]
	}
	if len(y) == 0 {
		return
	}
	var words [groupSize]byte
	copy(words[:], src)
	var y0 [groupPixels]uint16
	var u0, v0 [groupPixels / 2]uint16
	l.unpack(y0[:], u0[:], v0[:], words[:])
	copy(y, y0[:])
	copy(u[:(len(y)+1)/2], u0[:])
	copy(v[:(len(y)+1)/2], v0[:])
}

// rowSize returns the number of bytes in a row.
//
// Parameters:
//   - width: the number of pixels.
//   - unit: the number of pixels is a multiple of this number.
func rowSize(width, unit int) int { return align(width, unit) * 8 / 3 }

// planes returns a row of each plane.
//
// Parameters:
//   - f: the picture.
//   - y: the number of the row.
func planes(f *avutil.Frame, y int) (luma, u, v []uint16) {
	chroma := (f.Width + 1) / 2
	return avutil.View[uint16](picture.Row(f, 0, y))[:f.Width],
		avutil.View[uint16](picture.Row(f, 1, y))[:chroma], avutil.View[uint16](picture.Row(f, 2, y))[:chroma]
}

func init() {
	picture.Register(avcodec.Descriptor{Name: "v210", LongName: "Uncompressed 4:2:2 10-bit", Options: []string{"custom_stride", "threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			d := &v210Reader{Base: picture.NewBase(stream), threads: picture.ReadThreads(options)}
			d.stride = options.Int("custom_stride", 0, -1, math.MaxInt32)
			d.Stream.PixelFormat, d.Stream.BitsPerRawSample = avutil.PixelFormatYUV422P10LE, 10
			if d.stride > 0 && d.stride%4 != 0 {
				return nil, picture.Invalid("custom_stride, which must be a multiple of 4")
			}
			return d, options.Err()
		})
	picture.Register(avcodec.Descriptor{Name: "v210x", LongName: "Uncompressed 4:2:2 10-bit"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			if stream.Width%2 != 0 {
				return nil, picture.Invalid("odd number of columns")
			}
			r := &reader{Base: picture.NewBase(stream), read: readV210X}
			r.Stream.PixelFormat, r.Stream.BitsPerRawSample = avutil.PixelFormatYUV422P16LE, 10
			return r, nil
		})
}

// v210Reader decodes v210, the usual format of professional capture cards.
type v210Reader struct {
	picture.Base
	threads picture.Threads
	stride  int // The size of a row in bytes from the options. If it is -1, the rows have no padding. Zero selects it automatically.
}

// findStride returns the size of a row in bytes. It is zero if there is no padding between the rows.
//
// Parameters:
//   - size: the size of the packet.
func (d *v210Reader) findStride(size int) int {
	if d.stride != 0 {
		return max(d.stride, 0)
	}
	usual := rowSize(d.Stream.Width, 48)
	if size >= usual*d.Stream.Height {
		return usual
	}
	// Some programs use less padding.
	for unit := 24; unit >= groupPixels; unit /= 2 {
		if small := rowSize(d.Stream.Width, unit); size == small*d.Stream.Height {
			return small
		}
	}
	if d.Tag() == "bxy2" {
		return 0
	}
	return usual
}

// ReadPicture implements [picture.Reader].
func (d *v210Reader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const headerSize = 64 // The size of the header that some files have in each packet.
	data, width, height := packet.Data, d.Stream.Width, d.Stream.Height
	stride := d.findStride(len(data))
	size := stride * height
	if stride == 0 {
		if width%2 != 0 || width*height > math.MaxInt32/6 {
			return nil, picture.Invalid("size of a picture without padding")
		}
		size = rowSize(width*height, groupPixels)
	} else if stride < rowSize(width, groupPixels) {
		return nil, picture.Invalid("size of a row")
	}
	if len(data) < size {
		return nil, picture.Invalid("size of the packet")
	}
	if d.Tag() == "C210" && len(data) > headerSize && string(data[:4]) == "INFO" && len(data)-headerSize >= stride*height {
		data = data[headerSize:]
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	order := d.Stream.FieldOrder
	f.Interlaced = order > avcodec.FieldProgressive
	f.TopFieldFirst = order == avcodec.FieldTopTop || order == avcodec.FieldTopBottom
	if stride == 0 {
		unpackContinuous(f, &layoutV210, data)
		return f, nil
	}
	const slice = 32 // The number of rows for one goroutine.
	d.threads.Each((height+slice-1)/slice, func(i int) {
		for y := i * slice; y < min(i*slice+slice, height); y++ {
			luma, u, v := planes(f, y)
			layoutV210.unpack(luma, u, v, data[stride*y:][:min(stride, len(data)-stride*y)])
		}
	})
	return f, nil
}

// unpackContinuous reads a picture without padding. A row can start in the middle of a group.
//
// Parameters:
//   - f: the picture. Its width is even.
//   - l: the layout.
//   - data: the words.
func unpackContinuous(f *avutil.Frame, l *layout, data []byte) {
	count := f.Width * f.Height
	samples := make([]uint16, 2*count)
	y, u, v := samples[:count], samples[count:count+count/2], samples[count+count/2:]
	l.unpack(y, u, v, data)
	for i := range f.Height {
		luma, first, second := planes(f, i)
		copy(luma, y[i*f.Width:])
		copy(first, u[i*f.Width/2:])
		copy(second, v[i*f.Width/2:])
	}
}

// readV210X reads big-endian words. Refer to [picture.Function].
func readV210X(b *picture.Base, data []byte) (*avutil.Frame, error) {
	f, err := newFrame(b, data, b.Stream.Width*b.Stream.Height*8/3)
	if err != nil {
		return nil, err
	}
	unpackContinuous(f, &layoutV210X, data)
	return f, nil
}

// read012V reads little-endian words in which the end of a row can be missing. Refer to [picture.Function].
func read012V(b *picture.Base, data []byte) (*avutil.Frame, error) {
	width, height := b.Stream.Width, b.Stream.Height
	if width <= 1 || height <= 0 {
		return nil, picture.Invalid("size of the picture")
	}
	stride := width * 8 / 3
	if b.Tag() == "012v" && len(data)%height == 0 && len(data)/height*3 >= width*8 {
		stride = len(data) / height
	}
	f, err := newFrame(b, data, stride*height)
	if err != nil {
		return nil, err
	}
	complete := width / groupPixels
	for y := range height {
		luma, u, v := planes(f, y)
		src := data[stride*y:][:stride]
		layout012V.unpack(luma[:complete*groupPixels], u, v, src)
		if complete*groupPixels == width {
			continue
		}
		// The words that are not in the row have gray pixels.
		group := [groupSize / 4]uint32{0x20080200, 0x20080200, 0x20080200, 0x20080200}
		for i, rest := 0, src[complete*groupSize:]; i < len(group) && len(rest) >= 4; i, rest = i+1, rest[4:] {
			group[i] = binary.LittleEndian.Uint32(rest)
		}
		layout012V.unpack(luma[complete*groupPixels:], u[complete*groupPixels/2:], v[complete*groupPixels/2:], avutil.Bytes(group[:]))
	}
	return f, nil
}

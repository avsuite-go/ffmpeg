// Encoder for uncompressed 4:2:2 video with 10 bits
// Copyright (c) 2009 Michael Niedermayer <michaelni@gmx.at>
// Copyright (c) 2009 Baptiste Coudurier <baptiste dot coudurier at gmail dot com>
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

// Ported to Go from libavcodec/v210enc.c in FFmpeg 9.1.

package packed

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "v210", LongName: "Uncompressed 4:2:2 10-bit", Options: []string{"threads"}},
		picture.Formats(avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV422P),
		func(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
			e := picture.Encoding{Parameters: *frames, Threads: picture.ReadThreads(options)}
			if frames.Width%2 != 0 {
				return e, picture.Invalid("odd number of columns")
			}
			stream := &e.Parameters
			stream.BitsPerCodedSample = 20
			stream.BitRate = stream.RawBitRate() * 16 / 15
			c := v210Coder{rows{size: rowSize(frames.Width, 48), step: 1, write: writeV210[uint16]}}
			if frames.PixelFormat == avutil.PixelFormatYUV422P {
				c.write = writeV210[uint8]
			}
			e.New = func() picture.Coder { return c }
			return e, options.Err()
		})
}

// v210Coder writes v210 packets.
type v210Coder struct{ rows }

// EncodePicture implements [picture.Coder].
func (c v210Coder) EncodePicture(f *avutil.Frame, out *picture.Output) (err error) {
	if captions, found := avutil.FindFrameData[avcodec.FrameCaptions](f.SideData); found && captions.Data != "" {
		out.SideData.Set(avcodec.SideClosedCaptions, []byte(captions.Data))
	}
	out.Data, err = c.encode(out.Data, f)
	return err
}

// v210Range has the values that change samples to 10 bits. The smallest and the largest values are not permitted, because they are
// for synchronization.
type v210Range struct {
	lowest, highest uint32
	shift           uint32 // The number of bits that a sample with 8 bits needs.
}

// limit returns a sample with 10 bits and with a permitted value.
//
// Parameters:
//   - v: the sample.
func (r v210Range) limit(v uint32) uint32 { return min(max(v, r.lowest), r.highest) << (r.shift & 31) }

// writeV210 writes a row. The parameters are those of the function in [rows].
func writeV210[T uint8 | uint16](dst []byte, f *avutil.Frame, line int) {
	width := f.Width
	y, u, v := avutil.View[T](picture.Row(f, 0, line))[:width],
		avutil.View[T](picture.Row(f, 1, line))[:width/2], avutil.View[T](picture.Row(f, 2, line))[:width/2]
	limits := v210Range{4, 1019, 0}
	if f.PixelFormat == avutil.PixelFormatYUV422P {
		limits = v210Range{1, 254, 2}
	}
	for ; len(y) >= groupPixels; y, u, v, dst = y[groupPixels:], u[groupPixels/2:], v[groupPixels/2:], dst[groupSize:] {
		packV210((*[6]T)(y), (*[3]T)(u), (*[3]T)(v), dst[:groupSize], limits)
	}
	if len(y) == 0 {
		return
	}
	// The last group has two or four pixels. The bits of the other samples are zero.
	var luma [6]T
	var first, second [3]T
	copy(luma[:], y)
	copy(first[:], u)
	copy(second[:], v)
	var group [groupSize]byte
	packV210(&luma, &first, &second, group[:], limits)
	const oneSample, twoSamples = 0x3, 0xF // The highest used byte of the last word.
	last := 4
	mask := byte(oneSample)
	if len(y) > 2 {
		last, mask = 8, twoSamples
	}
	size := last + len(y)/2 // The number of bytes that have a used bit.
	copy(dst, group[:size])
	dst[size] = group[size] & mask
}

// packV210 writes a group.
//
// Parameters:
//   - y, u, v: the samples.
//   - dst: the group.
//   - r: the permitted values.
func packV210[T uint8 | uint16](y *[6]T, u, v *[3]T, dst []byte, r v210Range) {
	word := func(a, b, c T) uint64 {
		return uint64(r.limit(uint32(a)) | r.limit(uint32(b))<<10 | r.limit(uint32(c))<<20)
	}
	binary.LittleEndian.PutUint64(dst, word(u[0], y[0], v[0])|word(y[1], u[1], y[2])<<32)
	binary.LittleEndian.PutUint64(dst[8:], word(v[1], y[3], u[2])|word(y[4], v[2], y[5])<<32)
}

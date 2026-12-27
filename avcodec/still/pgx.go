// PGX pictures (test files for JPEG 2000)
// Copyright (c) 2020 Gautam Ramakrishnan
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

// Ported to Go from libavcodec/pgxdec.c in FFmpeg 9.1.

package still

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// readPGXNumber reads a decimal number and the character after it. The result ok is false if there is no number.
//
// Parameters:
//   - r: the file.
func readPGXNumber(r *bitio.Bytes) (number int, ok bool) {
	for r.Left() > 0 {
		c := r.Byte()
		if c == ' ' || c == '\n' || c == '\r' {
			return number, ok
		}
		if number = number*10 + int(c) - '0'; c < '0' || c > '9' || number > math.MaxInt32 {
			break
		}
		ok = true
	}
	return 0, false
}

// readPGX reads a PGX file, which has one component of a picture. Refer to [picture.Function].
func readPGX(b *picture.Base, data []byte) (*avutil.Frame, error) {
	r := bitio.NewBytes(data)
	if r.Left() < 12 {
		return nil, picture.Invalid("size of the header")
	}
	r.Skip(6) // The signature and the byte order.
	sign := 0 // The value to change signed samples to unsigned samples.
	if c := r.PeekByte(); c == '+' || c == '-' {
		if r.Skip(1); c == '-' {
			sign = 1
		}
	}
	if r.PeekByte() == ' ' {
		r.Skip(1)
	}
	var numbers [3]int
	for i := range numbers {
		var ok bool
		if numbers[i], ok = readPGXNumber(&r); !ok {
			return nil, picture.Invalid("header")
		}
	}
	if r.PeekByte() == '\n' {
		r.Skip(1)
	}
	depth, width, height := numbers[0], numbers[1], numbers[2]
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	size := 1
	switch {
	case depth == 0 || depth > 16:
		return nil, picture.Unsupported("number of bits")
	case depth > 8:
		size, b.Stream.PixelFormat = 2, avutil.PixelFormatGRAY16LE
	default:
		b.Stream.PixelFormat = avutil.PixelFormatGRAY8
	}
	if r.Left() < width*height*size {
		return nil, picture.Invalid("size of the image")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	b.Stream.BitsPerRawSample = depth
	for y := range height {
		row := picture.Row(f, 0, y)[:width*size]
		if size == 1 {
			for x, v := range r.Next(width) {
				row[x] = v<<(8-depth) ^ byte(sign<<7)
			}
			continue
		}
		wide := avutil.View[uint16](row)
		for x := range wide {
			wide[x] = r.Big16()<<(16-depth) ^ uint16(sign<<15)
		}
	}
	return f, nil
}

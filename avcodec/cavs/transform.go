// Inverse transform of Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavsdsp.c in FFmpeg 9.1.

package cavs

import (
	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

// addBlock is the table of the versions of the inverse transform. The function adds the results to a block of 8x8 pixels, and can
// change the coefficients.
var addBlock = kernel.New(addBlockPlain)

// transform calculates one row or one column.
//
// Parameters:
//   - c0 to c7: the coefficients.
//   - round: the number to add before the shift that the caller does.
func transform(c0, c1, c2, c3, c4, c5, c6, c7, round int32) (x0, x1, x2, x3, x4, x5, x6, x7 int32) {
	// The odd coefficients.
	a, b, c, d := 3*c1-2*c7, 3*c3+2*c5, 2*c3-3*c5, 2*c1+3*c7
	o0, o1, o2, o3 := 2*(a+b+d)+b, 2*(a-b+c)+a, 2*(d-c-b)+d, 2*(a-c-d)-c
	// The even coefficients.
	e, f := 8*(c0+c4)+round, 8*(c0-c4)+round
	g, h := 4*c6+10*c2, 4*c2-10*c6
	e0, e1, e2, e3 := e+g, f+h, f-h, e-g
	return e0 + o0, e1 + o1, e2 + o2, e3 + o3, e3 - o3, e2 - o2, e1 - o1, e0 - o0
}

// addBlockPlain is the plain version of [addBlock].
//
// Parameters:
//   - pix, stride: the pixels.
//   - b: the coefficients.
func addBlockPlain(pix []byte, stride int, b *blocks.Block) {
	b[0] += 8
	for i := 0; i < 64; i += 8 {
		r := (*[8]int16)(b[i:])
		x0, x1, x2, x3, x4, x5, x6, x7 := transform(
			int32(r[0]), int32(r[1]), int32(r[2]), int32(r[3]), int32(r[4]), int32(r[5]), int32(r[6]), int32(r[7]), 4)
		*r = [8]int16{
			int16(x0 >> 3), int16(x1 >> 3), int16(x2 >> 3), int16(x3 >> 3), int16(x4 >> 3), int16(x5 >> 3), int16(x6 >> 3), int16(x7 >> 3),
		}
	}
	var columns [64]int32
	for i := range 8 {
		c := (*[8]int32)(columns[8*i:])
		c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7] = transform(
			int32(b[i]), int32(b[i+8]), int32(b[i+16]), int32(b[i+24]), int32(b[i+32]), int32(b[i+40]), int32(b[i+48]), int32(b[i+56]), 0)
	}
	for y := range 8 {
		row := (*[8]byte)(pix[y*stride:])
		for x := range row {
			row[x] = clipByte(int32(row[x]) + columns[8*x+y]>>7)
		}
	}
}

// clipByte limits a number to the range of a byte.
//
// Parameters:
//   - v: the number.
func clipByte(v int32) byte { return byte(min(max(v, 0), 255)) }

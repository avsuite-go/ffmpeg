// Filters of the inverse wavelet transform of the CineForm codec
// Copyright (c) 2015-2016 Kieran Kunhya <kieran@kunhya.com>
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

// Ported to Go from libavcodec/cfhddsp.c in FFmpeg 9.1.

package cineform

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

var (
	// lift calculates two output samples from each pair of input samples. All slices have the same length.
	//
	// Parameters:
	//   - even, odd: the first and the second output samples.
	//   - previous, low, next: the samples of the low band before, at and after the current position.
	//   - high: the samples of the high band.
	lift = kernel.New[func(even, odd, previous, low, next, high []int16)](liftPlain)
	// interleave writes the samples of two slices alternately, and limits them.
	//
	// Parameters:
	//   - dst: gets the samples.
	//   - even, odd: the samples.
	//   - least, most: the limits.
	interleave = kernel.New[func(dst, even, odd []int16, least, most int16)](interleavePlain)
)

// liftPlain is the portable version of [lift].
//
// Parameters: refer to lift.
func liftPlain(even, odd, previous, low, next, high []int16) {
	odd, previous, low, next, high = odd[:len(even)], previous[:len(even)], low[:len(even)], next[:len(even)], high[:len(even)]
	for i := range even {
		slope := int32(previous[i]) - int32(next[i])
		even[i] = int16(((slope+4)>>3 + int32(low[i]) + int32(high[i])) >> 1)
		odd[i] = int16(((4-slope)>>3 + int32(low[i]) - int32(high[i])) >> 1)
	}
}

// interleavePlain is the portable version of [interleave].
//
// Parameters: refer to interleave.
func interleavePlain(dst, even, odd []int16, least, most int16) {
	dst, odd = dst[:2*len(even)], odd[:len(even)]
	for i, v := range even {
		dst[2*i], dst[2*i+1] = min(max(v, least), most), min(max(odd[i], least), most)
	}
}

// liftEnd calculates the two samples at an end of a row or a column.
//
// Parameters:
//   - a, b, c: the last three samples of the low band. The sample a is at the end.
//   - high: the sample of the high band. The value for the end of a row or a column has the opposite sign from that for the start.
//
// The result outer is the sample at the end.
func liftEnd(a, b, c, high int16) (outer, inner int16) {
	x, y, z, h := int32(a), int32(b), int32(c), int32(high)
	return int16((int32(int16((11*x-4*y+z+4)>>3)) + h) >> 1), int16((int32(int16((5*x+4*y-z+4)>>3)) - h) >> 1)
}

// samples is a part of a plane.
type samples struct {
	data   []int16
	stride int // The distance between two rows.
}

// row returns the samples from the start of a row.
//
// Parameters:
//   - y: the number of the row.
func (s samples) row(y int) []int16 { return s.data[y*s.stride:] }

// joinRows joins a low and a high band in the vertical direction. The output has two times the number of rows.
//
// Parameters:
//   - dst: gets the samples.
//   - low, high: the bands.
//   - width, height: the size of a band. Each is 3 or more.
func joinRows(dst, low, high samples, width, height int) {
	joinEnd := func(outer, inner, a, b, c, h []int16, sign int16) {
		for x, v := range a[:width] {
			outer[x], inner[x] = liftEnd(v, b[x], c[x], sign*h[x])
		}
	}
	last := height - 1
	joinEnd(dst.row(0), dst.row(1), low.row(0), low.row(1), low.row(2), high.row(0), 1)
	for y := 1; y < last; y++ {
		lift.Best(dst.row(2 * y)[:width], dst.row(2*y + 1)[:width], low.row(y - 1)[:width], low.row(y)[:width], low.row(y + 1)[:width],
			high.row(y)[:width])
	}
	joinEnd(dst.row(2*last+1), dst.row(2*last), low.row(last), low.row(last-1), low.row(last-2), high.row(last), -1)
}

// rowJoiner joins a low and a high band in the horizontal direction.
type rowJoiner struct {
	even, odd   []int16 // The memory for the samples of a row.
	least, most int16   // The limits of the result.
}

// newRowJoiner makes the memory.
//
// Parameters:
//   - width: the number of samples in a row of a band.
//   - depth: the number of bits in an output sample, or 0 if the samples have a sign.
func newRowJoiner(width, depth int) rowJoiner {
	j := rowJoiner{make([]int16, width), make([]int16, width), math.MinInt16, math.MaxInt16}
	if depth > 0 {
		j.least, j.most = 0, 1<<depth-1
	}
	return j
}

// join joins one row.
//
// Parameters:
//   - dst: gets the samples.
//   - low, high: the rows of the bands. They can be longer than the output.
func (j rowJoiner) join(dst, low, high []int16) {
	last := len(j.even) - 1
	low, high = low[:last+1], high[:last+1]
	j.even[0], j.odd[0] = liftEnd(low[0], low[1], low[2], high[0])
	lift.Best(j.even[1:last], j.odd[1:last], low[:last-1], low[1:last], low[2:], high[1:last])
	j.odd[last], j.even[last] = liftEnd(low[last], low[last-1], low[last-2], -high[last])
	interleave.Best(dst, j.even, j.odd, j.least, j.most)
}

// joinColumns joins a low and a high band in the horizontal direction. The distance between two rows of the output is two times the
// stride.
//
// Parameters:
//   - dst: gets the samples.
//   - low, high: the bands.
//   - width, height: the size of a band.
func joinColumns(dst, low, high samples, width, height int) {
	j := newRowJoiner(width, 0)
	for y := range height {
		j.join(dst.row(2*y), low.row(y), high.row(y))
	}
}

// joinFields joins the sum and the difference of two fields.
//
// Parameters:
//   - first, second: get the rows of the fields.
//   - low, high: the sum and the difference.
//   - most: the largest output sample.
func joinFields(first, second, low, high []int16, most int16) {
	second, low, high = second[:len(first)], low[:len(first)], high[:len(first)]
	for i := range first {
		l, h := int32(low[i]), int32(high[i])
		first[i] = min(max(int16((l-h)/2), 0), most)
		second[i] = min(max(int16((l+h)/2), 0), most)
	}
}

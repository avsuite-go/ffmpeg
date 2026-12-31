// The filters of the CineForm encoder
// Copyright (c) 2020 Paul B Mahol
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

// Ported to Go from libavcodec/cfhdencdsp.c in FFmpeg 9.1.

package cineform

import "github.com/avsuite-go/kernels/base/kernel"

// The samples in these filters have a maximum of 13 bits and a sign. Thus the results have no more than 16 bits.
var (
	// sum adds pairs of samples. The results are a low band.
	//
	// Parameters:
	//   - low: gets the results.
	//   - even, odd: the first and the second sample of each pair.
	sum = kernel.New[func(low, even, odd []int16)](sumPlain)
	// detail calculates a high band. It is the opposite of [lift].
	//
	// Parameters:
	//   - high: gets the results.
	//   - previous, next: the samples of the low band before and after the current position.
	//   - even, odd: the first and the second sample of each pair.
	detail = kernel.New[func(high, previous, next, even, odd []int16)](detailPlain)
	// quarter divides samples by four. It rounds them toward zero.
	quarter = kernel.New[func(row []int16)](quarterPlain)
)

// sumPlain is the portable version of [sum].
//
// Parameters: refer to sum.
func sumPlain(low, even, odd []int16) {
	even, odd = even[:len(low)], odd[:len(low)]
	for i := range low {
		low[i] = even[i] + odd[i]
	}
}

// detailPlain is the portable version of [detail].
//
// Parameters: refer to detail.
func detailPlain(high, previous, next, even, odd []int16) {
	previous, next, even, odd = previous[:len(high)], next[:len(high)], even[:len(high)], odd[:len(high)]
	for i := range high {
		high[i] = (next[i]-previous[i]+4)>>3 + even[i] - odd[i]
	}
}

// quarterPlain is the portable version of [quarter].
//
// Parameters:
//   - row: the samples.
func quarterPlain(row []int16) {
	for i, v := range row {
		row[i] = v / 4
	}
}

// detailEnd calculates the sample of the high band at an end of a row or a column.
//
// Parameters:
//   - outer, inner: the last two samples. The sample outer is at the end.
//   - next, afterNext: the samples of the low band nearest to these two samples.
//
// The value for the end of a row or a column has the opposite sign from that for the start. Thus the function has two results.
func detailEnd(outer, inner, next, afterNext int16) (atStart, atEnd int16) {
	v := 5*int32(outer) - 11*int32(inner) + 4*int32(next) - int32(afterNext)
	return int16((v + 4) >> 3), int16((4 - v) >> 3)
}

// splitRows makes a low and a high band from the samples in the vertical direction. It is the opposite of [joinRows].
//
// Parameters:
//   - low, high: get the bands.
//   - src: the samples. It has two times the number of rows of a band.
//   - width, height: the size of a band. The height is 3 or more.
func splitRows(low, high, src samples, width, height int) {
	row := func(s samples, y int) []int16 { return s.row(y)[:width] }
	for y := range height {
		sum.Best(row(low, y), row(src, 2*y), row(src, 2*y+1))
	}
	last := height - 1
	for y := 1; y < last; y++ {
		detail.Best(row(high, y), row(low, y-1), row(low, y+1), row(src, 2*y), row(src, 2*y+1))
	}
	first, final := row(high, 0), row(high, last)
	for x := range width {
		first[x], _ = detailEnd(src.row(0)[x], src.row(1)[x], low.row(1)[x], low.row(2)[x])
		_, final[x] = detailEnd(src.row(2*last + 1)[x], src.row(2 * last)[x], low.row(last - 1)[x], low.row(last - 2)[x])
	}
}

// rowSplitter makes a low and a high band from the samples in the horizontal direction. It is the opposite of [rowJoiner].
type rowSplitter struct {
	even, odd []int16 // The memory for the samples of a row.
}

// newRowSplitter makes the memory.
//
// Parameters:
//   - width: the number of samples in a row of a band.
func newRowSplitter(width int) rowSplitter {
	return rowSplitter{make([]int16, width), make([]int16, width)}
}

// split splits one row.
//
// Parameters:
//   - low, high: get the rows of the bands. They can be longer than the output.
//   - src: the samples.
func (s rowSplitter) split(low, high, src []int16) {
	even, odd := s.even, s.odd[:len(s.even)]
	src = src[:2*len(even)]
	for i := range even {
		even[i], odd[i] = src[2*i], src[2*i+1]
	}
	last := len(even) - 1
	low, high = low[:last+1], high[:last+1]
	sum.Best(low, even, odd)
	detail.Best(high[1:last], low[:last-1], low[2:], even[1:last], odd[1:last])
	high[0], _ = detailEnd(even[0], odd[0], low[1], low[2])
	_, high[last] = detailEnd(odd[last], even[last], low[last-1], low[last-2])
}

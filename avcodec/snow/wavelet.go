// The inverse wavelet transforms of Snow
// Copyright (C) 2004-2010 Michael Niedermayer <michaelni@gmx.at>
// Copyright (C) 2008 David Conrad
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

// Ported to Go from libavcodec/snow_dwt.c and libavcodec/snow_dwt.h in FFmpeg 9.1.

package snow

import "github.com/avsuite-go/ffmpeg/internal/kernel"

// lifting is a step of a transform. It changes each coefficient of one frequency with its two neighbors of the other frequency.
type lifting struct {
	factor     int32 // For the sum of the neighbors.
	own        int32 // For the coefficient.
	round      int32
	shift      uint
	isNegative bool // The decoder subtracts the result.
}

// wavelet is an inverse transform.
type wavelet struct {
	// These steps change the low and the high frequencies alternately. The first step changes the low frequencies.
	columns, rows []lifting
	support       int // The number of rows after the current one that the transform needs.
}

// These are the steps of the transform with 9 and 7 taps.
var steps97 = []lifting{
	{factor: 3, round: 4, shift: 3, isNegative: true},
	{factor: 1, isNegative: true},
	{factor: 1, own: 4, round: 8, shift: 4},
	{factor: 3, shift: 1},
}

// wavelets lists the transforms. In the transform with 5 and 3 taps, the rounding is different for the two directions.
var wavelets = [...]wavelet{
	{columns: steps97, rows: steps97, support: 5},
	{
		columns: []lifting{{factor: 1, round: 2, shift: 2, isNegative: true}, {factor: 1, shift: 1}},
		rows:    []lifting{{factor: 1, round: 2, shift: 2, isNegative: true}, {factor: 1, round: 1, shift: 1}},
		support: 3,
	},
}

// These are the tables of the functions that have versions with vectors.
var (
	lift       = kernel.New[func(dst, before, after []int16, s *lifting)](liftPlain)
	interleave = kernel.New[func(dst, low, high []int16)](interleavePlain)
)

// liftPlain applies a step to a row.
//
// Parameters:
//   - dst: the coefficients.
//   - before, after: the neighbors.
//   - s: the step.
func liftPlain(dst, before, after []int16, s *lifting) {
	before, after = before[:len(dst)], after[:len(dst)]
	for i, v := range dst {
		change := (s.factor*(int32(before[i])+int32(after[i])) + s.own*int32(v) + s.round) >> s.shift
		if s.isNegative {
			change = -change
		}
		dst[i] = v + int16(change)
	}
}

// interleavePlain writes the low and the high frequencies alternately.
//
// Parameters:
//   - dst: gets the row.
//   - low, high: the frequencies. If the number of coefficients is odd, there is one more low frequency.
func interleavePlain(dst, low, high []int16) {
	for i, v := range high {
		dst[2*i], dst[2*i+1] = low[i], v
	}
	if len(low) > len(high) {
		dst[len(dst)-1] = low[len(low)-1]
	}
}

// mirror returns the position in a plane for a position that can be outside. The plane continues with the rows in the opposite order.
//
// Parameters:
//   - at: the position.
//   - last: the last position in the plane.
func mirror(at, last int) int {
	for at < 0 || at > last {
		if at = -at; at < 0 {
			at += 2 * last
		}
		if last == 0 {
			return 0
		}
	}
	return at
}

// composer calculates a transform.
type composer struct {
	low, high []int16 // Memory for one row, with space for one more coefficient before and after it.
}

// compose does a transform. The function does some rows of each level and then goes to the subsequent rows, because these rows are then in
// the cache.
//
// Parameters:
//   - w: the transform.
//   - data: the coefficients. The function replaces them with the results.
//   - width, height: the size of the plane.
//   - levels: the number of levels.
func (c *composer) compose(w *wavelet, data []int16, width, height, levels int) {
	if n := (width+1)/2 + 2; len(c.low) < n {
		c.low, c.high = make([]int16, n), make([]int16, n)
	}
	var rows [8]int // The next row of each level. The first row is before the plane.
	for i := range levels {
		rows[i] = 1 - len(w.columns)
	}
	for y := 0; y < height; y += 4 {
		for level := levels - 1; level >= 0; level-- {
			for last := min(y>>level+w.support, height>>level); rows[level] <= last; rows[level] += 2 {
				c.composeRows(w, data, width>>level, height>>level, width<<level, rows[level])
			}
		}
	}
}

// composeRows does the steps that complete two rows of a level.
//
// Parameters:
//   - w: the transform.
//   - data: the coefficients.
//   - width, height: the size of the level.
//   - stride: the distance between two rows of the level.
//   - y: the second one of the two rows.
func (c *composer) composeRows(w *wavelet, data []int16, width, height, stride, y int) {
	row := func(y int) []int16 { return data[mirror(y, height-1)*stride:][:width] }
	for i := range w.columns {
		// Each step uses the results of the step before it.
		if at := y + len(w.columns) - 1 - i; at >= 0 && at < height {
			lift.Best(row(at), row(at-1), row(at+1), &w.columns[i])
		}
	}
	for at := max(y-1, 0); at <= min(y, height-1); at++ {
		c.composeRow(w, row(at))
	}
}

// composeRow does the horizontal direction of a transform.
//
// Parameters:
//   - w: the transform.
//   - row: the low frequencies and then the high frequencies. The function replaces them with the results.
func (c *composer) composeRow(w *wavelet, row []int16) {
	highs := len(row) / 2
	lows := len(row) - highs
	low, high := c.low[1:][:lows+1], c.high[:highs+2]
	copy(low, row[:lows])
	copy(high[1:], row[lows:])
	for i := range w.rows {
		s := &w.rows[i]
		if i&1 == 0 {
			// The high frequency with the same position is after the low frequency.
			high[0] = high[1]
			high[highs+1] = high[highs]
			lift.Best(low[:lows], high, high[1:], s)
		} else {
			low[lows] = low[lows-1]
			lift.Best(high[1:][:highs], low, low[1:], s)
		}
	}
	interleave.Best(row, low[:lows], high[1:][:highs])
}

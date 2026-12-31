// Forward wavelet transforms
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snow_dwt.c in FFmpeg 9.1.

package snow

import "github.com/avsuite-go/kernels/base/kernel"

// splitting is a step of a forward transform. It changes each coefficient of one frequency with its two neighbors of the other frequency.
type splitting struct {
	factor     int32 // For the sum of the neighbors.
	round      int32
	shift      uint
	isNegative bool // The encoder subtracts the result.
	isScaled   bool // The result is (16 * coefficient - sum of the neighbors + round) / 20.
}

// These are the factors of a scaled step.
const (
	scaledOwn     = 16
	scaledDivisor = 20
)

// analysis is a forward transform.
type analysis struct {
	columns, rows []splitting // These steps change the high and the low frequencies alternately. The first step changes the high frequencies.
}

// analyses lists the forward transforms in the order of [wavelets]. The rounding is different for the two directions.
var analyses = [len(wavelets)]analysis{
	{
		columns: []splitting{
			{factor: 3, shift: 1, isNegative: true}, {round: 10, isScaled: true}, {factor: 1}, {factor: 3, round: 4, shift: 3},
		},
		rows: []splitting{
			{factor: 3, shift: 1, isNegative: true}, {round: 8, isScaled: true}, {factor: 1}, {factor: 3, round: 4, shift: 3},
		},
	},
	{
		columns: []splitting{{factor: 1, shift: 1, isNegative: true}, {factor: 1, round: 2, shift: 2}},
		rows:    []splitting{{factor: 1, round: 1, shift: 1, isNegative: true}, {factor: 1, round: 2, shift: 2}},
	},
}

// These are the tables of the functions that have versions with vectors.
var (
	split    = kernel.New[func(dst, before, after []int32, s *splitting)](splitPlain)
	separate = kernel.New[func(low, high, src []int32)](separatePlain)
)

// splitPlain applies a step to a row.
//
// Parameters:
//   - dst: the coefficients.
//   - before, after: the neighbors.
//   - s: the step.
func splitPlain(dst, before, after []int32, s *splitting) {
	before, after = before[:len(dst)], after[:len(dst)]
	if s.isScaled {
		const positive = 1 << 23 // The division of a positive number rounds down.
		for i, v := range dst {
			dst[i] = (scaledOwn*v-(before[i]+after[i])+s.round+positive*scaledDivisor)/scaledDivisor - positive
		}
		return
	}
	for i, v := range dst {
		change := (s.factor*(before[i]+after[i]) + s.round) >> (s.shift & 31)
		if s.isNegative {
			change = -change
		}
		dst[i] = v + change
	}
}

// separatePlain writes the even and the odd elements of a row to different rows.
//
// Parameters:
//   - low, high: get the elements. If the number of elements is odd, there is one more even element.
//   - src: the row.
func separatePlain(low, high, src []int32) {
	for i := range high {
		low[i], high[i] = src[2*i], src[2*i+1]
	}
	if len(low) > len(high) {
		low[len(low)-1] = src[len(src)-1]
	}
}

// decomposer calculates a forward transform.
type decomposer struct {
	low, high []int32 // Memory for one row, with space for one more coefficient before and after it.
}

// decompose does a transform.
//
// Parameters:
//   - a: the transform.
//   - data: gets the coefficients.
//   - width, height: the size of the plane.
//   - levels: the number of levels.
//   - load: writes a row of the data to transform. The transform gets each row immediately before it uses it, because the row is then in
//     the cache.
func (d *decomposer) decompose(a *analysis, data []int32, width, height, levels int, load func(row []int32, y int)) {
	if n := (width+1)/2 + 2; len(d.low) < n {
		d.low, d.high = make([]int32, n), make([]int32, n)
	}
	for level := range levels {
		d.decomposeLevel(a, data, width>>level, height>>level, width<<level, load)
		load = nil
	}
}

// decomposeLevel does one level of a transform. The function does all steps for some rows and then goes to the subsequent rows, because
// these rows are then in the cache.
//
// Parameters:
//   - a: the transform.
//   - data: the coefficients.
//   - width, height: the size of the level.
//   - stride: the distance between two rows of the level.
//   - load: refer to [decomposer.decompose]. It is nil if the rows have the results of the last level.
func (d *decomposer) decomposeLevel(a *analysis, data []int32, width, height, stride int, load func(row []int32, y int)) {
	row := func(y int) []int32 { return data[mirror(y, height-1)*stride:][:width] }
	last := len(a.columns) - 1
	for y := -last - 1; y < height; y += 2 {
		for at := max(y+last, 0); at <= min(y+last+1, height-1); at++ {
			if load != nil {
				load(row(at), at)
			}
			d.decomposeRow(a, row(at))
		}
		for i := range a.columns {
			// Each step uses the results of the step before it.
			if at := y + last - i; at >= 0 && at < height {
				split.Best(row(at), row(at-1), row(at+1), &a.columns[i])
			}
		}
	}
}

// decomposeRow does the horizontal direction of a transform.
//
// Parameters:
//   - a: the transform.
//   - row: the row. The function replaces it with the low frequencies and then the high frequencies.
func (d *decomposer) decomposeRow(a *analysis, row []int32) {
	highs := len(row) / 2
	lows := len(row) - highs
	low, high := d.low[1:][:lows+1], d.high[:highs+2]
	separate.Best(low[:lows], high[1:][:highs], row)
	for i := range a.rows {
		s := &a.rows[i]
		if i&1 == 0 {
			// The high frequency with the same position is after the low frequency.
			low[lows] = low[lows-1]
			split.Best(high[1:][:highs], low, low[1:], s)
		} else {
			high[0] = high[1]
			high[highs+1] = high[highs]
			split.Best(low[:lows], high, high[1:], s)
		}
	}
	copy(row, low[:lows])
	copy(row[lows:], high[1:][:highs])
}

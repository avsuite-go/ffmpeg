// The inverse wavelet transforms of Dirac
// Copyright (C) 2004-2010 Michael Niedermayer <michaelni@gmx.at>
// Copyright (C) 2008 David Conrad
// Copyright (C) 2015 Open Broadcast Systems Ltd.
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

// Ported to Go from libavcodec/dirac_dwt.c and libavcodec/dirac_dwt.h and libavcodec/dirac_dwt_template.c in FFmpeg 9.1.

package dirac

import "github.com/avsuite-go/kernels/base/kernel"

// maxReach is the largest distance to a neighbor that a step uses, with the unused space for vectors.
const maxReach = 8

// taps is a filter for the neighbors of a coefficient. It is symmetrical. The decoder adds the result to the coefficient, or subtracts it.
type taps struct {
	factors    [4]int16 // For the neighbors with the distance 1, 3, 5 and 7.
	reach      int      // The largest distance.
	round      int32
	shift      uint
	isNegative bool // The decoder subtracts the result.
}

// lifting is a step of a transform. It changes the coefficients of the low or the high frequencies with those of the other
// frequencies.
type lifting struct {
	taps
	isHigh   bool
	isSingle bool // The filter uses only the coefficient with the same position, two times.
	isWide   bool // For the horizontal direction: the result can have more bits than a coefficient.
	row      int  // The row for this step, relative to the row in [coefficients.composeLevel].
}

// wavelet is an inverse transform.
type wavelet struct {
	steps   []lifting
	shift   uint  // The number of bits that the decoder removes after each level.
	round   int32 // The decoder adds this before it removes the bits.
	isWrong bool  // In FFmpeg, the last column is always negative if a coefficient has 32 bits. The output must be the same.
	support int   // The distance between the last row that is complete and the row in [coefficients.composeLevel].
}

// These are the filters of the transforms.
var (
	lowLeGall    = taps{factors: [4]int16{1}, reach: 1, round: 2, shift: 2, isNegative: true}
	highLeGall   = taps{factors: [4]int16{1}, reach: 1, round: 1, shift: 1}
	highDeslau   = taps{factors: [4]int16{9, -1}, reach: 3, round: 8, shift: 4}
	lowDeslau    = taps{factors: [4]int16{9, -1}, reach: 3, round: 16, shift: 5, isNegative: true}
	highFidelity = taps{factors: [4]int16{81, -25, 10, -2}, reach: 7, round: 128, shift: 8}
	lowFidelity  = taps{factors: [4]int16{161, -46, 21, -8}, reach: 7, round: 128, shift: 8, isNegative: true}
)

// everyRow is a support for transforms that always calculate the full plane.
const everyRow = 1 << 20

// wavelets lists the transforms in the order of the standard.
var wavelets = [...]wavelet{
	{[]lifting{{taps: lowLeGall, row: 5}, {taps: highDeslau, isHigh: true, isWide: true, row: 2}}, 1, 1, false, 7}, // Deslauriers-Dubuc (9,7).
	{[]lifting{{taps: lowLeGall, row: 1}, {taps: highLeGall, isHigh: true}}, 1, 1, false, 3},
	{[]lifting{{taps: lowDeslau, row: 5}, {taps: highDeslau, isHigh: true, isWide: true, row: 2}}, 1, 1, false, 7}, // Deslauriers-Dubuc (13,7).
	{haar, 0, 0, false, 1},
	{haar, 1, 1, false, 1},
	{[]lifting{{taps: highFidelity, isHigh: true, row: 14}, {taps: lowFidelity, row: 7}}, 0, 0, false, everyRow},
	{[]lifting{
		{taps: daubechies(1817, 12, true), row: 3},
		{taps: daubechies(113, 7, true), isHigh: true, row: 2},
		{taps: daubechies(217, 12, false), isWide: true, row: 1},
		{taps: daubechies(6497, 12, false), isHigh: true, isWide: true},
	}, 1, 0, true, 5}, // Daubechies (9,7).
}

// haar are the steps of the Haar transform. The low frequency subtracts one half of the high frequency.
var haar = []lifting{{taps: lowLeGall, isSingle: true, row: -1}, {taps: highLeGall, isHigh: true, isSingle: true}}

// daubechies returns a filter of the Daubechies transform.
//
// Parameters:
//   - factor: the factor of the two neighbors.
//   - shift: the number of bits after the point in the factor.
//   - isNegative: the decoder subtracts the result.
func daubechies(factor int16, shift uint, isNegative bool) taps {
	return taps{factors: [4]int16{factor}, reach: 1, round: 1 << (shift - 1), shift: shift, isNegative: isNegative}
}

// neighbors are the rows for a [taps]. Each pair has the row before and the row after the coefficients, with the distances 1, 3, 5
// and 7.
type neighbors[T coefficient] [4][2][]T

// lift applies a step to a row. The parameter bits is the number of bits in the results.
type lift[T coefficient] func(dst []T, n *neighbors[T], t *taps, bits uint)

// widen copies coefficients to memory for 32 bits.
type widen[T coefficient] func(dst []int32, src []T)

// interleave writes the low and the high frequencies alternately.
type interleave[T coefficient] func(dst []T, low, high []int32, shift uint, round int32)

// These are the tables of the functions that have versions with vectors.
var (
	liftWords       = kernel.New[lift[int16]](liftPlain[int16])
	liftLongs       = kernel.New[lift[int32]](liftPlain[int32])
	widenWords      = kernel.New[widen[int16]](widenPlain[int16])
	widenLongs      = kernel.New[widen[int32]](func(dst, src []int32) { copy(dst, src) })
	interleaveWords = kernel.New[interleave[int16]](interleavePlain[int16])
	interleaveLongs = kernel.New[interleave[int32]](interleavePlain[int32])
)

// choose returns the function for a type of coefficients.
//
// Parameters:
//   - words, longs: the functions for 16 bits and for 32 bits. One of them has the type F.
func choose[T coefficient, F any](words, longs any) F {
	if coefficientBits[T]() == 16 {
		return words.(F)
	}
	return longs.(F)
}

// liftPlain is the plain version of [lift].
//
// Parameters:
//   - dst: the coefficients.
//   - n: the neighbors. The rows have the length of dst or more.
//   - t: the filter.
//   - bits: the results have this number of bits.
func liftPlain[T coefficient](dst []T, n *neighbors[T], t *taps, bits uint) {
	sign := int32(0)
	if t.isNegative {
		sign = -1
	}
	var a, b [4][]T
	pairs := (t.reach + 1) / 2
	for i := range pairs {
		a[i], b[i] = n[i][0][:len(dst)], n[i][1][:len(dst)]
	}
	for x := range dst {
		sum := t.round
		for i := range pairs {
			sum += int32(t.factors[i]) * (int32(a[i][x]) + int32(b[i][x]))
		}
		v := int32(dst[x]) + (sum>>t.shift ^ sign) - sign
		dst[x] = T(v << (32 - bits) >> (32 - bits))
	}
}

// compose implements [store].
//
// Parameters:
//   - w: the transform.
//   - l: the positions of the coefficients.
//   - rows: the number of rows that must be complete. As in FFmpeg, the function does not complete all rows after them.
func (c *coefficients[T]) compose(w *wavelet, l *layout, rows int) {
	for level := l.levels - 1; level >= 0; level-- {
		height := l.height >> level
		c.composeLevel(w, l.width>>level, height, l.stride<<level, min(rows>>level+w.support, height))
	}
}

// composeLevel calculates one level of the transform. It does all steps for some rows and then goes to the subsequent rows, because
// these rows are then in the cache.
//
// Parameters:
//   - w: the transform.
//   - width, height: the size of the level.
//   - stride: the distance between two rows.
//   - last: the largest position at which the function starts the steps.
func (c *coefficients[T]) composeLevel(w *wavelet, width, height, stride, last int) {
	n := &c.vertical
	row := func(y int) []T { return c.data[nearestRow(y, height)*stride:][:width] }
	run := choose[T, lift[T]](liftWords.Best, liftLongs.Best)
	first := -w.steps[0].row
	if w.steps[0].isHigh {
		first++
	}
	for y := first; y <= last; y += 2 {
		for i := range w.steps {
			s := &w.steps[i]
			at := y + s.row
			if at < 0 || at >= height {
				continue
			}
			for j := range (s.reach + 1) / 2 {
				n[j] = [2][]T{row(at - 2*j - 1), row(at + 2*j + 1)}
			}
			if s.isSingle {
				n[0] = [2][]T{row(at ^ 1), row(at ^ 1)}
			}
			run(row(at), n, &s.taps, coefficientBits[T]())
		}
		for at := max(y-1, 0); at <= min(y, height-1); at++ {
			c.composeRow(w, row(at))
		}
	}
}

// nearestRow returns the row that replaces a row outside of the picture. It has the same frequency.
//
// Parameters:
//   - y: the position of the row.
//   - height: the number of rows.
func nearestRow(y, height int) int {
	switch {
	case y < 0:
		return y & 1
	case y >= height:
		return height - 2 + y&1
	}
	return y
}

// composeRow calculates the horizontal direction of the transform for one row.
//
// Parameters:
//   - w: the transform.
//   - row: the low frequencies and then the high frequencies. The function replaces them with the results.
func (c *coefficients[T]) composeRow(w *wavelet, row []T) {
	half := len(row) / 2
	parts := [2][]int32{c.spare[0][:half+2*maxReach], c.spare[1][:half+2*maxReach]}
	extend := choose[T, widen[T]](widenWords.Best, widenLongs.Best)
	for i, part := range parts {
		extend(part[maxReach:][:half], row[i*half:])
	}
	for i := range w.steps {
		c.liftParts(&w.steps[i], &w.steps[i].taps, half)
	}
	join := choose[T, interleave[T]](interleaveWords.Best, interleaveLongs.Best)
	join(row, parts[0][maxReach:], parts[1][maxReach:], w.shift, w.round)
	if last := &row[len(row)-1]; w.isWrong && coefficientBits[T]() == 32 {
		*last = T(uint32(*last) | 1<<31)
	}
}

// liftParts applies a step to the row that is in the field spare.
//
// Parameters:
//   - s: the step.
//   - t: its filter.
//   - half: the number of coefficients for each frequency.
func (c *coefficients[T]) liftParts(s *lifting, t *taps, half int) {
	n := &c.horizontal
	at, other := 0, c.spare[1]
	if s.isHigh {
		at, other = 1, c.spare[0]
	}
	if s.isSingle {
		n[0] = [2][]int32{other[maxReach:], other[maxReach:]}
	} else {
		// The high frequency with the same position is after the low frequency.
		for j := range (s.reach + 1) / 2 {
			n[j] = [2][]int32{other[maxReach-1-j+at:], other[maxReach+j+at:]}
			other[maxReach-1-j], other[maxReach+half+j] = other[maxReach], other[maxReach+half-1]
		}
		if half == 2 && !s.isHigh && s.reach == 3 {
			// FFmpeg reads the last low frequency, which is in the memory before the first high frequency.
			n[1][0] = []int32{other[maxReach], c.spare[0][maxReach+1]}
		}
	}
	size := coefficientBits[T]()
	if s.isWide {
		size = 32
	}
	liftLongs.Best(c.spare[at][maxReach:][:half], n, t, size)
}

// widenPlain is the plain version of [widen].
//
// Parameters:
//   - dst: gets the coefficients.
//   - src: the coefficients.
func widenPlain[T coefficient](dst []int32, src []T) {
	for i, v := range src[:len(dst)] {
		dst[i] = int32(v)
	}
}

// interleavePlain is the plain version of [interleave].
//
// Parameters:
//   - dst: gets the results.
//   - low, high: the frequencies.
//   - shift: the number of bits to remove.
//   - round: the function adds this to each number before it removes the bits.
func interleavePlain[T coefficient](dst []T, low, high []int32, shift uint, round int32) {
	low, high = low[:len(dst)/2], high[:len(dst)/2]
	for i := range low {
		out := dst[2*i:][:2]
		out[0] = T((low[i] + round) >> shift)
		out[1] = T((high[i] + round) >> shift)
	}
}

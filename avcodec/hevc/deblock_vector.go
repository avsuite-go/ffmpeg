// Vector code for the HEVC decoder
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

// Ported to Go from libavcodec/hevc/dsp_template.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package hevc

import (
	"encoding/binary"
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.
	"unsafe"

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

// deepestVectorSample is the largest value of a sample for which the calculations of [deblockLumaAVX2] stay in 16 bits.
const deepestVectorSample = 1<<10 - 1

// firstOfHalf and lastOfHalf copy the first or the last of four 16-bit values to the other three, for PermuteOrZero.
var (
	firstOfHalf = [16]int8{0, 1, 0, 1, 0, 1, 0, 1, 8, 9, 8, 9, 8, 9, 8, 9}
	lastOfHalf  = [16]int8{6, 7, 6, 7, 6, 7, 6, 7, 14, 15, 14, 15, 14, 15, 14, 15}
)

// atEnds returns the values of the first and the last line of each half. All lines of a half have the same result.
//
// Parameters:
//   - v: one value for each line.
func atEnds(v vec.Int16x8) (first, last vec.Int16x8) {
	bytes := v.AsUint8x16()
	return bytes.PermuteOrZero(vec.LoadInt8x16Array(&firstOfHalf)).AsInt16x8(),
		bytes.PermuteOrZero(vec.LoadInt8x16Array(&lastOfHalf)).AsInt16x8()
}

// perHalf makes a vector with one value for the lines of each half.
//
// Parameters:
//   - values: the values.
func perHalf(values [2]int32) vec.Int16x8 {
	const all = 1<<48 | 1<<32 | 1<<16 | 1
	return vec.Int64x2{}.SetElem(0, int64(values[0])*all).SetElem(1, int64(values[1])*all).AsInt16x8()
}

// isAnySet tells if a mask has an element that is not zero.
//
// Parameters:
//   - mask: the mask.
func isAnySet(mask vec.Int16x8) bool {
	parts := mask.AsInt64x2()
	return parts.GetElem(0)|parts.GetElem(1) != 0
}

// loadEight reads eight samples.
//
// Parameters:
//   - src: the samples.
func loadEight[P sample](src []P) vec.Int16x8 {
	start := unsafe.Pointer(&src[:8][0])
	if unsafe.Sizeof(P(0)) == 1 {
		bytes := vec.Uint64x2{}.SetElem(0, binary.LittleEndian.Uint64((*[8]uint8)(start)[:]))
		return bytes.AsUint8x16().ExtendLo8ToUint16().BitsToInt16()
	}
	return vec.LoadInt16x8Array((*[8]int16)(start))
}

// storeEight writes eight samples.
//
// Parameters:
//   - dst: the samples.
//   - v: the values. They have the range of a sample.
func storeEight[P sample](dst []P, v vec.Int16x8) {
	start := unsafe.Pointer(&dst[:8][0])
	if unsafe.Sizeof(P(0)) == 1 {
		bytes := v.AsUint8x16().PermuteOrZero(vec.LoadInt8x16Array(&pixelvec.LowBytes))
		binary.LittleEndian.PutUint64((*[8]uint8)(start)[:], bytes.AsUint64x2().GetElem(0))
		return
	}
	v.StoreArray((*[8]int16)(start))
}

// deblockLumaAVX2 is [deblockLuma] with vectors. It uses the plain code for samples with 12 bits.
//
// Parameters: refer to deblockLuma.
func deblockLumaAVX2[P sample](pix []P, across, along int, threshold int32, limits [2]int32, most int32) {
	if most > deepestVectorSample {
		deblockLuma(pix, across, along, threshold, limits, most)
		return
	}
	pixelvec.PrepareSmallVectors()
	// Each vector has the samples at one distance from the edge, with one element for each line.
	step, isUpper := across, along == 1
	if !isUpper {
		step = along
	}
	var rows pixelvec.WordRows
	for i := range rows {
		rows[i] = loadEight(pix[i*step:])
	}
	if !isUpper {
		rows.Transpose()
	}
	first, last := 0, 0
	if first, last = filterLuma(&rows, threshold, limits, most); first == last {
		return
	}
	if !isUpper {
		rows.Transpose()
		first, last = 0, len(rows)
	}
	for i := first; i < last; i++ {
		storeEight(pix[i*step:], rows[i])
	}
}

// filterLuma filters eight lines of samples across an edge. It returns the range of the vectors that it changed.
//
// Parameters:
//   - rows: the samples. The edge is between the fourth and the fifth vector.
//   - threshold, limits, most: refer to [edgeFunc].
func filterLuma(rows *pixelvec.WordRows, threshold int32, limits [2]int32, most int32) (first, last int) {
	p3, p2, p1, p0, q0, q1, q2, q3 := rows[0], rows[1], rows[2], rows[3], rows[4], rows[5], rows[6], rows[7]
	zero, ones, change := vec.Int16x8{}, vec.BroadcastInt16x8(-1), perHalf(limits)

	// The bend shows how much the samples of a side are different from a straight line.
	before, after := p2.Sub(p1).Sub(p1.Sub(p0)).Abs(), q2.Sub(q1).Sub(q1.Sub(q0)).Abs()
	before0, before3 := atEnds(before)
	after0, after3 := atEnds(after)
	bendP, bendQ := before0.Add(before3), after0.Add(after3)
	isFiltered := ones.Masked(vec.BroadcastInt16x8(int16(threshold)).Greater(bendP.Add(bendQ))).Masked(change.Greater(zero))
	if !isAnySet(isFiltered) {
		return 0, 0
	}

	// A half uses the filter for flat areas if its first and its last line are flat.
	bend := before.Add(after)
	step := p0.Sub(q0).Abs()
	isFlat := ones.Masked(vec.BroadcastInt16x8(int16(threshold >> 3)).Greater(p3.Sub(p0).Abs().Add(q3.Sub(q0).Abs()))).
		Masked(change.ShiftAllLeft(2).Add(change).Sub(ones).ShiftAllRight(1).Greater(step)).
		Masked(vec.BroadcastInt16x8(int16(threshold >> 2)).Greater(bend.Add(bend)))
	flat0, flat3 := atEnds(isFlat)
	isSmooth := isFiltered.Masked(zero.Greater(flat0)).Masked(zero.Greater(flat3))
	first, last = 4, 4
	if isAnySet(isSmooth) {
		first, last = 1, 7
		mask := zero.Greater(isSmooth)
		largest := change.Add(change)
		smallest := zero.Sub(largest)
		two, four := vec.BroadcastInt16x8(2), vec.BroadcastInt16x8(4)
		// near returns the new value of a sample. The other parameter is the result of the filter.
		near := func(old, v vec.Int16x8) vec.Int16x8 {
			return old.Add(v.Sub(old).Max(smallest).Min(largest).Masked(mask))
		}
		middle := p0.Add(q0)
		sumP, sumQ := p2.Add(p1).Add(middle), q2.Add(q1).Add(middle)
		farP, farQ := p3.Add(p2), q3.Add(q2)
		rows[1] = near(p2, farP.Add(farP).Add(sumP).Add(four).ShiftAllRight(3))
		rows[2] = near(p1, sumP.Add(two).ShiftAllRight(2))
		rows[3] = near(p0, sumP.Add(p1).Add(middle).Add(q1).Add(four).ShiftAllRight(3))
		rows[4] = near(q0, sumQ.Add(q1).Add(middle).Add(p1).Add(four).ShiftAllRight(3))
		rows[5] = near(q1, sumQ.Add(two).ShiftAllRight(2))
		rows[6] = near(q2, farQ.Add(farQ).Add(sumQ).Add(four).ShiftAllRight(3))
	}

	isAdjusted := isFiltered.Sub(isSmooth)
	if !isAnySet(isAdjusted) {
		return first, last
	}
	first, last = min(first, 2), max(last, 6)
	outer, inner := q0.Sub(p0), q1.Sub(p1)
	inner = inner.Add(inner).Add(inner)
	delta := outer.ShiftAllLeft(3).Add(outer).Sub(inner).Add(vec.BroadcastInt16x8(8)).ShiftAllRight(4)
	tenfold := change.ShiftAllLeft(3).Add(change).Add(change)
	mask := isAdjusted.Masked(tenfold.Greater(delta.Abs()))
	// A delta of zero does not change a sample, thus the mask is necessary only here and for the second samples.
	delta = delta.Max(zero.Sub(change)).Min(change).Masked(zero.Greater(mask))
	limit := vec.BroadcastInt16x8(int16(most))
	rows[3], rows[4] = rows[3].Add(delta).Max(zero).Min(limit), rows[4].Sub(delta).Max(zero).Min(limit)

	side, half := vec.BroadcastInt16x8(int16((threshold+threshold>>1)>>3)), change.ShiftAllRight(1)
	negative := zero.Sub(half)
	second := func(row, v, far, near, delta, bend vec.Int16x8) vec.Int16x8 {
		mean := far.Add(near).Sub(ones).ShiftAllRight(1)
		d := mean.Sub(v).Add(delta).ShiftAllRight(1).Max(negative).Min(half)
		return row.Add(d.Masked(zero.Greater(mask)).Masked(side.Greater(bend))).Max(zero).Min(limit)
	}
	rows[2] = second(rows[2], p1, p2, p0, delta, bendP)
	rows[5] = second(rows[5], q1, q2, q0, zero.Sub(delta), bendQ)
	return first, last
}

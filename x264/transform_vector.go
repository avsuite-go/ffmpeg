// Vector code for the transforms and the quantizer of the x264 encoder
// Copyright (C) 2003-2025 x264 project
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from common/dct.c and common/quant.c in x264 core 165, commit b35605ac.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package x264

import (
	"encoding/binary"
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

// hasVectors tells if the processor can run the functions of this file. The callers use the functions directly. A call through a table
// would put the coefficients on the heap.
var hasVectors = vec.HasAVX2()

// filterLineVector is [borderLine.filter] for samples of 8 bits.
//
// Parameters: refer to filter.
func filterLineVector(line, two, three *borderLine[uint8]) {
	pixelvec.PrepareSmallVectors()
	one := vec.BroadcastUint8x16(1)
	for i := 1; i < 33; i += 16 {
		before, v, after := vec.LoadUint8x16(line[i-1:]), vec.LoadUint8x16(line[i:]), vec.LoadUint8x16(line[i+1:])
		v.Average(after).Store(two[i:])
		// The first mean value must round down, thus the code subtracts the rounding of the instruction.
		outer := before.Average(after).Sub(before.Xor(after).And(one))
		outer.Average(v).Store(three[i:])
	}
}

// These are the positions of the samples for [stepLinesVector]. A negative position gives the value zero.
var (
	evenBefore = [16]int8{1, 3, 5, 7, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
	oddBefore  = [16]int8{0, 2, 4, 6, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1, -1}
	afterFour  = [16]int8{-1, -1, -1, -1, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}
	downward   = [16]int8{14, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, -1}
)

// stepLinesVector is [stepLines] for samples of 8 bits.
//
// Parameters:
//   - steps: gets the lines.
//   - two, three, mode: refer to stepLines.
func stepLinesVector(steps *[32]uint8, two, three *borderLine[uint8], mode int) {
	const corner = lineCorner
	var first, second vec.Uint8x16
	switch mode {
	case predictVR:
		before, order := vec.LoadUint8x16(three[corner-8:]), vec.LoadInt8x16Array(&afterFour)
		first = before.PermuteOrZero(vec.LoadInt8x16Array(&evenBefore)).Or(vec.LoadUint8x16(two[corner:]).PermuteOrZero(order))
		second = before.PermuteOrZero(vec.LoadInt8x16Array(&oddBefore)).Or(vec.LoadUint8x16(three[corner:]).PermuteOrZero(order))
	case predictHD:
		first, _ = pixelvec.InterleaveBytes(vec.LoadUint8x16(two[corner-8:]), vec.LoadUint8x16(three[corner-7:]))
		second = vec.LoadUint8x16(three[corner+1:])
	case predictHU:
		order := vec.LoadInt8x16Array(&downward)
		first, second = pixelvec.InterleaveBytes(
			vec.LoadUint8x16(two[corner-16:]).PermuteOrZero(order), vec.LoadUint8x16(three[corner-16:]).PermuteOrZero(order),
		)
	}
	first.Store(steps[:])
	second.Store(steps[16:])
}

// interleaveVector is [interleave] for one row with samples of 8 bits. It returns the number of complete pairs.
//
// Parameters:
//   - dst: gets the pairs.
//   - a, b: the samples.
func interleaveVector(dst, a, b []uint8) (x int) {
	for ; x+16 <= len(a); x += 16 {
		low, high := pixelvec.InterleaveBytes(vec.LoadUint8x16(a[x:]), vec.LoadUint8x16(b[x:]))
		low.Store(dst[2*x:])
		high.Store(dst[2*x+16:])
	}
	if x+8 <= len(a) {
		low, _ := pixelvec.InterleaveBytes(load8(a[x:]), load8(b[x:]))
		low.Store(dst[2*x:])
		x += 8
	}
	return x
}

// load8 reads 8 samples.
//
// Parameters:
//   - list: the samples.
func load8(list []uint8) vec.Uint8x16 {
	return vec.Uint64x2{}.SetElem(0, binary.LittleEndian.Uint64(list)).AsUint8x16()
}

// evenThenOdd puts the samples at the even positions before the samples at the odd positions.
var evenThenOdd = [16]int8{0, 2, 4, 6, 8, 10, 12, 14, 1, 3, 5, 7, 9, 11, 13, 15}

// separateVector is [separate] for one row with samples of 8 bits. It returns the number of complete pairs.
//
// Parameters:
//   - a, b: get the samples.
//   - src: the pairs.
func separateVector(a, b, src []uint8) (x int) {
	order := vec.LoadInt8x16Array(&evenThenOdd)
	for ; x+8 <= len(a); x += 8 {
		pairs := vec.LoadUint8x16(src[2*x:]).PermuteOrZero(order).AsUint64x2()
		binary.LittleEndian.PutUint64(a[x:], pairs.GetElem(0))
		binary.LittleEndian.PutUint64(b[x:], pairs.GetElem(1))
	}
	return x
}

// columnNumbers has the number of each column.
var columnNumbers = [16]int16{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// planeVector writes a block with a slope in the two directions, for samples of 8 bits. All values are in the range of 16 bits.
//
// Parameters:
//   - dst: gets the block. The distance between two rows is outputStride.
//   - width, height: the size of the block. The width is 8 or 16.
//   - start: the value of the first sample, multiplied by 32.
//   - stepX, stepY: the difference to the subsequent column and to the subsequent row.
func planeVector(dst []uint8, width, height, start, stepX, stepY int) {
	columns := vec.LoadInt16x16Array(&columnNumbers).Mul(vec.BroadcastInt16x16(int16(stepX)))
	for y := range height {
		row := dst[y*outputStride:][:width]
		samples := pixelvec.LimitToBytes(columns.Add(vec.BroadcastInt16x16(int16(start + y*stepY))).ShiftAllRight(5))
		if width == 16 {
			samples.Store(row)
		} else {
			binary.LittleEndian.PutUint64(row, samples.AsUint64x2().GetElem(0))
		}
	}
	vec.ClearUpperHalves()
}

// lastTwice has the factor 2 for the last four values and the factor 1 for the others.
var lastTwice = [8]int16{1, 1, 1, 1, 2, 2, 2, 2}

// twoRows returns the differences of two rows with four samples.
//
// Parameters:
//   - source, output: the first row of the two blocks.
func twoRows(source, output []uint8) vec.Int16x8 {
	source, output = source[:sourceStride+4], output[:outputStride+4]
	a := uint64(binary.LittleEndian.Uint32(source)) | uint64(binary.LittleEndian.Uint32(source[sourceStride:]))<<32
	b := uint64(binary.LittleEndian.Uint32(output)) | uint64(binary.LittleEndian.Uint32(output[outputStride:]))<<32
	return vec.Uint64x2{}.SetElem(0, a).AsUint8x16().ExtendLo8ToUint16().BitsToInt16().
		Sub(vec.Uint64x2{}.SetElem(0, b).AsUint8x16().ExtendLo8ToUint16().BitsToInt16())
}

// butterflyRows4 is [butterfly4] for four columns. Then it makes the columns the rows.
//
// Parameters:
//   - upper, lower: two rows each.
//   - twice: [lastTwice].
func butterflyRows4(upper, lower, twice vec.Int16x8) (vec.Int16x8, vec.Int16x8) {
	lower = lower.AsUint8x16().AsUint32x4().PermuteScalars(2, 3, 0, 1).AsUint8x16().AsInt16x8()
	sums, differences := upper.Add(lower).AsUint64x2(), upper.Sub(lower).AsUint64x2()
	outer, inner := sums.InterleaveLo(differences).AsUint8x16().AsInt16x8(), sums.InterleaveHi(differences).AsUint8x16().AsInt16x8()
	first, last := outer.Mul(twice).Add(inner), outer.Sub(inner.Mul(twice))
	low, high := first.InterleaveLo(last), first.InterleaveHi(last)
	return low.InterleaveLo(high), low.InterleaveHi(high)
}

// transform4Vector is [transform4] for samples of 8 bits.
//
// Parameters: refer to transform4.
func transform4Vector(dst *block4, source, output []uint8) {
	twice := vec.LoadInt16x8Array(&lastTwice)
	upper, lower := butterflyRows4(twoRows(source, output), twoRows(source[2*sourceStride:], output[2*outputStride:]), twice)
	// The order of the coefficients has the columns first, thus the second result has the correct order after one more change.
	upper, lower = butterflyRows4(upper, lower, twice)
	low, high := upper.InterleaveLo(lower), upper.InterleaveHi(lower)
	upper, lower = low.InterleaveLo(high), low.InterleaveHi(high)
	upper.ExtendToInt32().Store(dst[:])
	lower.ExtendToInt32().Store(dst[8:])
	vec.ClearUpperHalves()
}

// inverseRows4 is one direction of the inverse transform for four columns.
//
// Parameters:
//   - a, b, c, d: the rows.
//   - one: the number 1 in all elements.
func inverseRows4(a, b, c, d vec.Int32x4, one vec.Uint32x4) (vec.Int32x4, vec.Int32x4, vec.Int32x4, vec.Int32x4) {
	sum, difference := a.Add(c), a.Sub(c)
	odd0, odd1 := b.Add(d.ShiftRight(one)), b.ShiftRight(one).Sub(d)
	return sum.Add(odd0), difference.Add(odd1), difference.Sub(odd1), sum.Sub(odd0)
}

// addInverse4Vector is [addInverse4] for samples of 8 bits.
//
// Parameters: refer to addInverse4.
func addInverse4Vector(output []uint8, src *block4) {
	pixelvec.PrepareSmallVectors()
	output = output[:3*outputStride+4]
	one := vec.BroadcastUint32x4(1)
	a, b, c, d := inverseRows4(vec.LoadInt32x4(src[:]), vec.LoadInt32x4(src[4:]), vec.LoadInt32x4(src[8:]), vec.LoadInt32x4(src[12:]), one)
	// The columns become the rows.
	low, high, low2, high2 := a.InterleaveLo(c), a.InterleaveHi(c), b.InterleaveLo(d), b.InterleaveHi(d)
	a, b, c, d = low.InterleaveLo(low2), low.InterleaveHi(low2), high.InterleaveLo(high2), high.InterleaveHi(high2)
	a, b, c, d = inverseRows4(a.Add(vec.BroadcastInt32x4(32)), b, c, d, one)
	six := vec.BroadcastUint32x4(6)
	upper := a.ShiftRight(six).SaturateToInt16Concat(b.ShiftRight(six))
	lower := c.ShiftRight(six).SaturateToInt16Concat(d.ShiftRight(six))
	zero, most := vec.Int16x8{}, vec.BroadcastInt16x8(255)
	for i, change := range [2]vec.Int16x8{upper, lower} {
		rows := output[2*i*outputStride:][:outputStride+4]
		old := uint64(binary.LittleEndian.Uint32(rows)) | uint64(binary.LittleEndian.Uint32(rows[outputStride:]))<<32
		v := vec.Uint64x2{}.SetElem(0, old).AsUint8x16().ExtendLo8ToUint16().BitsToInt16().AddSaturated(change).Max(zero).Min(most)
		changed := v.AsUint8x16().PermuteOrZero(vec.LoadInt8x16Array(&pixelvec.LowBytes)).AsUint64x2().GetElem(0)
		binary.LittleEndian.PutUint32(rows, uint32(changed))
		binary.LittleEndian.PutUint32(rows[outputStride:], uint32(changed>>32))
	}
}

// butterflyRows8 is [butterfly8] for eight columns.
//
// Parameters:
//   - r: the rows. They change to the result.
func butterflyRows8(r *pixelvec.WordRows) {
	r0, r1, r2, r3, r4, r5, r6, r7 := r[0], r[1], r[2], r[3], r[4], r[5], r[6], r[7]
	s07, s16, s25, s34 := r0.Add(r7), r1.Add(r6), r2.Add(r5), r3.Add(r4)
	a0, a1, a2, a3 := s07.Add(s34), s16.Add(s25), s07.Sub(s34), s16.Sub(s25)
	d07, d16, d25, d34 := r0.Sub(r7), r1.Sub(r6), r2.Sub(r5), r3.Sub(r4)
	a4 := d16.Add(d25).Add(d07.Add(d07.ShiftAllRight(1)))
	a5 := d07.Sub(d34).Sub(d25.Add(d25.ShiftAllRight(1)))
	a6 := d07.Add(d34).Sub(d16.Add(d16.ShiftAllRight(1)))
	a7 := d16.Sub(d25).Add(d34.Add(d34.ShiftAllRight(1)))
	r[0], r[1], r[2], r[3] = a0.Add(a1), a4.Add(a7.ShiftAllRight(2)), a2.Add(a3.ShiftAllRight(1)), a5.Add(a6.ShiftAllRight(2))
	r[4], r[5], r[6], r[7] = a0.Sub(a1), a6.Sub(a5.ShiftAllRight(2)), a2.ShiftAllRight(1).Sub(a3), a4.ShiftAllRight(2).Sub(a7)
}

// transform8Vector is [transform8] for samples of 8 bits.
//
// Parameters: refer to transform8.
func transform8Vector(dst *block8, source, output []uint8) {
	source, output = source[:7*sourceStride+8], output[:7*outputStride+8]
	var rows pixelvec.WordRows
	for y := range rows {
		s := vec.Uint64x2{}.SetElem(0, binary.LittleEndian.Uint64(source[y*sourceStride:]))
		o := vec.Uint64x2{}.SetElem(0, binary.LittleEndian.Uint64(output[y*outputStride:]))
		rows[y] = s.AsUint8x16().ExtendLo8ToUint16().BitsToInt16().Sub(o.AsUint8x16().ExtendLo8ToUint16().BitsToInt16())
	}
	butterflyRows8(&rows)
	rows.Transpose()
	butterflyRows8(&rows)
	for i := range rows {
		rows[i].ExtendToInt32().Store(dst[8*i:])
	}
	vec.ClearUpperHalves()
}

// inverseRows8 is [inverseButterfly8] for eight columns.
//
// Parameters:
//   - r: the rows. They change to the result.
func inverseRows8(r *pixelvec.WordRows) {
	r0, r1, r2, r3, r4, r5, r6, r7 := r[0], r[1], r[2], r[3], r[4], r[5], r[6], r[7]
	a0, a2, a4, a6 := r0.Add(r4), r0.Sub(r4), r2.ShiftAllRight(1).Sub(r6), r6.ShiftAllRight(1).Add(r2)
	b0, b2, b4, b6 := a0.Add(a6), a2.Add(a4), a2.Sub(a4), a0.Sub(a6)
	a1 := r5.Sub(r3).Sub(r7).Sub(r7.ShiftAllRight(1))
	a3 := r1.Add(r7).Sub(r3).Sub(r3.ShiftAllRight(1))
	a5 := r7.Sub(r1).Add(r5).Add(r5.ShiftAllRight(1))
	a7 := r3.Add(r5).Add(r1).Add(r1.ShiftAllRight(1))
	b1, b3, b5, b7 := a7.ShiftAllRight(2).Add(a1), a3.Add(a5.ShiftAllRight(2)), a3.ShiftAllRight(2).Sub(a5), a7.Sub(a1.ShiftAllRight(2))
	r[0], r[1], r[2], r[3] = b0.Add(b7), b2.Add(b5), b4.Add(b3), b6.Add(b1)
	r[4], r[5], r[6], r[7] = b6.Sub(b1), b4.Sub(b3), b2.Sub(b5), b0.Sub(b7)
}

// addInverse8Vector is [addInverse8] for samples of 8 bits. The coefficients of such samples have a maximum of 16 bits.
//
// Parameters: refer to addInverse8.
func addInverse8Vector(output []uint8, src *block8) {
	pixelvec.PrepareSmallVectors()
	output = output[:7*outputStride+8]
	var rows pixelvec.WordRows
	for i := range rows {
		rows[i] = vec.LoadInt32x4(src[8*i:]).SaturateToInt16Concat(vec.LoadInt32x4(src[8*i+4:]))
	}
	inverseRows8(&rows)
	rows.Transpose()
	rows[0] = rows[0].Add(vec.BroadcastInt16x8(32)) // This value rounds the result.
	inverseRows8(&rows)
	zero, most := vec.Int16x8{}, vec.BroadcastInt16x8(255)
	low := vec.LoadInt8x16Array(&pixelvec.LowBytes)
	for y := range rows {
		row := output[y*outputStride:][:8]
		old := vec.Uint64x2{}.SetElem(0, binary.LittleEndian.Uint64(row)).AsUint8x16().ExtendLo8ToUint16().BitsToInt16()
		changed := old.Add(rows[y].ShiftAllRight(6)).Max(zero).Min(most).AsUint8x16().PermuteOrZero(low)
		binary.LittleEndian.PutUint64(row, changed.AsUint64x2().GetElem(0))
	}
}

// quantizeVector is [quantize] for a number of coefficients that is a multiple of 8.
//
// Parameters: refer to quantize.
func quantizeVector(d []int32, factors, bias []uint32) bool {
	factors, bias = factors[:len(d)], bias[:len(d)]
	var all vec.Int32x8
	for i := 0; i+8 <= len(d); i += 8 {
		v := vec.LoadInt32x8(d[i:])
		sign := v.ShiftAllRight(31)
		size := v.Xor(sign).Sub(sign).ToBits()
		level := size.Add(vec.LoadUint32x8(bias[i:])).Mul(vec.LoadUint32x8(factors[i:])).ShiftAllRight(16).BitsToInt32()
		level = level.Xor(sign).Sub(sign)
		level.Store(d[i:])
		all = all.Or(level)
	}
	half := all.GetLo().Or(all.GetHi()).AsUint64x2()
	nonzero := half.GetElem(0)|half.GetElem(1) != 0
	vec.ClearUpperHalves()
	return nonzero
}

// dequantizeVector is [dequantize] for a number of levels that is a multiple of 8.
//
// Parameters: refer to dequantize.
func dequantizeVector(d, factors []int32, shift int) {
	factors = factors[:len(d)]
	left, right, round := vec.BroadcastUint32x8(uint32(max(shift, 0))), vec.BroadcastUint32x8(uint32(max(-shift, 0))), vec.BroadcastInt32x8(1<<max(-shift, 0)>>1)
	for i := 0; i+8 <= len(d); i += 8 {
		v := vec.LoadInt32x8(d[i:]).Mul(vec.LoadInt32x8(factors[i:])).ShiftLeft(left)
		v.Add(round).ShiftRight(right).Store(d[i:])
	}
	vec.ClearUpperHalves()
}

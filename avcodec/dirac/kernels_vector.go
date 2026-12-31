// The functions of Dirac for many pixels, with vectors
// Copyright (C) 2009 David Conrad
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

// Ported to Go from libavcodec/diracdsp.c and libavcodec/dirac_dwt_template.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package dirac

import (
	"math/bits"
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	supported := vec.HasAVX2()
	filterHalf.Add(vec.NameAVX2, filterHalfAVX2, supported)
	mixSamples.Add(vec.NameAVX2, mixSamplesAVX2, supported)
	accumulate.Add(vec.NameAVX2, accumulateAVX2, supported)
	addRow.Add(vec.NameAVX2, addRowAVX2, supported)
	putWords.Add(vec.NameAVX2, putWordsAVX2, supported)
	liftWords.Add(vec.NameAVX2, liftWordsAVX2, supported)
	liftLongs.Add(vec.NameAVX2, liftLongsAVX2, supported)
	widenWords.Add(vec.NameAVX2, widenWordsAVX2, supported)
	interleaveWords.Add(vec.NameAVX2, interleaveWordsAVX2, supported)
	interleaveLongs.Add(vec.NameAVX2, interleaveLongsAVX2, supported)
	measureBand.Add(vec.NameAVX2, measureBandAVX2, supported)
}

const (
	lanes     = 16 // The number of pixels in a vector.
	longLanes = 8  // The number of coefficients with 32 bits in a vector.
)

// loadWords reads 16 pixels.
//
// Parameters:
//   - pix: the pixels.
func loadWords(pix []byte) vec.Int16x16 { return vec.LoadUint8x16(pix).ExtendToUint16().BitsToInt16() }

// filterHalfAVX2 is the AVX2 version of [filterHalf].
//
// Parameters: refer to filterHalfPlain.
func filterHalfAVX2(dst []byte, rows *[2 * halfTaps][]byte) {
	first, second, third := vec.BroadcastInt16x16(21), vec.BroadcastInt16x16(7), vec.BroadcastInt16x16(3)
	round := vec.BroadcastInt16x16(16)
	pair := func(i, x int) vec.Int16x16 {
		return loadWords(rows[halfTaps-1-i][x:]).Add(loadWords(rows[halfTaps+i][x:]))
	}
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		sum := pair(0, x).Mul(first).Sub(pair(1, x).Mul(second)).Add(pair(2, x).Mul(third)).Sub(pair(3, x)).Add(round)
		pixelvec.LimitToBytes(sum.ShiftAllRight(5)).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	if x < len(dst) {
		var rest [2 * halfTaps][]byte
		for i, row := range rows {
			rest[i] = row[x:]
		}
		filterHalfPlain(dst[x:], &rest)
	}
}

// fits tells if a function can read full vectors to the end of each row of a block.
//
// Parameters:
//   - size: the number of pixels in memory.
//   - stride: the distance between two rows.
//   - width, height: the size of the block.
func fits(size, stride, width, height int) bool {
	return height > 0 && size >= (height-1)*stride+(width+lanes-1)&^(lanes-1)
}

// mixSamplesAVX2 is the AVX2 version of [mixSamples].
//
// Parameters: refer to mixSamplesPlain.
func mixSamplesAVX2(dst []byte, samples *[4]sample, count, width, height int) {
	wide := (width + lanes - 1) &^ (lanes - 1)
	canFit := fits(len(dst), maxBlock, width, height)
	for _, s := range samples[:count] {
		canFit = canFit && fits(len(s.pix), s.stride, width, height)
	}
	if !canFit {
		mixSamplesPlain(dst, samples, count, width, height)
		return
	}
	var in [4]pixelvec.View
	var factors [4]vec.Uint16x16
	for i, s := range samples[:count] {
		in[i], factors[i] = pixelvec.NewView(s.pix, s.stride, wide, height), vec.BroadcastUint16x16(uint16(s.factor))
	}
	out := pixelvec.NewView(dst, maxBlock, wide, height)
	first, second := samples[0].stride, samples[1].stride
	switch {
	case count == 2 && samples[0].factor == samples[1].factor:
		for y := range height {
			for x := 0; x < wide; x += lanes {
				out.Store16(y*maxBlock+x, in[0].Load16(y*first+x).Average(in[1].Load16(y*second+x)))
			}
		}
	default:
		round := vec.BroadcastUint16x16(8)
		for y := range height {
			for x := 0; x < wide; x += lanes {
				sum := in[0].Load16(y*first + x).ExtendToUint16().Mul(factors[0]).Add(round)
				sum = sum.Add(in[1].Load16(y*second + x).ExtendToUint16().Mul(factors[1]))
				for i := 2; i < count; i++ {
					sum = sum.Add(in[i].Load16(y*samples[i].stride + x).ExtendToUint16().Mul(factors[i]))
				}
				out.Store16(y*maxBlock+x, pixelvec.ToBytes(sum.ShiftAllRight(4)))
			}
		}
	}
	vec.ClearUpperHalves()
}

// accumulateAVX2 is the AVX2 version of [accumulate]. It can also add pixels after the end of the row, because their weights are zero.
//
// Parameters: refer to accumulatePlain.
func accumulateAVX2(sums []uint16, stride int, pix []byte, pixStride int, overlap []uint8, width, height int) {
	if !fits(len(pix), pixStride, width, height) || !fits(len(sums), stride, width, height) {
		accumulatePlain(sums, stride, pix, pixStride, overlap, width, height)
		return
	}
	wide := (width + lanes - 1) &^ (lanes - 1)
	in, factors := pixelvec.NewView(pix, pixStride, wide, height), pixelvec.NewView(overlap, maxBlock, wide, height)
	for y := range height {
		out := sums[y*stride:][:wide]
		for x := 0; x < wide; x += lanes {
			product := in.Load16(y*pixStride + x).ExtendToUint16().Mul(factors.Load16(y*maxBlock + x).ExtendToUint16())
			product.Add(vec.LoadUint16x16(out[x:])).Store(out[x:])
		}
	}
	vec.ClearUpperHalves()
}

// addRowAVX2 is the AVX2 version of [addRow].
//
// Parameters: refer to addRowPlain.
func addRowAVX2(dst []byte, sums []uint16, residual []int16) {
	one := vec.BroadcastUint16x16(1)
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		// Two steps, because the sum can have 17 bits.
		predicted := vec.LoadUint16x16(sums[x:]).ShiftAllRight(weightShift - 1).Add(one).ShiftAllRight(1)
		pixelvec.LimitToBytes(predicted.BitsToInt16().AddSaturated(vec.LoadInt16x16(residual[x:]))).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	addRowPlain(dst[x:], sums[x:], residual[x:])
}

// putWordsAVX2 is the AVX2 version of [putWords].
//
// Parameters: refer to putWordsPlain.
func putWordsAVX2(dst []byte, src []int16) {
	middle := vec.BroadcastInt16x16(128)
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		pixelvec.LimitToBytes(vec.LoadInt16x16(src[x:]).AddSaturated(middle)).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	putWordsPlain(dst[x:], src[x:])
}

// after returns the neighbors of the remaining coefficients.
//
// Parameters:
//   - pairs: the number of pairs of rows.
//   - x: the number of coefficients that are complete.
func (n *neighbors[T]) after(pairs, x int) *neighbors[T] {
	rest := new(neighbors[T])
	for i, pair := range n[:pairs] {
		rest[i] = [2][]T{pair[0][x:], pair[1][x:]}
	}
	return rest
}

// liftWordsAVX2 is the AVX2 version of [liftWords].
//
// Parameters: refer to liftPlain.
func liftWordsAVX2(dst []int16, n *neighbors[int16], t *taps, bits uint) {
	x, pairs := 0, (t.reach+1)/2
	switch {
	case bits != 16:
	case pairs == 1 && t.factors[0] == 1 && t.shift <= 2:
		x = liftMean(dst, n[0][0], n[0][1], t)
	default:
		x = liftProducts(dst, n, t, pairs)
	}
	vec.ClearUpperHalves()
	if x < len(dst) {
		liftPlain(dst[x:], n.after(pairs, x), t, bits)
	}
}

// liftMean applies a filter that calculates one half or one fourth of the sum of two neighbors. It returns the number of coefficients
// that are complete.
//
// Parameters:
//   - dst: the coefficients.
//   - before, after: the neighbors.
//   - t: the filter.
func liftMean(dst, before, after []int16, t *taps) int {
	var sign, one vec.Int16x16 // All bits are 1 to subtract the result.
	if t.isNegative {
		sign = vec.BroadcastInt16x16(-1)
	}
	one = vec.BroadcastInt16x16(1)
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		a, b := vec.LoadInt16x16(before[x:]), vec.LoadInt16x16(after[x:])
		half := a.And(b).Add(a.Xor(b).ShiftAllRight(1)) // The sum can have 17 bits.
		if t.shift == 2 {
			half = half.Add(one).ShiftAllRight(1)
		} else {
			half = half.Add(a.Xor(b).And(one))
		}
		vec.LoadInt16x16(dst[x:]).Add(half.Xor(sign)).Sub(sign).Store(dst[x:])
	}
	return x
}

// liftProducts applies all other filters. It returns the number of coefficients that are complete.
//
// Parameters:
//   - dst: the coefficients.
//   - n: the neighbors.
//   - t: the filter.
//   - pairs: the number of pairs of neighbors.
func liftProducts(dst []int16, n *neighbors[int16], t *taps, pairs int) int {
	var sign vec.Int16x16 // All bits are 1 to subtract the result.
	if t.isNegative {
		sign = vec.BroadcastInt16x16(-1)
	}
	var factors [4]vec.Int16x16
	for i := range factors {
		factors[i] = vec.BroadcastInt16x16(t.factors[i])
	}
	round, shift := vec.BroadcastInt32x8(t.round), vec.BroadcastUint32x8(uint32(t.shift))
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		low, high := round, round
		for i := range pairs {
			a, b := vec.LoadInt16x16(n[i][0][x:]), vec.LoadInt16x16(n[i][1][x:])
			low = low.Add(a.InterleaveLoGrouped(b).DotProductPairs(factors[i&3]))
			high = high.Add(a.InterleaveHiGrouped(b).DotProductPairs(factors[i&3]))
		}
		// The result keeps only the low 16 bits.
		low = low.ShiftRight(shift).ShiftAllLeft(16).ShiftAllRight(16)
		high = high.ShiftRight(shift).ShiftAllLeft(16).ShiftAllRight(16)
		sum := low.SaturateToInt16ConcatGrouped(high)
		vec.LoadInt16x16(dst[x:]).Add(sum.Xor(sign)).Sub(sign).Store(dst[x:])
	}
	return x
}

// liftLongsAVX2 is the AVX2 version of [liftLongs].
//
// Parameters: refer to liftPlain.
func liftLongsAVX2(dst []int32, n *neighbors[int32], t *taps, bits uint) {
	var sign vec.Int32x8 // All bits are 1 to subtract the result.
	if t.isNegative {
		sign = vec.BroadcastInt32x8(-1)
	}
	var factors [4]vec.Int32x8
	for i := range factors {
		factors[i] = vec.BroadcastInt32x8(int32(t.factors[i]))
	}
	round, shift := vec.BroadcastInt32x8(t.round), vec.BroadcastUint32x8(uint32(t.shift))
	unused := vec.BroadcastUint32x8(uint32(32 - bits))
	x, pairs := 0, (t.reach+1)/2
	for ; x+longLanes <= len(dst); x += longLanes {
		sum := round
		for i := range pairs {
			both := vec.LoadInt32x8(n[i][0][x:]).Add(vec.LoadInt32x8(n[i][1][x:]))
			if t.factors[i] != 1 {
				both = both.Mul(factors[i&3])
			}
			sum = sum.Add(both)
		}
		v := vec.LoadInt32x8(dst[x:]).Add(sum.ShiftRight(shift).Xor(sign)).Sub(sign)
		v.ShiftLeft(unused).ShiftRight(unused).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	if x < len(dst) {
		liftPlain(dst[x:], n.after(pairs, x), t, bits)
	}
}

// widenWordsAVX2 is the AVX2 version of [widenWords].
//
// Parameters: refer to widenPlain.
func widenWordsAVX2(dst []int32, src []int16) {
	x := 0
	for ; x+longLanes <= len(dst); x += longLanes {
		vec.LoadInt16x8(src[x:]).ExtendToInt32().Store(dst[x:])
	}
	vec.ClearUpperHalves()
	widenPlain(dst[x:], src[x:])
}

// interleaveWordsAVX2 is the AVX2 version of [interleaveWords].
//
// Parameters: refer to interleavePlain.
func interleaveWordsAVX2(dst []int16, low, high []int32, shift uint, round int32) {
	add, unused, words := vec.BroadcastInt32x8(round), vec.BroadcastUint32x8(uint32(shift)), vec.BroadcastInt32x8(1<<16-1)
	x := 0
	for ; 2*(x+longLanes) <= len(dst); x += longLanes {
		even := vec.LoadInt32x8(low[x:]).Add(add).ShiftRight(unused)
		odd := vec.LoadInt32x8(high[x:]).Add(add).ShiftRight(unused)
		even.And(words).Or(odd.ShiftAllLeft(16)).AsInt16x16().Store(dst[2*x:])
	}
	vec.ClearUpperHalves()
	interleavePlain(dst[2*x:], low[x:], high[x:], shift, round)
}

// interleaveLongsAVX2 is the AVX2 version of [interleaveLongs].
//
// Parameters: refer to interleavePlain.
func interleaveLongsAVX2(dst, low, high []int32, shift uint, round int32) {
	add, unused := vec.BroadcastInt32x8(round), vec.BroadcastUint32x8(uint32(shift))
	x := 0
	for ; 2*(x+longLanes) <= len(dst); x += longLanes {
		even := vec.LoadInt32x8(low[x:]).Add(add).ShiftRight(unused)
		odd := vec.LoadInt32x8(high[x:]).Add(add).ShiftRight(unused)
		first, second := even.InterleaveLoGrouped(odd), even.InterleaveHiGrouped(odd)
		first.ConcatPermute128Scalars(0, 2, second).Store(dst[2*x:])
		first.ConcatPermute128Scalars(1, 3, second).Store(dst[2*x+longLanes:])
	}
	vec.ClearUpperHalves()
	interleavePlain(dst[2*x:], low[x:], high[x:], shift, round)
}

// measureBandAVX2 is the AVX2 version of [measureBand].
//
// Parameters: refer to measureBandPlain.
func measureBandAVX2(values, limits []int32) int {
	size, end := 0, len(values)&^(longLanes-1)
	for i, limit := range limits {
		below, count := vec.BroadcastInt32x8(limit-1), 0
		for x := 0; x < end; x += longLanes {
			count += bits.OnesCount8(vec.LoadInt32x8(values[x:]).Abs().Greater(below).ToBits())
		}
		if count == 0 {
			break
		}
		if i == 0 {
			size = count
		}
		size += 2 * count
	}
	vec.ClearUpperHalves()
	return size + end + measureBandPlain(values[end:], limits)
}

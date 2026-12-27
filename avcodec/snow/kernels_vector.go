// The functions of Snow for many pixels, with vectors
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snow.c and libavcodec/snow_dwt.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package snow

import (
	"math/bits"
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	supported := vec.HasAVX2()
	filterPixels.Add(vec.NameAVX2, filterPixelsAVX2, supported)
	filterBoth.Add(vec.NameAVX2, filterBothAVX2, supported)
	mixPoints.Add(vec.NameAVX2, mixPointsAVX2, supported)
	joinBlocks.Add(vec.NameAVX2, joinBlocksAVX2, supported)
	putRow.Add(vec.NameAVX2, putRowAVX2, supported)
	lift.Add(vec.NameAVX2, liftAVX2, supported)
	interleave.Add(vec.NameAVX2, interleaveAVX2, supported)
}

// All blocks have 16 or fewer columns. Thus, the functions use one vector for each row, and the memory must have space for it.

// tapWords has a vector for each factor of a filter.
type tapWords [reach + 1]vec.Int16x16

// load copies the factors of a filter.
//
// Parameters:
//   - t: the filter.
func (w *tapWords) load(t *taps) {
	for i, factor := range t {
		w[i] = vec.BroadcastInt16x16(int16(factor))
	}
}

// sum calculates a filter. The results have only the lowest 16 bits.
//
// Parameters:
//   - v: the pixels.
//   - at: the position of the first pixel.
//   - step: the distance between two pixels for the filter.
func (w *tapWords) sum(v pixelvec.View, at, step int) vec.Int16x16 {
	pair := func(i int) vec.Int16x16 {
		return v.Load16(at + (reach-i)*step).ExtendToUint16().Add(v.Load16(at + (reach+1+i)*step).ExtendToUint16()).BitsToInt16()
	}
	return pair(0).Mul(w[0]).Add(pair(1).Mul(w[1])).Add(pair(2).Mul(w[2])).Add(pair(3).Mul(w[3]))
}

// filterPixelsAVX2 is the AVX2 version of [filterPixels].
//
// Parameters: refer to filterPixelsPlain.
func filterPixelsAVX2(dst, src []uint8, step, stride, width, height int, t *taps) {
	size := 0
	for _, factor := range t {
		size += max(int(factor), -int(factor))
	}
	total := (height-1)*stride + (2*reach+1)*step + lanes
	// The sums must have 16 bits.
	if size > 64 || len(src) < total {
		filterPixelsPlain(dst, src, step, stride, width, height, t)
		return
	}
	in, out := pixelvec.NewView(src, 0, total, 1), pixelvec.NewView(dst, lineSize, lanes, height)
	var w tapWords
	w.load(t)
	round := vec.BroadcastInt16x16(32)
	for y := range height {
		out.Store16(y*lineSize, pixelvec.LimitToBytes(w.sum(in, y*stride, step).AddSaturated(round).ShiftAllRight(6)))
	}
	vec.ClearUpperHalves()
}

// filterBothAVX2 is the AVX2 version of [filterBoth].
//
// Parameters: refer to filterPixelsPlain.
func filterBothAVX2(dst, src []uint8, stride, width, height int, t *taps) {
	const rows = blockSize + 2*reach + 1
	total := (height+2*reach)*stride + 2*reach + 1 + lanes
	if len(src) < total {
		filterBothPlain(dst, src, stride, width, height, t)
		return
	}
	in, out := pixelvec.NewView(src, 0, total, 1), pixelvec.NewView(dst, lineSize, lanes, height)
	var w tapWords
	w.load(t)
	var sums [rows][lanes]int16
	for y := range min(height+2*reach+1, rows) {
		w.sum(in, y*stride, 1).StoreArray(&sums[y])
	}
	round := vec.BroadcastInt32x8(1 << 11)
	for y := range min(height, blockSize) {
		low, high := round, round
		for i := range w {
			a, b := vec.LoadInt16x16Array(&sums[y+reach-i]), vec.LoadInt16x16Array(&sums[y+reach+1+i])
			low = low.Add(a.InterleaveLoGrouped(b).DotProductPairs(w[i]))
			high = high.Add(a.InterleaveHiGrouped(b).DotProductPairs(w[i]))
		}
		out.Store16(y*lineSize, pixelvec.LimitToBytes(low.ShiftAllRight(12).SaturateToInt16ConcatGrouped(high.ShiftAllRight(12))))
	}
	vec.ClearUpperHalves()
}

// mixPointsAVX2 is the AVX2 version of [mixPoints].
//
// Parameters: refer to mixPointsPlain.
func mixPointsAVX2(dst []uint8, points *[4]point, count, width, height int) {
	var in [4]pixelvec.View
	var weights [4]vec.Uint16x16
	for i, p := range points[:count] {
		if len(p.pix) < (height-1)*p.stride+lanes {
			mixPointsPlain(dst, points, count, width, height)
			return
		}
		in[i], weights[i] = pixelvec.NewView(p.pix, p.stride, lanes, height), vec.BroadcastUint16x16(uint16(p.weight))
	}
	out := pixelvec.NewView(dst, lineSize, lanes, height)
	round := vec.BroadcastUint16x16(32)
	for y := range height {
		total := round
		for i := range count {
			total = total.Add(in[i].Load16(y * points[i].stride).ExtendToUint16().Mul(weights[i]))
		}
		out.Store16(y*lineSize, pixelvec.ToBytes(total.ShiftAllRight(6)))
	}
	vec.ClearUpperHalves()
}

// joinBlocksAVX2 is the AVX2 version of [joinBlocks].
//
// Parameters: refer to joinBlocksPlain.
func joinBlocksAVX2(dst []uint8, stride int, residual []int16, residualStride int, parts *[4]part, size, width, height int) {
	canFit := width <= lanes && len(residual) >= (height-1)*residualStride+lanes
	for i := range parts {
		p := &parts[i]
		canFit = canFit && len(p.pix) >= (height-1)*p.stride+lanes && len(p.weights) >= (height-1)*size+lanes
	}
	if !canFit {
		joinBlocksPlain(dst, stride, residual, residualStride, parts, size, width, height)
		return
	}
	var in, weights [4]pixelvec.View
	for i := range parts {
		p := &parts[i]
		in[i], weights[i] = pixelvec.NewView(p.pix, p.stride, lanes, height), pixelvec.NewView(p.weights, size, lanes, height)
	}
	out := pixelvec.NewView(dst, stride, width, height)
	round := vec.BroadcastInt16x16(1 << (fractionBits - 1))
	for y := range height {
		product := func(i int) vec.Uint16x16 {
			return in[i].Load16(y * parts[i].stride).ExtendToUint16().Mul(weights[i].Load16(y * size).ExtendToUint16())
		}
		total := product(0).Add(product(1)).Add(product(2)).Add(product(3)).ShiftAllRight(2).BitsToInt16()
		total = total.AddSaturated(vec.LoadInt16x16(residual[y*residualStride:])).AddSaturated(round).ShiftAllRight(fractionBits)
		if pix := pixelvec.LimitToBytes(total); bits.OnesCount(uint(width)) == 1 && width > 1 {
			out.StorePart(y*stride, width, pix)
		} else { // This is the last block of a row.
			var all [lanes]uint8
			pix.StoreArray(&all)
			copy(dst[y*stride:][:width], all[:])
		}
	}
	vec.ClearUpperHalves()
}

// putRowAVX2 is the AVX2 version of [putRow].
//
// Parameters: refer to putRowPlain.
func putRowAVX2(dst []uint8, src []int16) {
	middle := vec.BroadcastInt16x16(128<<fractionBits + 1<<(fractionBits-1))
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		pixelvec.LimitToBytes(vec.LoadInt16x16(src[x:]).AddSaturated(middle).ShiftAllRight(fractionBits)).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	putRowPlain(dst[x:], src[x:])
}

// liftAVX2 is the AVX2 version of [lift].
//
// Parameters: refer to liftPlain.
func liftAVX2(dst, before, after []int16, s *lifting) {
	var sign vec.Int16x16 // All bits are 1 to subtract the result.
	if s.isNegative {
		sign = vec.BroadcastInt16x16(-1)
	}
	factor, own := vec.BroadcastInt16x16(int16(s.factor)), vec.BroadcastInt16x16(int16(s.own))
	round, shift, zero := vec.BroadcastInt32x8(s.round), vec.BroadcastUint32x8(uint32(s.shift)), vec.BroadcastInt16x16(0)
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		v, a, b := vec.LoadInt16x16(dst[x:]), vec.LoadInt16x16(before[x:]), vec.LoadInt16x16(after[x:])
		low := a.InterleaveLoGrouped(b).DotProductPairs(factor).Add(round)
		high := a.InterleaveHiGrouped(b).DotProductPairs(factor).Add(round)
		if s.own != 0 {
			low = low.Add(v.InterleaveLoGrouped(zero).DotProductPairs(own))
			high = high.Add(v.InterleaveHiGrouped(zero).DotProductPairs(own))
		}
		// The result keeps only the lowest 16 bits.
		low = low.ShiftRight(shift).ShiftAllLeft(16).ShiftAllRight(16)
		high = high.ShiftRight(shift).ShiftAllLeft(16).ShiftAllRight(16)
		v.Add(low.SaturateToInt16ConcatGrouped(high).Xor(sign)).Sub(sign).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	liftPlain(dst[x:], before[x:], after[x:], s)
}

// interleaveAVX2 is the AVX2 version of [interleave].
//
// Parameters: refer to interleavePlain.
func interleaveAVX2(dst, low, high []int16) {
	const half = lanes / 2
	x := 0
	for ; x+lanes <= len(high); x += lanes {
		a, b := vec.LoadInt16x16(low[x:]), vec.LoadInt16x16(high[x:])
		first, second := a.InterleaveLoGrouped(b), a.InterleaveHiGrouped(b)
		out := dst[2*x:][:2*lanes]
		first.GetLo().Store(out)
		second.GetLo().Store(out[half:])
		first.GetHi().Store(out[2*half:])
		second.GetHi().Store(out[3*half:])
	}
	vec.ClearUpperHalves()
	interleavePlain(dst[2*x:], low[x:], high[x:])
}

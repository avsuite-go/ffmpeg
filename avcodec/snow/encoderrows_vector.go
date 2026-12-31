// Fast functions of the Snow encoder with vectors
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

// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.
// Ported to Go from libavcodec/snowenc.c and libavcodec/snow_dwt.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package snow

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	supported := vec.HasAVX2()
	split.Add(vec.NameAVX2, splitAVX2, supported)
	separate.Add(vec.NameAVX2, separateAVX2, supported)
	quantize.Add(vec.NameAVX2, quantizeAVX2, supported)
	markNonzero.Add(vec.NameAVX2, markNonzeroAVX2, supported)
	mixBlocks.Add(vec.NameAVX2, mixBlocksAVX2, supported)
	blend.Add(vec.NameAVX2, blendAVX2, supported)
	subtract.Add(vec.NameAVX2, subtractAVX2, supported)
	addRow.Add(vec.NameAVX2, addRowAVX2, supported)
	narrow.Add(vec.NameAVX2, narrowAVX2, supported)
}

// longLanes is the number of coefficients of the encoder in a vector.
const longLanes = 8

// splitAVX2 is the AVX2 version of [split].
//
// Parameters: refer to splitPlain.
func splitAVX2(dst, before, after []int32, s *splitting) {
	x := 0
	round := vec.BroadcastInt32x8(s.round)
	if s.isScaled {
		inverse, divisor := vec.BroadcastFloat32x8(1.0/scaledDivisor), vec.BroadcastInt32x8(scaledDivisor)
		for ; x+longLanes <= len(dst); x += longLanes {
			sum := vec.LoadInt32x8(before[x:]).Add(vec.LoadInt32x8(after[x:]))
			v := vec.LoadInt32x8(dst[x:]).Mul(vec.BroadcastInt32x8(scaledOwn)).Sub(sum).Add(round)
			// The quotient of the numbers with a decimal point can be wrong by one. The remainder shows this.
			quotient := v.ConvertToFloat32().Mul(inverse).ConvertToInt32()
			rest := v.Sub(quotient.Mul(divisor))
			quotient = quotient.Add(rest.ShiftAllRight(31)).Sub(rest.GreaterEqual(divisor).ToInt32x8())
			quotient.Store(dst[x:])
		}
	} else {
		var sign vec.Int32x8 // All bits are 1 to subtract the result.
		if s.isNegative {
			sign = vec.BroadcastInt32x8(-1)
		}
		factor, shift := vec.BroadcastInt32x8(s.factor), vec.BroadcastUint32x8(uint32(s.shift))
		for ; x+longLanes <= len(dst); x += longLanes {
			sum := vec.LoadInt32x8(before[x:]).Add(vec.LoadInt32x8(after[x:]))
			change := sum.Mul(factor).Add(round).ShiftRight(shift)
			vec.LoadInt32x8(dst[x:]).Add(change.Xor(sign)).Sub(sign).Store(dst[x:])
		}
	}
	vec.ClearUpperHalves()
	splitPlain(dst[x:], before[x:], after[x:], s)
}

// separateAVX2 is the AVX2 version of [separate].
//
// Parameters: refer to separatePlain.
func separateAVX2(low, high, src []int32) {
	x := 0
	for ; x+longLanes <= len(high); x += longLanes {
		a, b := vec.LoadInt32x8(src[2*x:]), vec.LoadInt32x8(src[2*x+longLanes:])
		first, second := a.ConcatPermute128Scalars(0, 2, b), a.ConcatPermute128Scalars(1, 3, b)
		even := first.ConcatPermuteScalarsGrouped(0, 2, 4, 6, second)
		odd := first.ConcatPermuteScalarsGrouped(1, 3, 5, 7, second)
		even.Store(low[x:])
		odd.Store(high[x:])
	}
	vec.ClearUpperHalves()
	separatePlain(low[x:], high[x:], src[2*x:])
}

// joinLow returns the lowest 16 bits of the numbers in two vectors.
//
// Parameters:
//   - a, b: the vectors.
//   - order: the result of [joinOrder].
func joinLow(a, b vec.Int32x8, order vec.Uint32x8) vec.Int16x16 {
	a, b = a.ShiftAllLeft(16).ShiftAllRight(16), b.ShiftAllLeft(16).ShiftAllRight(16)
	return a.SaturateToInt16ConcatGrouped(b).AsInt32x8().Permute(order).AsInt16x16()
}

// joinOrder returns the order of the elements for [joinLow].
func joinOrder() vec.Uint32x8 { return vec.LoadUint32x8Array(&[8]uint32{0, 1, 4, 5, 2, 3, 6, 7}) }

// quantizeAVX2 is the AVX2 version of [quantize].
//
// Parameters: refer to quantizePlain.
func quantizeAVX2(dst []int16, src []int32, q *quantizer) {
	limit, bias, factor := vec.BroadcastInt32x8(q.limit), vec.BroadcastUint32x8(q.bias), vec.BroadcastUint32x8(uint32(q.factor))
	shift, order := vec.BroadcastUint64x4(uint64(q.shift)), joinOrder()
	divide := func(v, size vec.Int32x8) vec.Int32x8 {
		numerator := size.ShiftAllLeft(scaleShift).ToBits().Add(bias)
		even := numerator.MulWidenEven(factor).ShiftRight(shift)
		odd := numerator.AsUint64x4().ShiftAllRight(32).AsUint32x8().MulWidenEven(factor).ShiftRight(shift).ShiftAllLeft(32)
		return even.Or(odd).AsInt32x8().MulSign(v).Masked(size.GreaterEqual(limit))
	}
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		a, b := vec.LoadInt32x8(src[x:]), vec.LoadInt32x8(src[x+longLanes:])
		sizeA, sizeB := a.Abs(), b.Abs()
		if sizeA.Max(sizeB).GreaterEqual(limit).ToBits() == 0 { // This is true for most coefficients.
			clear(dst[x:][:lanes])
			continue
		}
		joinLow(divide(a, sizeA), divide(b, sizeB), order).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	quantizePlain(dst[x:], src[x:], q)
}

// markNonzeroAVX2 is the AVX2 version of [markNonzero].
//
// Parameters: refer to markNonzeroPlain.
func markNonzeroAVX2(marks []uint64, row []int16) {
	zero := vec.BroadcastInt32x8(0)
	full := len(row) / wordBits
	for i := range marks[:full] {
		word, part := uint64(0), row[i*wordBits:][:wordBits]
		for x := 0; x < wordBits; x += lanes {
			v := vec.LoadInt16x16(part[x:])
			low, high := v.GetLo().ExtendToInt32().Equal(zero).ToBits(), v.GetHi().ExtendToInt32().Equal(zero).ToBits()
			word |= uint64(^(uint16(low) | uint16(high)<<longLanes)) << x
		}
		marks[i] = word
	}
	vec.ClearUpperHalves()
	markNonzeroPlain(marks[full:], row[full*wordBits:])
}

// storeWords writes the first elements of a vector.
//
// Parameters:
//   - dst: gets the elements. Its length is the number of elements.
//   - v: the vector.
func storeWords(dst []int16, v vec.Int16x16) {
	switch len(dst) {
	case lanes:
		v.Store(dst)
	case lanes / 2:
		v.GetLo().Store(dst)
	default:
		var all [lanes]int16
		v.StoreArray(&all)
		copy(dst, all[:])
	}
}

// mixBlocksAVX2 is the AVX2 version of [mixBlocks].
//
// Parameters: refer to mixBlocksPlain.
func mixBlocksAVX2(dst []int16, stride int, parts *[4]part, size, width, height int) {
	canFit := width <= lanes
	for i := range parts {
		p := &parts[i]
		canFit = canFit && len(p.pix) >= (height-1)*p.stride+lanes && len(p.weights) >= (height-1)*size+lanes
	}
	if !canFit {
		mixBlocksPlain(dst, stride, parts, size, width, height)
		return
	}
	var in, weights [4]pixelvec.View
	for i := range parts {
		p := &parts[i]
		in[i], weights[i] = pixelvec.NewView(p.pix, p.stride, lanes, height), pixelvec.NewView(p.weights, size, lanes, height)
	}
	for y := range height {
		product := func(i int) vec.Uint16x16 {
			return in[i].Load16(y * parts[i].stride).ExtendToUint16().Mul(weights[i].Load16(y * size).ExtendToUint16())
		}
		total := product(0).Add(product(1)).Add(product(2)).Add(product(3)).ShiftAllRight(2)
		storeWords(dst[y*stride:][:width], total.BitsToInt16())
	}
	vec.ClearUpperHalves()
}

// blendAVX2 is the AVX2 version of [blend].
//
// Parameters: refer to blendPlain.
func blendAVX2(dst, src []uint8, weights []uint16, base []int16) {
	if len(dst)%lanes != 0 {
		blendPlain(dst, src, weights, base)
		return
	}
	round := vec.BroadcastUint16x16(1 << (fractionBits - 1))
	for x := 0; x+lanes <= len(dst); x += lanes {
		own := vec.LoadUint8x16(src[x:]).ExtendToUint16().Mul(vec.LoadUint16x16(weights[x:])).Add(round).ShiftAllRight(fractionBits)
		total := own.BitsToInt16().AddSaturated(vec.LoadInt16x16(base[x:])).ShiftAllRight(fractionBits)
		pixelvec.LimitToBytes(total).Store(dst[x:])
	}
	vec.ClearUpperHalves()
}

// subtractAVX2 is the AVX2 version of [subtract].
//
// Parameters: refer to subtractPlain.
func subtractAVX2(dst []int32, src []uint8, prediction []int16, shift int) {
	round := vec.BroadcastInt16x16(1<<(fractionBits-1) - 1)
	distance := vec.BroadcastUint32x8(uint32(max(shift, 0))) // A shift with a variable that is not a vector is slow.
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		pixels := vec.LoadUint8x16(src[x:]).ExtendToUint16().ShiftAllLeft(fractionBits).BitsToInt16()
		difference := pixels.Sub(vec.LoadInt16x16(prediction[x:]))
		if shift < 0 {
			difference = difference.Add(round).ShiftAllRight(fractionBits)
		}
		difference.GetLo().ExtendToInt32().ShiftLeft(distance).Store(dst[x:])
		difference.GetHi().ExtendToInt32().ShiftLeft(distance).Store(dst[x+longLanes:])
	}
	vec.ClearUpperHalves()
	subtractPlain(dst[x:], src[x:], prediction[x:], shift)
}

// addRowAVX2 is the AVX2 version of [addRow].
//
// Parameters: refer to addRowPlain.
func addRowAVX2(dst []uint8, residual, prediction []int16) {
	round := vec.BroadcastInt16x16(1 << (fractionBits - 1))
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		total := vec.LoadInt16x16(residual[x:]).AddSaturated(vec.LoadInt16x16(prediction[x:]).Add(round)).ShiftAllRight(fractionBits)
		pixelvec.LimitToBytes(total).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	addRowPlain(dst[x:], residual[x:], prediction[x:])
}

// narrowAVX2 is the AVX2 version of [narrow].
//
// Parameters: refer to narrowPlain.
func narrowAVX2(dst []int16, src []int32) {
	order := joinOrder()
	x := 0
	for ; x+lanes <= len(dst); x += lanes {
		joinLow(vec.LoadInt32x8(src[x:]), vec.LoadInt32x8(src[x+longLanes:]), order).Store(dst[x:])
	}
	vec.ClearUpperHalves()
	narrowPlain(dst[x:], src[x:])
}

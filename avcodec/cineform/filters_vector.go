// Vector filters of the inverse wavelet transform of the CineForm codec
// ;* Copyright (c) 2020 Paul B Mahol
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

// Ported to Go from libavcodec/x86/cfhddsp.asm in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package cineform

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/ffmpeg/internal/vec"
)

func init() {
	supported := vec.HasAVX2()
	lift.Add(vec.NameAVX2, liftAVX2, supported)
	interleave.Add(vec.NameAVX2, interleaveAVX2, supported)
}

// lanes is the number of samples in a vector.
const lanes = 16

// halfSum returns the half of a sum, rounded down. The sum can have 17 bits.
//
// Parameters:
//   - x, y: the numbers.
func halfSum(x, y vec.Int16x16) vec.Int16x16 { return x.And(y).Add(x.Xor(y).ShiftAllRight(1)) }

// halfDifference returns the half of a difference, rounded down. The difference can have 17 bits.
//
// Parameters:
//   - x, y: the numbers.
func halfDifference(x, y vec.Int16x16) vec.Int16x16 {
	return x.Xor(y).ShiftAllRight(1).Sub(y.AndNot(x))
}

// eighth returns an eighth of the difference of two numbers, rounded to the nearest number.
//
// Parameters:
//   - x, y, one: the numbers, and a vector with the number 1.
func eighth(x, y, one vec.Int16x16) vec.Int16x16 {
	return halfDifference(x, y).ShiftAllRight(1).Add(one).ShiftAllRight(1)
}

// liftAVX2 is the AVX2 version of [lift].
//
// Parameters: refer to lift.
func liftAVX2(even, odd, previous, low, next, high []int16) {
	one := vec.BroadcastInt16x16(1)
	i := 0
	for ; i+lanes <= len(even); i += lanes {
		p, n := vec.LoadInt16x16(previous[i:]), vec.LoadInt16x16(next[i:])
		l, h := vec.LoadInt16x16(low[i:]), vec.LoadInt16x16(high[i:])
		lost := l.Xor(h).And(one) // The bit that the half of the sum and the half of the difference do not have.
		halfSum(l, h).Add(eighth(p, n, one).Add(lost).ShiftAllRight(1)).Store(even[i:])
		halfDifference(l, h).Add(eighth(n, p, one).Add(lost).ShiftAllRight(1)).Store(odd[i:])
	}
	vec.ClearUpperHalves()
	liftPlain(even[i:], odd[i:], previous[i:], low[i:], next[i:], high[i:])
}

// interleaveAVX2 is the AVX2 version of [interleave].
//
// Parameters: refer to interleave.
func interleaveAVX2(dst, even, odd []int16, least, most int16) {
	const half = lanes / 2
	lowest, highest := vec.BroadcastInt16x16(least), vec.BroadcastInt16x16(most)
	i := 0
	for ; i+lanes <= len(even); i += lanes {
		e := vec.LoadInt16x16(even[i:]).Max(lowest).Min(highest)
		o := vec.LoadInt16x16(odd[i:]).Max(lowest).Min(highest)
		first, second := e.InterleaveLoGrouped(o), e.InterleaveHiGrouped(o)
		out := dst[2*i:][:2*lanes]
		first.GetLo().Store(out)
		second.GetLo().Store(out[half:])
		first.GetHi().Store(out[2*half:])
		second.GetHi().Store(out[3*half:])
	}
	vec.ClearUpperHalves()
	interleavePlain(dst[2*i:], even[i:], odd[i:], least, most)
}

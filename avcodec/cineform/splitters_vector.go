// The filters of the CineForm encoder with vectors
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

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package cineform

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
)

func init() {
	supported := vec.HasAVX2()
	sum.Add(vec.NameAVX2, sumAVX2, supported)
	detail.Add(vec.NameAVX2, detailAVX2, supported)
	quarter.Add(vec.NameAVX2, quarterAVX2, supported)
}

// sumAVX2 is the AVX2 version of [sum].
//
// Parameters: refer to sum.
func sumAVX2(low, even, odd []int16) {
	i := 0
	for ; i+lanes <= len(low); i += lanes {
		vec.LoadInt16x16(even[i:]).Add(vec.LoadInt16x16(odd[i:])).Store(low[i:])
	}
	vec.ClearUpperHalves()
	sumPlain(low[i:], even[i:], odd[i:])
}

// detailAVX2 is the AVX2 version of [detail].
//
// Parameters: refer to detail.
func detailAVX2(high, previous, next, even, odd []int16) {
	const half = 4
	round, i := vec.BroadcastInt16x16(half), 0
	for ; i+lanes <= len(high); i += lanes {
		slope := vec.LoadInt16x16(next[i:]).Sub(vec.LoadInt16x16(previous[i:])).Add(round).ShiftAllRight(3)
		slope.Add(vec.LoadInt16x16(even[i:])).Sub(vec.LoadInt16x16(odd[i:])).Store(high[i:])
	}
	vec.ClearUpperHalves()
	detailPlain(high[i:], previous[i:], next[i:], even[i:], odd[i:])
}

// quarterAVX2 is the AVX2 version of [quarter].
//
// Parameters: refer to quarter.
func quarterAVX2(row []int16) {
	const most = 3 // This number makes the shift of a negative number round toward zero.
	add, i := vec.BroadcastInt16x16(most), 0
	for ; i+lanes <= len(row); i += lanes {
		v := vec.LoadInt16x16(row[i:])
		v.Add(v.ShiftAllRight(15).And(add)).ShiftAllRight(2).Store(row[i:])
	}
	vec.ClearUpperHalves()
	quarterPlain(row[i:])
}

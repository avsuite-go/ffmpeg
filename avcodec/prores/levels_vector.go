// Vector code for the quantizer of the Apple ProRes encoders
// Copyright (c) 2011 Anatoliy Wasserman
// Copyright (c) 2012 Konstantin Shishkov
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

// Ported to Go from libavcodec/proresenc_kostya.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package prores

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
)

func init() { quantizeLevels.Add(vec.NameAVX2, quantizeAllAVX2, vec.HasAVX2()) }

// quantizeAllAVX2 is [quantizeAll] with vectors.
//
// Parameters: refer to quantizeAll.
func quantizeAllAVX2(dst *quantized, c *coefficients, d *divisors) (remainders int) {
	// In a function that returns a value from a vector, the compiler can move the last operations after ClearAVXUpperBits.
	remainders = quantizeVectors(dst, c, d)
	vec.ClearUpperHalves()
	return remainders
}

// laneBits has a different bit for each element of a vector.
var laneBits = [16]uint16{1, 2, 4, 8, 1 << 4, 1 << 5, 1 << 6, 1 << 7, 1 << 8, 1 << 9, 1 << 10, 1 << 11, 1 << 12, 1 << 13, 1 << 14, 1 << 15}

// quantizeVectors does the work of [quantizeAllAVX2]. It leaves data in the upper halves of the vectors.
//
// Parameters: refer to quantizeAll.
//
//go:noinline
func quantizeVectors(dst *quantized, c *coefficients, d *divisors) int {
	zero, one, lanes := vec.BroadcastUint16x16(0), vec.BroadcastInt16x16(1), vec.LoadUint16x16Array(&laneBits)
	sum, valid := vec.BroadcastInt32x8(0), uint32(1<<c.count-1)
	for i := 1; i < len(c.rows); i++ {
		value, factor, scale := vec.BroadcastUint16x16(d[i].value), vec.BroadcastUint16x16(d[i].factor), vec.BroadcastUint16x16(d[i].scale)
		others := uint32(0)
		for n := 0; n < c.count; n += 16 {
			size := vec.LoadInt16x16Array((*[16]int16)(c.rows[i][n:])).Abs().ToBits()
			level := size.Add(size).MulHigh(factor).MulHigh(scale)
			level.StoreArray((*[16]uint16)(dst.sizes[i][n:]))
			remainder := size.Sub(level.Mul(value))
			if c.count < 16 { // The other elements contain values of a different slice.
				remainder = remainder.Masked(lanes.And(vec.BroadcastUint16x16(uint16(valid))).NotEqual(zero))
			}
			sum = sum.Add(remainder.BitsToInt16().DotProductPairs(one))
			found := lanes.Masked(level.NotEqual(zero))
			low, high := found.GetLo().AsUint64x2(), found.GetHi().AsUint64x2()
			two := low.GetElem(0) | low.GetElem(1) | high.GetElem(0) | high.GetElem(1)
			two |= two >> 32
			others |= uint32(uint16(two|two>>16)) << n
		}
		dst.others[i] = others & valid
	}
	pairs := sum.GetLo().Add(sum.GetHi())
	pairs = pairs.Add(pairs.AsUint64x2().InterleaveHi(pairs.AsUint64x2()).AsInt32x4())
	return int(uint32(pairs.ToBits().GetElem(0)) + pairs.ToBits().GetElem(1))
}

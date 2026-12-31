// Vector code for the quantizer of the VC-3 (DNxHD and DNxHR) encoder
// Copyright (c) 2007 Baptiste Coudurier <baptiste dot coudurier at smartjog dot com>
// Copyright (c) 2011 MirriAd Ltd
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

// Ported to Go from libavcodec/dnxhdenc.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package dnxhd

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	quantizeLevels.Add(vec.NameAVX2, quantizeAllAVX2, vec.HasAVX2())
	sumSquares.Add(vec.NameAVX2, sumAllSquaresAVX2, vec.HasAVX2())
}

// laneBits has a different bit for each element of a vector.
var laneBits = [16]uint16{1, 2, 4, 8, 1 << 4, 1 << 5, 1 << 6, 1 << 7, 1 << 8, 1 << 9, 1 << 10, 1 << 11, 1 << 12, 1 << 13, 1 << 14, 1 << 15}

// quantizeAllAVX2 is [quantizeAll] with vectors.
//
// Parameters: refer to quantizeAll.
func quantizeAllAVX2(dst *quantized, b *blocks.Block, f *factors, scale uint16) {
	zero, lanes, scales := vec.BroadcastUint16x16(0), vec.LoadUint16x16Array(&laneBits), vec.BroadcastUint16x16(scale)
	others := uint64(0)
	for i := 0; i < len(b); i += 16 {
		size := vec.LoadInt16x16Array((*[16]int16)(b[i:])).Abs().ToBits()
		p := size.GetLo().ExtendToUint32().Mul(vec.LoadUint32x8Array((*[8]uint32)(f[i:]))).ShiftAllRight(16).BitsToInt32()
		q := size.GetHi().ExtendToUint32().Mul(vec.LoadUint32x8Array((*[8]uint32)(f[i+8:]))).ShiftAllRight(16).BitsToInt32()
		level := p.ConcatPermute128Scalars(0, 2, q).SaturateToUint16ConcatGrouped(p.ConcatPermute128Scalars(1, 3, q))
		if scale != 0 {
			level = level.MulHigh(scales)
		}
		level.StoreArray((*[16]uint16)(dst.sizes[i:]))
		found := lanes.Masked(level.NotEqual(zero))
		low, high := found.GetLo().AsUint64x2(), found.GetHi().AsUint64x2()
		four := low.GetElem(0) | low.GetElem(1) | high.GetElem(0) | high.GetElem(1)
		four |= four >> 32
		others |= uint64(uint16(four|four>>16)) << i
	}
	dst.others = others
	vec.ClearUpperHalves()
}

// sumAllSquaresAVX2 is [sumAllSquares] with vectors.
//
// Parameters: refer to sumAllSquares.
func sumAllSquaresAVX2(a, b *blocks.Block) uint32 {
	sum := vec.BroadcastInt32x8(0)
	for i := 0; i < len(a); i += 16 {
		difference := vec.LoadInt16x16Array((*[16]int16)(a[i:])).Sub(vec.LoadInt16x16Array((*[16]int16)(b[i:])))
		sum = sum.Add(difference.DotProductPairs(difference))
	}
	var parts [8]int32
	sum.StoreArray(&parts)
	vec.ClearUpperHalves()
	return uint32(parts[0] + parts[1] + parts[2] + parts[3] + parts[4] + parts[5] + parts[6] + parts[7])
}

// Vector code for the predictions of lossless video
// Copyright (c) 2002-2014 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/lossless_videoencdsp.c and libavcodec/huffyuvencdsp.c in FFmpeg 9.1.

//go:build goexperiment.simd

package losslessvideo

import (
	"simd"

	"github.com/avsuite-go/kernels/base/kernel"
)

func init() {
	hardware := !simd.Emulated()
	medianBytes.Add("vector", medianBytesVector, hardware)
	medianNumbers.Add("vector", medianNumbersVector, hardware)
}

// medianBytesVector calculates several bytes at the same time.
//
// Parameters: refer to [subtractMedianPlain]. The mask must have all bits.
func medianBytesVector(dst, above, src []uint8, mask uint8) {
	i, lanes := 0, simd.BroadcastUint8s(0).Len()
	for ; i+lanes <= len(dst); i += lanes {
		left, corner := simd.LoadUint8s(src[i:]), simd.LoadUint8s(above[i:])
		v, top := simd.LoadUint8s(src[i+1:]), simd.LoadUint8s(above[i+1:])
		gradient := left.Add(top).Sub(corner)
		v.Sub(left.Min(top).Max(left.Max(top).Min(gradient))).Store(dst[i:])
	}
	kernel.FinishVectors()
	subtractMedianPlain(dst[i:], above[i:], src[i:], mask)
}

// medianNumbersVector calculates several numbers with 16 bits at the same time.
//
// Parameters: refer to [subtractMedianPlain].
func medianNumbersVector(dst, above, src []uint16, mask uint16) {
	all := simd.BroadcastUint16s(mask)
	i, lanes := 0, all.Len()
	for ; i+lanes <= len(dst); i += lanes {
		left, corner := simd.LoadUint16s(src[i:]), simd.LoadUint16s(above[i:])
		v, top := simd.LoadUint16s(src[i+1:]), simd.LoadUint16s(above[i+1:])
		gradient := left.Add(top).Sub(corner).And(all)
		v.Sub(left.Min(top).Max(left.Max(top).Min(gradient))).And(all).Store(dst[i:])
	}
	kernel.FinishVectors()
	subtractMedianPlain(dst[i:], above[i:], src[i:], mask)
}

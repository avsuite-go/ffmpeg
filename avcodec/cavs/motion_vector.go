// Vectors for the motion compensation of Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavsdsp.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package cavs

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() { moveCross.Add(vec.NameAVX2, moveCrossAVX2, vec.HasAVX2()) }

// moveCrossAVX2 is [moveCrossPlain] with vectors. A vector has 16 pixels: one row of a large block, or two rows of a small block.
//
// Parameters: refer to moveCrossPlain.
func moveCrossAVX2(dst, src []byte, dstStride, srcStride, whole, size int, f *crossFilter) {
	in, out := pixelvec.NewView(src, srcStride, size+5, size+5), pixelvec.NewView(dst, dstStride, size, size)
	// load returns the pixels that start at a position of the source.
	load := func(at, next int) vec.Int16x16 {
		if size == macroblockSize {
			return in.Load16(at).ExtendToUint16().BitsToInt16()
		}
		return in.LoadPair8(at, at+next).ExtendToUint16().BitsToInt16()
	}

	// The small blocks have 13 rows here. The last vector then has the last row two times.
	var middle [macroblockSize * (macroblockSize + 5)]int16
	rowsInVector := macroblockSize / size
	r0, r1, r2 := vec.BroadcastInt16x16(f.rows[0]), vec.BroadcastInt16x16(f.rows[1]), vec.BroadcastInt16x16(f.rows[2])
	r3, r4, r5 := vec.BroadcastInt16x16(f.rows[3]), vec.BroadcastInt16x16(f.rows[4]), vec.BroadcastInt16x16(f.rows[5])
	hasSix := f.rows[0] != 0 || f.rows[5] != 0
	for y := 0; y < size+5; y += rowsInVector {
		at, next := y*srcStride, srcStride
		if y == size+4 {
			next = 0
		}
		sum := load(at+1, next).Mul(r1).Add(load(at+2, next).Mul(r2)).Add(load(at+3, next).Mul(r3)).Add(load(at+4, next).Mul(r4))
		if hasSix {
			sum = sum.Add(load(at, next).Mul(r0)).Add(load(at+5, next).Mul(r5))
		}
		sum.Store(middle[y*size:])
	}

	c0 := vec.BroadcastInt32x8(pixelvec.JoinFactors(f.columns[0], f.columns[1])).AsInt16x16()
	c2 := vec.BroadcastInt32x8(pixelvec.JoinFactors(f.columns[2], f.columns[3])).AsInt16x16()
	c4 := vec.BroadcastInt32x8(pixelvec.JoinFactors(f.columns[4], f.columns[5])).AsInt16x16()
	// The last product is for the nearest pixel and for the rounding.
	c6 := vec.BroadcastInt32x8(pixelvec.JoinFactors(int16(f.whole), int16(f.round()))).AsInt16x16()
	// A shift with a variable number of bits for all elements uses an old instruction, which is very slow here.
	shift := vec.BroadcastUint32x8(uint32(f.shift))
	one := vec.BroadcastInt16x16(1)
	for y := 0; y < size; y += rowsInVector {
		row := func(i int) vec.Int16x16 { return vec.LoadInt16x16(middle[(y+i)*size:]) }
		m0, m1, m2, m3, m4, m5, nearest := row(0), row(1), row(2), row(3), row(4), row(5), load(whole+y*srcStride, srcStride)
		low := m0.InterleaveLoGrouped(m1).DotProductPairs(c0).Add(m2.InterleaveLoGrouped(m3).DotProductPairs(c2)).
			Add(m4.InterleaveLoGrouped(m5).DotProductPairs(c4)).Add(nearest.InterleaveLoGrouped(one).DotProductPairs(c6))
		high := m0.InterleaveHiGrouped(m1).DotProductPairs(c0).Add(m2.InterleaveHiGrouped(m3).DotProductPairs(c2)).
			Add(m4.InterleaveHiGrouped(m5).DotProductPairs(c4)).Add(nearest.InterleaveHiGrouped(one).DotProductPairs(c6))
		v := pixelvec.LimitToBytes(low.ShiftRight(shift).SaturateToInt16ConcatGrouped(high.ShiftRight(shift)))
		if at := y * dstStride; size == macroblockSize {
			out.Store16(at, v)
		} else {
			out.StorePair8(at, at+dstStride, v)
		}
	}
	vec.ClearUpperHalves()
}

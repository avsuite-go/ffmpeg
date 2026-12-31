// Vector code for the Sorenson Video 1 encoder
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

package svq1

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() { measure.Add(vec.NameAVX2, measureAVX2, vec.HasAVX2()) }

// measureAVX2 is [measurePlain] with vectors. The parameters are the same.
func measureAVX2(scores *[bookSize]int32, stage *searchStage, block []int16, sum, squares int32, shift int) {
	const half = bookSize / 2
	low, high := vec.BroadcastInt32x8(0), vec.BroadcastInt32x8(0)
	list := stage.pairs[:len(block)/2]
	for i := range list {
		values := vec.BroadcastInt32x8(pixelvec.JoinFactors(block[2*i], block[2*i+1])).AsInt16x16()
		p := &list[i]
		low = low.Add(values.DotProductPairs(vec.LoadInt16x16(p[:bookSize])))
		high = high.Add(values.DotProductPairs(vec.LoadInt16x16(p[bookSize:])))
	}
	allSum, allSquares, size := vec.BroadcastInt32x8(sum), vec.BroadcastInt32x8(squares), vec.BroadcastUint32x8(uint32(shift))
	for i, products := range [2]vec.Int32x8{low, high} {
		rest := allSum.Sub(vec.LoadInt32x8Array((*[half]int32)(stage.sums[i*half:])))
		score := allSquares.Add(vec.LoadInt32x8Array((*[half]int32)(stage.squares[i*half:]))).Sub(products.Add(products))
		score.Sub(rest.Mul(rest).ShiftRight(size)).StoreArray((*[half]int32)(scores[i*half:]))
	}
	vec.ClearUpperHalves()
}

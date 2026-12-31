// Vector code for the id RoQ video encoder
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

package gamevideo

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
)

func init() { measureCells.Add(vec.NameAVX2, measureCellsAVX2, vec.HasAVX2()) }

// measureCellsAVX2 is [measureCellsPlain] with vectors. The parameters are the same.
func measureCellsAVX2(distances *[roqEntries]int32, table *roqTable, s roqSums) {
	const width = 8
	var factors [len(table)]vec.Int32x8
	for i, factor := range s.factors() {
		factors[i] = vec.BroadcastInt32x8(factor)
	}
	squares := vec.BroadcastInt32x8(s.squares)
	for i := 0; i < roqEntries; i += width {
		sum := squares
		for j := range factors {
			sum = sum.Add(factors[j].Mul(vec.LoadInt32x8Array((*[width]int32)(table[j][i:]))))
		}
		sum.StoreArray((*[width]int32)(distances[i:]))
	}
	vec.ClearUpperHalves()
}

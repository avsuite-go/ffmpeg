// Tests of the fast functions of the RoQ encoder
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

package gamevideo

import (
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/kernels/base/kerneltest"
)

// TestMeasureCells compares the functions for the distances between a block and the cells.
func TestMeasureCells(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	var table roqTable
	for i := range table {
		copy(table[i][:], kerneltest.Numbers[int32](r, roqEntries, 18))
	}
	for range 20 {
		var sums roqSums
		copy(sums.luma[:], kerneltest.Numbers[int32](r, 4, 12))
		copy(sums.chroma[:], kerneltest.Numbers[int32](r, 2, 12))
		sums.squares, sums.scale = r.Int32N(1<<20), 1<<r.IntN(5)
		kerneltest.CompareLists(t, "measureCells", measureCells.All(), make([]int32, roqEntries),
			func(f func(*[roqEntries]int32, *roqTable, roqSums), dst []int32) {
				f((*[roqEntries]int32)(dst), &table, sums)
			})
	}
}

// Tests of the fast functions of the Sorenson Video 1 encoder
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

package svq1

import (
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/kernels/base/kerneltest"
)

// TestMeasure compares the functions for the scores of the vectors.
func TestMeasure(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for shift := 3; shift <= 6; shift++ {
		size := 1 << shift
		stage := &searchStage{pairs: make([]pairs, size/2)}
		for i := range stage.pairs {
			copy(stage.pairs[i][:], kerneltest.Numbers[int16](r, 2*bookSize, 8))
		}
		copy(stage.sums[:], kerneltest.Numbers[int32](r, bookSize, 14))
		copy(stage.squares[:], kerneltest.Numbers[int32](r, bookSize, 20))
		block := kerneltest.Numbers[int16](r, size, 9)
		kerneltest.CompareLists(t, "measure", measure.All(), make([]int32, bookSize),
			func(f func(*[bookSize]int32, *searchStage, []int16, int32, int32, int), dst []int32) {
				f((*[bookSize]int32)(dst), stage, block, 1234, 567890, shift)
			})
	}
}

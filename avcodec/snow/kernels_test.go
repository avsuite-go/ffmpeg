// Tests of the functions of Snow for many pixels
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

package snow

import (
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/kerneltest"
)

// clearUnused removes the numbers after the end of each row of a block. These numbers have no function.
//
// Parameters:
//   - block: the block.
//   - width: the number of columns.
func clearUnused(block []uint8, width int) {
	for y := 0; y < len(block); y += lineSize {
		clear(block[y+width : y+lineSize])
	}
}

// TestBlockKernels compares the functions for blocks.
func TestBlockKernels(t *testing.T) {
	const stride = 40
	r := rand.New(rand.NewPCG(1, 2))
	for range 200 {
		width, height := 1+r.IntN(blockSize), 1+r.IntN(blockSize)
		src := kerneltest.Numbers[uint8](r, stride*lineSize, 8)
		block := make([]uint8, blockSize*lineSize)
		// The last filter has sums that need more than 16 bits.
		for _, f := range []taps{{40, -10, 2}, {20, 4, 4, 4}, {36, -2, 1, -3}, {-95, 127, 127, -127}} {
			kerneltest.CompareLists(t, "filterPixels", filterPixels.All(), block,
				func(run func(dst, src []uint8, step, stride, width, height int, t *taps), dst []uint8) {
					run(dst, src, 1, stride, width, height, &f)
					clearUnused(dst, width)
				})
			kerneltest.CompareLists(t, "filterPixels", filterPixels.All(), block,
				func(run func(dst, src []uint8, step, stride, width, height int, t *taps), dst []uint8) {
					run(dst, src, stride, stride, width, height, &f)
					clearUnused(dst, width)
				})
			kerneltest.CompareLists(t, "filterBoth", filterBoth.All(), block,
				func(run func(dst, src []uint8, stride, width, height int, t *taps), dst []uint8) {
					run(dst, src, stride, width, height, &f)
					clearUnused(dst, width)
				})
		}

		var points [4]point
		for i, weight := range [4]int32{16, 8, 24, 16} {
			points[i] = point{kerneltest.Numbers[uint8](r, stride*lineSize, 8), stride, weight}
		}
		kerneltest.CompareLists(t, "mixPoints", mixPoints.All(), block,
			func(run func(dst []uint8, points *[4]point, count, width, height int), dst []uint8) {
				run(dst, &points, 4, width, height)
				clearUnused(dst, width)
			})

		var parts [4]part
		weights, size := overlaps()[0], 2*blockSize
		for i, start := range [4]int{size*blockSize + blockSize, size * blockSize, blockSize, 0} {
			parts[i] = part{points[i].pix, stride, weights[start:]}
		}
		residual := kerneltest.Numbers[int16](r, stride*lineSize, 1+r.IntN(16))
		// The function must not change the pixels after the end of a row.
		kerneltest.CompareLists(t, "joinBlocks", joinBlocks.All(), kerneltest.Numbers[uint8](r, blockSize*lineSize, 8),
			func(run func(dst []uint8, stride int, residual []int16, residualStride int, parts *[4]part, size, width, height int), dst []uint8) {
				run(dst, lineSize, residual, stride, &parts, size, width, height)
			})
	}
}

// TestRowKernels compares the functions for rows.
func TestRowKernels(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for size := range 70 {
		a, b := kerneltest.Numbers[int16](r, size+1, 16), kerneltest.Numbers[int16](r, size, 16)
		kerneltest.CompareLists(t, "putRow", putRow.All(), make([]uint8, size), func(f func(dst []uint8, src []int16), dst []uint8) { f(dst, b) })
		for low := size; low <= size+1; low++ {
			kerneltest.CompareLists(t, "interleave", interleave.All(), make([]int16, low+size),
				func(f func(dst, low, high []int16), dst []int16) { f(dst, a[:low], b) })
		}
		for _, w := range wavelets {
			for _, step := range append(w.columns, w.rows...) {
				kerneltest.CompareLists(t, "lift", lift.All(), kerneltest.Numbers[int16](r, size, 16),
					func(f func(dst, before, after []int16, s *lifting), dst []int16) { f(dst, a, b, &step) })
			}
		}
	}
}

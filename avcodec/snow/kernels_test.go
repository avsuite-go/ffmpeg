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

	"github.com/avsuite-go/kernels/base/kerneltest"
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

// TestEncoderBlockKernels compares the functions for the blocks of the encoder.
func TestEncoderBlockKernels(t *testing.T) {
	const stride = 40
	r := rand.New(rand.NewPCG(5, 6))
	weights, size := overlaps()[0], 2*blockSize
	for range 200 {
		width, height := 1+r.IntN(blockSize), 1+r.IntN(blockSize)
		var parts [4]part
		for i, start := range [4]int{size*blockSize + blockSize, size * blockSize, blockSize, 0} {
			parts[i] = part{kerneltest.Numbers[uint8](r, stride*lineSize, 8), stride, weights[start:]}
		}
		// The function must not change the numbers after the end of a row.
		kerneltest.CompareLists(t, "mixBlocks", mixBlocks.All(), kerneltest.Numbers[int16](r, blockSize*lineSize, 12),
			func(run func(dst []int16, stride int, parts *[4]part, size, width, height int), dst []int16) {
				run(dst, lineSize, &parts, size, width, height)
			})
	}
	for _, size := range []int{1, 8, 15, 16, 32} {
		src, factors := kerneltest.Numbers[uint8](r, size, 8), make([]uint16, size)
		base := make([]int16, size)
		for i := range factors {
			factors[i], base[i] = uint16(r.IntN(257)), int16(r.IntN(4096))
		}
		kerneltest.CompareLists(t, "blend", blend.All(), make([]uint8, size),
			func(run func(dst, src []uint8, weights []uint16, base []int16), dst []uint8) {
				run(dst, src, factors, base)
			})
	}
}

// TestEncoderRowKernels compares the functions for the rows of the encoder.
func TestEncoderRowKernels(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for size := range 150 {
		src, words := kerneltest.Numbers[uint8](r, size, 8), kerneltest.Numbers[int16](r, size, 16)
		prediction := make([]int16, size)
		for i := range prediction {
			prediction[i] = int16(r.IntN(255<<fractionBits + 1))
		}
		for _, shift := range []int{extraBits, 0, -1} {
			kerneltest.CompareLists(t, "subtract", subtract.All(), make([]int32, size),
				func(f func(dst []int32, src []uint8, prediction []int16, shift int), dst []int32) {
					f(dst, src, prediction, shift)
				})
		}
		kerneltest.CompareLists(t, "addRow", addRow.All(), make([]uint8, size),
			func(f func(dst []uint8, residual, prediction []int16), dst []uint8) { f(dst, words, prediction) })

		before, after := kerneltest.Numbers[int32](r, size+1, 21), kerneltest.Numbers[int32](r, size, 21)
		kerneltest.CompareLists(t, "narrow", narrow.All(), make([]int16, size), func(f func(dst []int16, src []int32), dst []int16) { f(dst, after) })
		for _, a := range analyses {
			for _, step := range append(a.columns[:len(a.columns):len(a.columns)], a.rows...) {
				kerneltest.CompareLists(t, "split", split.All(), kerneltest.Numbers[int32](r, size, 21),
					func(f func(dst, before, after []int32, s *splitting), dst []int32) { f(dst, before, after, &step) })
			}
		}
		for low := size; low <= size+1; low++ {
			row := kerneltest.Numbers[int32](r, low+size, 32)
			kerneltest.CompareLists(t, "separate", separate.All(), make([]int32, low+size),
				func(f func(low, high, src []int32), dst []int32) { f(dst[:low], dst[low:], row) })
		}
		for _, step := range []int{0, 32, 100, 201, 300, scaleSteps * largestScale} {
			for _, isRounded := range []bool{false, true} {
				q := newQuantizer(step, isRounded)
				kerneltest.CompareLists(t, "quantize", quantize.All(), make([]int16, size),
					func(f func(dst []int16, src []int32, q *quantizer), dst []int16) { f(dst, after, &q) })
			}
		}
		for i := range words {
			words[i] *= int16(r.IntN(2))
		}
		kerneltest.CompareLists(t, "markNonzero", markNonzero.All(), make([]uint8, size),
			func(f func(marks []uint64, row []int16), dst []uint8) {
				marks := make([]uint64, (size+wordBits-1)/wordBits)
				f(marks, words)
				for i := range dst {
					dst[i] = uint8(marks[i/wordBits] >> (i % wordBits) & 1)
				}
			})
	}
}

// TestQuantizer compares the multiplication with a division.
func TestQuantizer(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	var dst [1]int16
	for range 200000 {
		q, v := newQuantizer(r.IntN(scaleSteps*largestScale+1), r.IntN(2) == 1), int32(r.IntN(1<<(1+r.IntN(20))))
		if size := (uint32(v)<<scaleShift + q.bias) / q.divisor; v >= q.limit && size <= 1<<15-1 {
			if quantizePlain(dst[:], []int32{-v}, &q); uint32(-dst[0]) != size {
				t.Fatalf("%d / %d is %d, not %d", v, q.divisor, -dst[0], size)
			}
		}
	}
}

// Tests of the functions of Dirac for many pixels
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

package dirac

import (
	"iter"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/kernels/base/kerneltest"
)

// kernelSizes are the sizes for the tests of the functions with vectors.
var kernelSizes = []int{2, 8, 12, 16, 24, 30, maxBlock}

// TestPixelKernels compares the functions for pixels.
func TestPixelKernels(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, size := range kernelSizes {
		var rows [2 * halfTaps][]byte
		for i := range rows {
			rows[i] = kerneltest.Numbers[byte](r, size, 8)
		}
		kerneltest.CompareLists(t, "filterHalf", filterHalf.All(), make([]byte, size), func(f func([]byte, *[2 * halfTaps][]byte), dst []byte) {
			f(dst, &rows)
		})
		words, sums := kerneltest.Numbers[int16](r, size, 16), kerneltest.Numbers[uint16](r, size, 16)
		kerneltest.CompareLists(t, "putWords", putWords.All(), make([]byte, size), func(f func([]byte, []int16), dst []byte) { f(dst, words) })
		kerneltest.CompareLists(t, "addRow", addRow.All(), make([]byte, size), func(f func([]byte, []uint16, []int16), dst []byte) {
			f(dst, sums, words)
		})
		for _, factors := range [][4]int32{{8, 8}, {4, 12}, {9, 3, 3, 1}, {4, 4, 8}} {
			var samples [4]sample
			count := 0
			for i, factor := range factors {
				if factor != 0 {
					samples[i] = sample{kerneltest.Numbers[byte](r, 80*size, 8), 80, factor}
					count++
				}
			}
			kerneltest.CompareLists(t, "mixSamples", mixSamples.All(), make([]byte, maxBlock*maxBlock),
				func(f func([]byte, *[4]sample, int, int, int), dst []byte) {
					f(dst, &samples, count, size, size)
					for y := range maxBlock { // The contents after the end of a row have no function.
						clear(dst[y*maxBlock+size : (y+1)*maxBlock])
					}
				})
		}
		overlap, pix := make([]byte, maxBlock*maxBlock), kerneltest.Numbers[byte](r, maxBlock*maxBlock, 8)
		for i := range overlap {
			if i%maxBlock < size {
				overlap[i] = uint8(r.IntN(65))
			}
		}
		kerneltest.CompareLists(t, "accumulate", accumulate.All(), kerneltest.Numbers[uint16](r, 100*size, 16),
			func(f func([]uint16, int, []byte, int, []uint8, int, int), dst []uint16) {
				f(dst, 100, pix, maxBlock, overlap, size, size)
			})
	}
}

// testLift compares the versions of one of the functions for the steps of the transforms.
//
// Parameters:
//   - t: the test.
//   - all: the versions.
//   - bits: the number of bits in the results.
func testLift[T int16 | int32](t *testing.T, all iter.Seq2[string, lift[T]], bits uint) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, size := range kernelSizes {
		for _, w := range wavelets {
			for _, step := range w.steps {
				var n neighbors[T]
				for i := range n {
					n[i] = [2][]T{kerneltest.Numbers[T](r, size, 16), kerneltest.Numbers[T](r, size, 16)}
				}
				kerneltest.CompareLists(t, "lift", all, kerneltest.Numbers[T](r, size, 16), func(f lift[T], dst []T) { f(dst, &n, &step.taps, bits) })
			}
		}
	}
}

// TestLift compares the functions for the steps of the transforms.
func TestLift(t *testing.T) {
	testLift(t, liftWords.All(), 16)
	testLift(t, liftLongs.All(), 16)
	testLift(t, liftLongs.All(), 32)
}

// TestInterleave compares the functions that change the order and the size of the coefficients.
func TestInterleave(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for _, size := range kernelSizes {
		words, low, high := kerneltest.Numbers[int16](r, size, 16), kerneltest.Numbers[int32](r, size, 30), kerneltest.Numbers[int32](r, size, 30)
		kerneltest.CompareLists(t, "widen", widenWords.All(), make([]int32, size), func(f widen[int16], dst []int32) { f(dst, words) })
		kerneltest.CompareLists(t, "interleaveWords", interleaveWords.All(), make([]int16, 2*size), func(f interleave[int16], dst []int16) {
			f(dst, low, high, 1, 1)
		})
		kerneltest.CompareLists(t, "interleaveLongs", interleaveLongs.All(), make([]int32, 2*size), func(f interleave[int32], dst []int32) {
			f(dst, low, high, 1, 1)
		})
	}
}

// BenchmarkKernels measures the speed of the functions that need the most time.
func BenchmarkKernels(b *testing.B) {
	const size = 960
	r := rand.New(rand.NewPCG(7, 8))
	var rows [2 * halfTaps][]byte
	for i := range rows {
		rows[i] = kerneltest.Numbers[byte](r, size, 8)
	}
	dst := make([]byte, size)
	for name, f := range filterHalf.All() {
		b.Run("filterHalf/"+name, func(b *testing.B) {
			for b.Loop() {
				f(dst, &rows)
			}
		})
	}
	var n neighbors[int16]
	for i := range n {
		n[i] = [2][]int16{kerneltest.Numbers[int16](r, size, 12), kerneltest.Numbers[int16](r, size, 12)}
	}
	words := kerneltest.Numbers[int16](r, size, 12)
	for name, f := range liftWords.All() {
		for step, filter := range map[string]*taps{"mean": &lowLeGall, "products": &highFidelity} {
			b.Run("lift/"+step+"/"+name, func(b *testing.B) {
				for b.Loop() {
					f(words, &n, filter, 16)
				}
			})
		}
	}
	var samples [4]sample
	for i := range samples {
		samples[i] = sample{kerneltest.Numbers[byte](r, maxBlock*maxBlock, 8), maxBlock, 4}
	}
	block := make([]byte, maxBlock*maxBlock)
	for name, f := range mixSamples.All() {
		b.Run("mixSamples/"+name, func(b *testing.B) {
			for b.Loop() {
				f(block, &samples, 4, 24, 24)
			}
		})
	}
}

// TestMeasureBand compares the functions for the number of bits.
func TestMeasureBand(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for size := range 70 {
		for i, limits := range sizeLimits {
			values := kerneltest.Numbers[int32](r, size, 4+i%16)
			kerneltest.CompareLists(t, "measureBand", measureBand.All(), make([]int32, 1),
				func(f func(values, limits []int32) int, dst []int32) { dst[0] = int32(f(values, limits)) })
		}
	}
}

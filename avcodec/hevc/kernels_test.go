// Tests for the vector code of the HEVC decoder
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

package hevc

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/kernels/base/kerneltest"
)

// kernelStride is the number of samples in a row of the test pictures.
const kernelStride = 128

// randomPredicted returns a block with values that a filter can make.
//
// Parameters:
//   - random: the source of the numbers.
func randomPredicted(random *rand.Rand) *predicted {
	block, most := new(predicted), []int{100, 1 << 13, 1 << 15}[random.IntN(3)]
	for i := range block {
		block[i] = int16(random.IntN(2*most) - most)
	}
	return block
}

// testKernels compares the vector code for a type of samples with the plain code.
//
// Parameters:
//   - t: the test.
//   - all: the versions.
//   - depths: the numbers of bits in a sample.
func testKernels[P sample](t *testing.T, all func(func(string, kernels[P]) bool), depths []uint) {
	plain := plainKernels[P]()
	for name, k := range all {
		random := rand.New(rand.NewPCG(1, 2))
		for i := range 4000 {
			depth := depths[i%len(depths)]
			most := 1<<depth - 1
			// check calls a function of the two versions with the same samples.
			check := func(what string, call func(k *kernels[P], pix []P)) {
				t.Helper()
				got := kerneltest.Samples[P](random, kernelStride*72, most)
				want := slices.Clone(got)
				call(&k, got)
				if call(&plain, want); !slices.Equal(got, want) {
					t.Fatalf("%s, %s, %d bits: the samples are different", name, what, depth)
				}
			}
			at := random.IntN(7)*kernelStride + random.IntN(64)

			adjacent := (*border[P])(kerneltest.Samples[P](random, 2*corner+1, most))
			bits := uint(2 + random.IntN(4))
			check("plane", func(k *kernels[P], pix []P) {
				k.fillPlane(area[P]{pix[at:], kernelStride}, adjacent, bits)
			})
			size := 4 << random.IntN(4)
			residual := (*[32 * 32]int16)(randomPredicted(random)[:])
			check("residual", func(k *kernels[P], pix []P) {
				k.addResidual(area[P]{pix[at:], kernelStride}, residual, size, int32(most))
			})
		}
	}
}

// smoothSamples returns samples with small steps and little noise, thus the deblocking filter changes most edges.
//
// Parameters:
//   - random: the source of the numbers.
//   - count: the number of samples.
//   - depth: the number of bits in a sample.
func smoothSamples[P sample](random *rand.Rand, count int, depth uint) []P {
	pix, most := make([]P, count), 1<<depth-1
	level, noise := random.IntN(most+1), 1+random.IntN(12)<<(depth-8)
	for i := range pix {
		if i%8 == 4 && random.IntN(4) == 0 {
			level += random.IntN(4*noise) - 2*noise
		}
		pix[i] = P(min(max(level+random.IntN(noise), 0), most))
	}
	return pix
}

// testDeblocking compares the vector code of the deblocking filter for a type of samples with the plain code.
//
// Parameters:
//   - t: the test.
//   - all: the versions.
//   - depths: the numbers of bits in a sample.
func testDeblocking[P sample](t *testing.T, all func(func(string, kernels[P]) bool), depths []uint) {
	for name, k := range all {
		random := rand.New(rand.NewPCG(1, 2))
		changed := 0
		for i := range 40000 {
			depth := depths[i%len(depths)]
			scale := depth - 8
			before := smoothSamples[P](random, 8*8+vectorPadding, depth)
			across, along := 1, 8
			if i&1 == 0 {
				across, along = along, across
			}
			threshold := int32(deblockThresholds[random.IntN(len(deblockThresholds))]) << scale
			limits := [2]int32{deblockLimit(random.IntN(54)) << scale, deblockLimit(random.IntN(54)) << scale}
			got, want := slices.Clone(before), slices.Clone(before)
			k.deblockLuma(got, across, along, threshold, limits, int32(1)<<depth-1)
			deblockLuma(want, across, along, threshold, limits, int32(1)<<depth-1)
			if !slices.Equal(got, want) {
				t.Fatalf("%s, %d bits, threshold %d, limits %d: the samples are different", name, depth, threshold, limits)
			}
			if !slices.Equal(want, before) {
				changed++
			}
		}
		if changed < 10000 {
			t.Errorf("the filter changed only %d edges", changed)
		}
	}
}

// TestDeblocking compares the vector code of the deblocking filter with the plain code.
func TestDeblocking(t *testing.T) {
	testDeblocking(t, byteKernels.All(), []uint{8})
	testDeblocking(t, wordKernels.All(), []uint{9, 10, 12})
}

// TestKernels compares the vector code with the plain code.
func TestKernels(t *testing.T) {
	testKernels(t, byteKernels.All(), []uint{8})
	testKernels(t, wordKernels.All(), []uint{9, 10, 12})
}

// TestTransforms compares the vector code of the transforms with the plain code.
func TestTransforms(t *testing.T) {
	for name, invert := range transformKernels.All() {
		random := rand.New(rand.NewPCG(1, 2))
		memory := new(transformMemory)
		for i := range 20000 {
			bits, shift := uint(2+random.IntN(4)), uint(20-[]int{8, 9, 10, 12}[random.IntN(4)])
			size, largest := 1<<bits, []int{40, 1000, 1 << 15}[i%3]
			lastX, lastY := random.IntN(size)/4, random.IntN(size)/4
			var got [32 * 32]int16
			for y := range size {
				for x := range size {
					if x/4+y/4 <= lastX+lastY {
						got[y*size+x] = int16(random.IntN(2*largest) - largest)
					}
				}
			}
			want := got
			invert(&got, bits, 4*(lastX+lastY+1), shift, memory)
			if invertTransform(&want, bits, 4*(lastX+lastY+1), shift, nil); got != want {
				t.Fatalf("%s: the transform of size %d is different", name, size)
			}
		}
	}
}

// benchmarkKernels measures the speed of all versions for a type of samples.
//
// Parameters:
//   - b: the benchmark.
//   - all: the versions.
//   - depth: the number of bits in a sample.
func benchmarkKernels[P sample](b *testing.B, all func(func(string, kernels[P]) bool), depth uint) {
	random := rand.New(rand.NewPCG(1, 2))
	most := 1<<depth - 1
	src := area[P]{kerneltest.Samples[P](random, kernelStride*80, most), kernelStride}
	dst := area[P]{make([]P, kernelStride*80), kernelStride}
	parts := randomPredicted(random)
	edges := smoothSamples[P](random, 8*8*64+vectorPadding, depth)
	scale := depth - 8
	// deblock filters many edges, because the time is different for each.
	deblock := func(k *kernels[P], across, along int) {
		copy(dst.pix, edges)
		for i := range 64 {
			k.deblockLuma(dst.pix[64*i:], across, along, 40<<scale, [2]int32{4 << scale, 4 << scale}, int32(most))
		}
	}
	for name, k := range all {
		for _, c := range []struct {
			what string
			call func()
		}{
			{"plane 8x8", func() { k.fillPlane(dst, (*border[P])(src.pix), 3) }},
			{"residual 8x8", func() { k.addResidual(dst, (*[32 * 32]int16)(parts[:]), 8, int32(most)) }},
			{"64 left edges", func() { deblock(&k, 1, 8) }},
			{"64 upper edges", func() { deblock(&k, 8, 1) }},
		} {
			b.Run(c.what+"/"+name, func(b *testing.B) {
				for b.Loop() {
					c.call()
				}
			})
		}
	}
}

// BenchmarkKernels measures the speed of all versions.
func BenchmarkKernels(b *testing.B) {
	b.Run("8 bits", func(b *testing.B) { benchmarkKernels(b, byteKernels.All(), 8) })
	b.Run("10 bits", func(b *testing.B) { benchmarkKernels(b, wordKernels.All(), 10) })
}

// BenchmarkTransforms measures the speed of all versions of the transforms.
func BenchmarkTransforms(b *testing.B) {
	memory := new(transformMemory)
	for name, invert := range transformKernels.All() {
		for bits, what := range []string{2: "4x4", 3: "8x8", 4: "16x16", 5: "32x32"} {
			if what == "" {
				continue
			}
			for _, reach := range slices.Compact([]int{4, 1 << bits}) {
				kind := "/part/"
				if reach == 1<<bits {
					kind = "/full/"
				}
				b.Run(what+kind+name, func(b *testing.B) {
					var block [32 * 32]int16
					for b.Loop() {
						block[0], block[1] = 100, 20
						invert(&block, uint(bits), reach, 12, memory)
					}
				})
			}
		}
	}
}

// Tests for the vector code of the VVC decoder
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

package vvc

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/kerneltest"
)

// kernelStride is the number of samples in a row of the test pictures.
const kernelStride = 192

// newRandom makes a source of numbers. Each test uses the same numbers.
func newRandom() *rand.Rand { return rand.New(rand.NewPCG(1, 2)) }

// randomArea makes a block of samples for a filter.
//
// Parameters:
//   - random: the source of the numbers.
//   - height: the number of rows.
//   - most: the largest value of a sample.
func randomArea[P sample](random *rand.Rand, height int, most int32) area[P] {
	return area[P]{kerneltest.Samples[P](random, kernelStride*height+vectorPadding, int(most)), kernelStride}
}

// randomFilter gives random values to the coefficients and the limits of an adaptive filter.
//
// Parameters:
//   - random: the source of the numbers.
//   - coefficients, limits: the output.
//   - depth: the number of bits in a sample.
func randomFilter(random *rand.Rand, coefficients, limits []int16, depth int) {
	for i := range coefficients {
		coefficients[i], limits[i] = int16(random.IntN(256)-128), clipLimit(uint8(random.IntN(4)), depth)
	}
}

// testKernels compares the vector code for a type of samples with the plain code.
//
// Parameters:
//   - t: the test.
//   - all: the versions.
//   - depths: the numbers of bits in a sample.
func testKernels[P sample](t *testing.T, all func(func(string, kernels[P]) bool), depths []int) {
	plain := plainKernels[P]()
	for name, k := range all {
		random := newRandom()
		for i := range 500 {
			depth := depths[i%len(depths)]
			most := int32(1)<<depth - 1
			// check calls a function of the two versions with the same samples.
			check := func(what string, call func(k *kernels[P], to area[P])) {
				t.Helper()
				got := randomArea[P](random, 140, most)
				want := area[P]{slices.Clone(got.pix), kernelStride}
				call(&k, got)
				if call(&plain, want); !slices.Equal(got.pix, want.pix) {
					t.Fatalf("%s, %s, %d bits: the samples are different", name, what, depth)
				}
			}
			from := randomArea[P](random, 140, most)
			width, height := 4+4*random.IntN(32), 4+4*random.IntN(32)
			boundary := []int{height - 4, height + 124}[random.IntN(2)]

			size := 8 * (1 + random.IntN(8))
			residual := kerneltest.Numbers[int32](random, size*size, depth+3)
			check("residual", func(k *kernels[P], to area[P]) { k.addResidual(to.pix, to.stride, residual, size, most) })

			var got, want gradientRow
			columns := (width + 2*gradientBorder) / gradientStep
			k.findGradients(&got, columns, from.pix, from.at(0, 1), from.at(0, 2), from.at(0, 3))
			plain.findGradients(&want, columns, from.pix, from.at(0, 1), from.at(0, 2), from.at(0, 3))
			for i := range got {
				if !slices.Equal(got[i][:columns], want[i][:columns]) {
					t.Fatalf("%s, %d bits: the gradients are different", name, depth)
				}
			}

			state := new(adaptiveState)
			for i := range state.luma {
				randomFilter(random, state.luma[i].coefficients[:], state.luma[i].limits[:], depth)
			}
			for i := range state.kinds {
				state.kinds[i] = uint8(random.IntN(len(state.luma)))
			}
			check("filter for luma", func(k *kernels[P], to area[P]) { k.adaptLuma(to, from, width, height, state, boundary, most) })
			var coefficients, limits [chromaCoefficients]int16
			randomFilter(random, coefficients[:], limits[:], depth)
			check("filter for chroma", func(k *kernels[P], to area[P]) {
				k.adaptChroma(to, from, width, height, &coefficients, &limits, boundary, most)
			})

			width, height = 12+8*random.IntN(2), 12+8*random.IntN(2)
			fractionX, fractionY := int32(random.IntN(16)*random.IntN(2)), int32(random.IntN(16)*random.IntN(2))
			var first, second predicted
			rows := make([]int16, partStride*(height+1))
			k.interpolateLinear(first[:], from, width, height, fractionX, fractionY, depth, rows)
			plain.interpolateLinear(second[:], from, width, height, fractionX, fractionY, depth, rows)
			for y := range height {
				if at := y * partStride; !slices.Equal(first[at:at+width], second[at:at+width]) {
					t.Fatalf("%s, %d bits: the interpolation is different", name, depth)
				}
			}
		}
	}
}

// TestKernels compares the vector code with the plain code.
func TestKernels(t *testing.T) {
	testKernels(t, byteKernels.All(), []int{8})
	testKernels(t, wordKernels.All(), []int{9, 10, 12})
}

// TestCompareRows compares the versions of the function for the differences between two blocks.
func TestCompareRows(t *testing.T) {
	random := newRandom()
	a, b := kerneltest.Numbers[int16](random, partStride*20, 10), kerneltest.Numbers[int16](random, partStride*20, 10)
	for name, compare := range compareKernels.All() {
		for _, width := range []int{8, 16} {
			for _, height := range []int{8, 16} {
				if got, want := compare(a, b, width, height), compareRows(a, b, width, height); got != want {
					t.Errorf("%s, %dx%d: the sum is %d, but it must be %d", name, width, height, got, want)
				}
			}
		}
	}
}

// randomPass makes one pass of a transform with its input.
//
// Parameters:
//   - random: the source of the numbers.
func randomPass(random *rand.Rand) (p transformPass, from []int32) {
	p = transformPass{kind: random.IntN(3), bits: uint(2 + random.IntN(4)), columns: 1 + random.IntN(64), shift: 7, most: 1<<15 - 1}
	size := 1 << p.bits
	if p.kind == transformCosine && random.IntN(4) == 0 {
		size, p.bits = 32, 6
	}
	if p.kind != transformCosine {
		size = min(size, mostInputs)
	}
	p.count = 1 + random.IntN(size)
	if random.IntN(2) == 0 {
		p.shift, p.most = 10, 1<<30-1
	}
	return p, kerneltest.Numbers[int32](random, p.columns*p.count, []int{8, 12, 16}[random.IntN(3)])
}

// TestTransforms compares the versions of the transforms.
func TestTransforms(t *testing.T) {
	for name, transform := range transformKernels.All() {
		random := newRandom()
		for range 20000 {
			p, from := randomPass(random)
			got, want := make([]int32, p.columns<<p.bits), make([]int32, p.columns<<p.bits)
			transform(got, from, &p)
			if transformPlain(want, from, &p); !slices.Equal(got, want) {
				t.Fatalf("%s: the result for %+v is different", name, p)
			}
		}
	}
}

// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"iter"
	"math/rand/v2"
	"testing"
)

// kernelInput contains random memory for the functions that have vector versions.
type kernelInput struct {
	samples     [filterLength]float32
	memory      [synthesisLength]float32
	slots       [2]slot
	gains, step spectralGains
}

// newKernelInput makes the memory.
//
// Parameters:
//   - random: the random numbers.
func newKernelInput(random *rand.Rand) *kernelInput {
	x := &kernelInput{}
	for _, part := range [][]float32{
		x.samples[:], x.memory[:], x.slots[0].re[:], x.slots[0].im[:], x.slots[1].re[:], x.slots[1].im[:], x.gains[:], x.step[:],
	} {
		for i := range part {
			part[i] = float32(random.NormFloat64())
		}
	}
	return x
}

// kernelResult contains the output of a function.
type kernelResult struct {
	folded   [foldLength]float32
	unfolded [bandCount]float32
	mixed    slot
	gains    spectralGains
}

// kernelCase is one version of a function.
type kernelCase struct {
	name string
	run  func(x *kernelInput, y *kernelResult)
}

// casesOf returns all versions of a function. The first one is the plain version.
//
// Parameters:
//   - name: the name of the function.
//   - versions: the versions with their names.
//   - run: calls a version.
func casesOf[F any](name string, versions iter.Seq2[string, F], run func(f F, x *kernelInput, y *kernelResult)) (cases []kernelCase) {
	for version, f := range versions {
		cases = append(cases, kernelCase{name + "/" + version, func(x *kernelInput, y *kernelResult) { run(f, x, y) }})
	}
	return cases
}

// The types of the functions.
type (
	foldKernel   = func(dst *[foldLength]float32, samples, window *[filterLength]float32)
	unfoldKernel = func(dst *[bandCount]float32, memory *[synthesisLength]float32, window *[filterLength]float32)
	mixKernel    = func(output, input *slot, gains, step *spectralGains, first, end int)
)

// kernelCases returns all functions.
func kernelCases() [][]kernelCase {
	return [][]kernelCase{
		casesOf("fold", fold.All(), func(f foldKernel, x *kernelInput, y *kernelResult) {
			f(&y.folded, &x.samples, &filterWindow)
		}),
		casesOf("unfold", unfold.All(), func(f unfoldKernel, x *kernelInput, y *kernelResult) {
			f(&y.unfolded, &x.memory, &filterWindow)
		}),
		casesOf("mix", mix.All(), func(f mixKernel, x *kernelInput, y *kernelResult) {
			y.mixed, y.gains = x.slots[0], x.gains
			f(&y.mixed, &x.slots[1], &y.gains, &x.step, 3, 62)
		}),
	}
}

// TestKernels compares the vector versions with the plain versions. The results must be equal.
func TestKernels(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		x := newKernelInput(random)
		for _, cases := range kernelCases() {
			var want kernelResult
			cases[0].run(x, &want)
			for _, c := range cases[1:] {
				var got kernelResult
				if c.run(x, &got); got != want {
					t.Fatalf("%s: the result is different from the plain version", c.name)
				}
			}
		}
	}
}

// BenchmarkKernels measures the speed of all versions.
func BenchmarkKernels(b *testing.B) {
	x := newKernelInput(rand.New(rand.NewPCG(1, 2)))
	for _, cases := range kernelCases() {
		for _, c := range cases {
			b.Run(c.name, func(b *testing.B) {
				var y kernelResult
				for b.Loop() {
					c.run(x, &y)
				}
			})
		}
	}
}

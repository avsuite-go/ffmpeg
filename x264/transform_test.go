// Tests of the transforms and the quantizer of the x264 encoder
// Copyright (C) 2003-2025 x264 project
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

package x264

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestTransforms compares the functions for the transforms and the quantizer with the plain code.
func TestTransforms(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for i := range 20000 {
		// The samples have only the smallest and the largest value in some of the tests.
		samples := func() []uint8 {
			list := make([]uint8, 8*outputStride)
			for j := range list {
				if list[j] = uint8(random.Uint32()); i&1 == 0 {
					list[j] = uint8(int8(list[j]) >> 7)
				}
			}
			return list
		}
		source, output := samples(), samples()
		var got4, want4 block4
		var got8, want8 block8
		transform4(&got4, source, output)
		transform4Plain(&want4, source, output)
		transform8(&got8, source, output)
		if transform8Plain(&want8, source, output); got4 != want4 || got8 != want8 {
			t.Fatalf("the coefficients are different: %d %d, want %d %d", got4, got8, want4, want8)
		}

		var factors, bias [64]uint32
		var scales [64]int32
		for j := range factors {
			factors[j], bias[j], scales[j] = random.Uint32N(1<<16), random.Uint32N(1<<15), random.Int32N(1<<9)
		}
		nonzero, shift := quantize(got8[:], factors[:], bias[:]), random.IntN(12)-6
		if quantizePlain(want8[:], factors[:], bias[:]) != nonzero || got8 != want8 {
			t.Fatalf("the levels are different: %d, want %d", got8, want8)
		}
		dequantize(got8[:], scales[:], shift)
		if dequantizePlain(want8[:], scales[:], shift); got8 != want8 {
			t.Fatalf("shift %d: the coefficients of the levels are different: %d, want %d", shift, got8, want8)
		}

		for j := range want8 {
			want8[j] = random.Int32N(1000) - 500
		}
		want4 = block4(want8[:16])
		got, want := slices.Clone(output), slices.Clone(output)
		addInverse8(got, &want8)
		addInverse8Plain(want, &want8)
		addInverse4(got[outputStride:], &want4)
		if addInverse4Plain(want[outputStride:], &want4); !slices.Equal(got, want) {
			t.Fatal("the samples after the inverse transforms are different")
		}
	}
}

// BenchmarkTransforms measures the transforms and the quantizer.
func BenchmarkTransforms(b *testing.B) {
	source, output := make([]uint8, 8*outputStride), make([]uint8, 8*outputStride)
	var small block4
	var large block8
	var factors [64]uint32
	for name, call := range map[string]func(){
		"forward 4x4": func() { transform4(&small, source, output) }, "forward 4x4 plain": func() { transform4Plain(&small, source, output) },
		"forward 8x8": func() { transform8(&large, source, output) }, "forward 8x8 plain": func() { transform8Plain(&large, source, output) },
		"inverse 4x4": func() { addInverse4(output, &small) }, "inverse 4x4 plain": func() { addInverse4Plain(output, &small) },
		"inverse 8x8": func() { addInverse8(output, &large) }, "inverse 8x8 plain": func() { addInverse8Plain(output, &large) },
		"quantize 4x4":       func() { quantize(small[:], factors[:16], factors[:16]) },
		"quantize 4x4 plain": func() { quantizePlain(small[:], factors[:16], factors[:16]) },
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				call()
			}
		})
	}
}

// TestPairs separates and joins the samples of rows with different lengths.
func TestPairs(t *testing.T) {
	for width := 1; width < 60; width++ {
		pairs, a, b := make([]uint8, 4*width), make([]uint8, 2*width), make([]uint8, 2*width)
		for i := range pairs {
			pairs[i] = uint8(i * 7)
		}
		separate(a, width, b, width, pairs, 2*width, width, 2)
		for i := range a {
			if a[i] != pairs[2*i] || b[i] != pairs[2*i+1] {
				t.Fatalf("width %d: the samples %d are different", width, i)
			}
		}
		got := make([]uint8, len(pairs))
		if interleave(got, 2*width, a, width, b, width, width, 2); !slices.Equal(got, pairs) {
			t.Fatalf("width %d: the pairs are different", width)
		}
	}
}

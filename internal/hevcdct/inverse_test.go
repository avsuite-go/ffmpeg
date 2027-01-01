// Tests for the inverse transforms of HEVC
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

package hevcdct

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestTransforms compares the vector code of the transforms with the plain code.
func TestTransforms(t *testing.T) {
	for name, invert := range Inverse.All() {
		random := rand.New(rand.NewPCG(1, 2))
		memory := new(Memory)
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

// TestFlip compares the vector code for the exchange of rows and columns with the plain code.
func TestFlip(t *testing.T) {
	var src [32 * 32]int16
	for i := range src {
		src[i] = int16(i)
	}
	for name, flip := range Flip.All() {
		for _, size := range []int{8, 16, 32} {
			for columns := 8; columns <= size; columns += 8 {
				var got, want [32 * 32]int16
				flip(&got, &src, size, columns)
				if flipPlain(&want, &src, size, columns); !slices.Equal(got[:columns*size], want[:columns*size]) {
					t.Errorf("%s: the result for size %d and %d columns is different", name, size, columns)
				}
			}
		}
	}
}

// BenchmarkTransforms measures the speed of all versions of the transforms.
func BenchmarkTransforms(b *testing.B) {
	memory := new(Memory)
	for name, invert := range Inverse.All() {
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

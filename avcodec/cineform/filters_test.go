// Tests of the filters of the CineForm codec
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

package cineform

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestFilters compares the vector filters with the portable ones.
func TestFilters(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, size := range []int{1, 15, 16, 17, 100} {
		var in [6][]int16
		for i := range in {
			in[i] = make([]int16, size)
			for j := range in[i] {
				in[i][j] = int16(r.Uint32()) >> (r.IntN(2) * 6)
			}
		}
		var even, odd, both [2][]int16
		for i := range even {
			even[i], odd[i], both[i] = make([]int16, size), make([]int16, size), make([]int16, 2*size)
		}
		liftPlain(even[0], odd[0], in[0], in[1], in[2], in[3])
		interleavePlain(both[0], in[4], in[5], 0, 1023)
		for name, filter := range lift.All() {
			if filter(even[1], odd[1], in[0], in[1], in[2], in[3]); !slices.Equal(even[0], even[1]) || !slices.Equal(odd[0], odd[1]) {
				t.Errorf("lift %s with %d samples is not correct", name, size)
			}
		}
		for name, filter := range interleave.All() {
			if filter(both[1], in[4], in[5], 0, 1023); !slices.Equal(both[0], both[1]) {
				t.Errorf("interleave %s with %d samples is not correct", name, size)
			}
		}
	}
}

// BenchmarkFilters measures the speed of the filters.
func BenchmarkFilters(b *testing.B) {
	const size = 960
	data := make([]int16, 6*size)
	for name, filter := range lift.All() {
		b.Run("lift/"+name, func(b *testing.B) {
			for b.Loop() {
				filter(data[:size], data[size:2*size], data[2*size:], data[3*size:], data[4*size:], data[5*size:])
			}
		})
	}
	for name, filter := range interleave.All() {
		b.Run("interleave/"+name, func(b *testing.B) {
			for b.Loop() {
				filter(data[:2*size], data[2*size:][:size], data[3*size:], 0, 1023)
			}
		})
	}
}

// Test of the motion compensation of Chinese AVS video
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

package cavs

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"
)

// TestMoveCross compares the versions of the filter for two directions.
func TestMoveCross(t *testing.T) {
	const stride = 24
	r := rand.New(rand.NewPCG(1, 2))
	src := make([]byte, stride*(macroblockSize+5))
	for range 200 {
		for i := range src {
			if src[i] = byte(r.Uint32()); r.IntN(2) == 0 {
				src[i] = byte(r.IntN(2) * 255) // The largest results come from these pixels.
			}
		}
		for i := range 9 {
			for _, size := range []int{8, 16} {
				f := &crossFilters[1+i%3][1+i/3]
				whole := (2+i/3/2)*stride + 2 + i%3/2
				want := make([]byte, stride*macroblockSize)
				moveCrossPlain(want, src, stride, stride, whole, size, f)
				for name, move := range moveCross.All() {
					got := make([]byte, len(want))
					if move(got, src, stride, stride, whole, size, f); !bytes.Equal(got, want) {
						t.Fatalf("%s is not correct for %d pixels and the filter %d", name, size, i)
					}
				}
			}
		}
	}
}

// BenchmarkMoveCross measures the speed of the filter.
func BenchmarkMoveCross(b *testing.B) {
	src, dst := make([]byte, 21*21), make([]byte, 256)
	for name, move := range moveCross.All() {
		for _, size := range []int{8, 16} {
			b.Run(fmt.Sprint(name, "/", size), func(b *testing.B) {
				for b.Loop() {
					move(dst, src, 16, 21, 44, size, &crossFilters[2][1])
				}
			})
		}
	}
}

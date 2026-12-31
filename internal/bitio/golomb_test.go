// Tests of the writer for interleaved Golomb codes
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

package bitio

import (
	"math/rand/v2"
	"testing"
)

// TestWriteInterleaved writes numbers and reads them again.
func TestWriteInterleaved(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	numbers := []uint32{0, 1, 2, 3, 6, 7, 1<<27 - 2}
	for range 5000 {
		numbers = append(numbers, random.Uint32()>>random.IntN(28)>>5)
	}
	var w Writer
	for _, v := range numbers {
		w.Interleaved(v)
	}
	r := NewReader(append(w.Bytes(), make([]byte, 8)...))
	for i, want := range numbers {
		if got := r.Interleaved(); got != want {
			t.Fatalf("number %d is %d, want %d", i, got, want)
		}
	}
}

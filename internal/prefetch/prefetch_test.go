// Requests to load samples: tests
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

package prefetch

import "testing"

// TestRows makes sure that the function accepts all positions, also outside the plane, and does not change the samples.
func TestRows(t *testing.T) {
	bytes, words := make([]uint8, 1000), make([]uint16, 1000)
	for at := -100; at < 1100; at++ {
		for rows := 1; rows < 5; rows++ {
			Rows(bytes, at, 100, rows)
			Rows(words, at, 100, rows)
		}
	}
	Rows[uint8](nil, 0, 0, 1)
	for i := range bytes {
		if bytes[i] != 0 || words[i] != 0 {
			t.Fatalf("sample %d is not zero", i)
		}
	}
}

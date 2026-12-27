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

package half_test

import (
	"math"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/half"
)

// TestFloat32 compares all numbers with their definition.
func TestFloat32(t *testing.T) {
	for i := range 1 << 16 {
		exponent, fraction := i>>10&31, float64(i&1023)
		var want float64
		switch exponent {
		case 0:
			want = math.Ldexp(fraction, -24)
		case 31:
			if want = math.Inf(1); fraction != 0 {
				want = math.NaN()
			}
		default:
			want = math.Ldexp(1024+fraction, exponent-25)
		}
		if i>>15 != 0 {
			want = -want
		}
		got := float64(half.Float32(uint16(i)))
		if got != want && !(math.IsNaN(got) && math.IsNaN(want)) || math.Signbit(got) != math.Signbit(want) && !math.IsNaN(want) {
			t.Fatalf("%#04x: got %v, want %v", i, got, want)
		}
	}
}

// TestTruncate converts all numbers to 32 bits and back, and also examines the numbers directly below and above them.
func TestTruncate(t *testing.T) {
	for i := range 1 << 16 {
		h := uint16(i)
		v := math.Float32bits(half.Float32(h))
		if got := half.Truncate(math.Float32frombits(v)); got != h && (h&0x7FFF <= 0x7C00 || got != h|0x200) {
			t.Fatalf("%#04x: got %#04x", h, got)
		}
		if magnitude := h & 0x7FFF; magnitude == 0 || magnitude >= 0x7C00 {
			continue
		}
		if got := half.Truncate(math.Float32frombits(v - 1)); got != h-1 {
			t.Fatalf("below %#04x: got %#04x", h, got)
		}
		if got := half.Truncate(math.Float32frombits(v + 1)); got != h {
			t.Fatalf("above %#04x: got %#04x", h, got)
		}
	}
	if got := half.Truncate(65536); got != 0x7C00 {
		t.Fatalf("65536: got %#04x", got)
	}
}

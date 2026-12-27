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

package audiowindow

import (
	"math"
	"testing"
)

// TestKBDWindow makes sure that the window keeps the energy of a signal, and that the integers agree with the floating-point numbers.
func TestKBDWindow(t *testing.T) {
	const n = 256
	var window [n]float32
	var fixed [n]int32
	KBDWindow(window[:], 5)
	KBDWindow(fixed[:], 5)
	for i, w := range window {
		opposite := float64(window[n-1-i])
		if sum := float64(w)*float64(w) + opposite*opposite; math.Abs(sum-1) > 1e-6 {
			t.Fatalf("the sum of the squares at %d is %g", i, sum)
		}
		if math.Abs(float64(fixed[i])/(1<<31)-float64(w)) > 1e-6 {
			t.Fatalf("the integer at %d is %d, but the number is %g", i, fixed[i], w)
		}
	}
}

// TestSineWindow compares the window with the sine function.
func TestSineWindow(t *testing.T) {
	const n = 128
	var window [n]float32
	var fixed [n]int32
	SineWindow(window[:])
	SineWindow(fixed[:])
	for i, w := range window {
		want := math.Sin((float64(i) + 0.5) * math.Pi / (2 * n))
		if math.Abs(float64(w)-want) > 1e-7 || math.Abs(float64(fixed[i])/(1<<31)-want) > 1e-7 {
			t.Fatalf("the window at %d is %g and %d, want %g", i, w, fixed[i], want)
		}
	}
}

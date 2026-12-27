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

package lpc

import (
	"math"
	"math/rand/v2"
	"testing"
)

// signal returns a sum of two tones and noise.
//
// Parameters:
//   - n: the number of samples.
func signal(n int) []int32 {
	r := rand.New(rand.NewPCG(1, 2))
	samples := make([]int32, n)
	for i := range samples {
		t := float64(i)
		samples[i] = int32(9000*math.Sin(t/9) + 4000*math.Sin(t/3.1) + 200*r.NormFloat64())
	}
	return samples
}

// TestAnalyze verifies that the filters predict most of the signal.
func TestAnalyze(t *testing.T) {
	samples := signal(4096)
	for _, kind := range []Type{Levinson, Cholesky} {
		var a Analyzer
		var filters Coefficients
		order := a.Analyze(samples, &Settings{Type: kind, Search: Full, MinOrder: 1, MaxOrder: 12, Precision: 15, MaxShift: 15}, &filters)
		energy, rest := 0.0, 0.0
		for i := order; i < len(samples); i++ {
			sum := 0
			for j, c := range filters.Values[order-1][:order] {
				sum += int(c) * int(samples[i-1-j])
			}
			energy += math.Pow(float64(samples[i]), 2)
			rest += math.Pow(float64(int(samples[i])-sum>>filters.Shift[order-1]), 2)
		}
		if order != 12 || rest*100 > energy {
			t.Errorf("type %d: order %d, energy %g, error %g", kind, order, energy, rest)
		}
	}
}

// TestReflectionFloat examines a tone with the window of Hann. Two reflection coefficients are sufficient to predict a tone.
func TestReflectionFloat(t *testing.T) {
	const frequency = 0.3
	window, samples := Hann(1024), make([]float32, 1024)
	for i := range samples {
		if math.Abs(window[i]-window[len(window)-1-i]) > 1e-12 {
			t.Fatalf("the window is not symmetrical at %d", i)
		}
		samples[i] = float32(math.Sin(frequency * float64(i)))
	}
	got := make([]float64, 2)
	new(Analyzer).ReflectionFloat(got, samples, window)
	if math.Abs(math.Abs(got[0])-math.Cos(frequency)) > 1e-3 || math.Abs(math.Abs(got[1])-1) > 1e-2 {
		t.Errorf("got %v", got)
	}
}

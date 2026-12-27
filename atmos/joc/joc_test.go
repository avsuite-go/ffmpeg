// Copyright 2026 chyinan and the contributors of OpenJOC
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package joc

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// noise returns random samples.
//
// Parameters:
//   - n: the number of samples.
func noise(n int) []float32 {
	random := rand.New(rand.NewPCG(1, 2))
	list := make([]float32, n)
	for i := range list {
		list[i] = random.Float32() - 0.5
	}
	return list
}

// TestAnalysis compares the filter bank with the formula in the standard. The phase is different by a constant for each frequency.
func TestAnalysis(t *testing.T) {
	b, err := newBank()
	if err != nil {
		t.Fatal(err)
	}
	const blocks = taps + 2
	input := noise(blocks * bandCount)
	var a analysis
	var got spectrum
	for i := range blocks {
		a.run(b, &got, input[i*bandCount:][:bandCount])
	}
	for frequency := range bandCount {
		want := complex128(0)
		for i, w := range window {
			angle := math.Pi * (float64(frequency) + 0.5) * float64(i%(2*bandCount)) / bandCount
			want += complex(float64(input[len(input)-1-i])*float64(w), 0) * cmplx.Rect(1, angle)
		}
		v := got[spectrumIndex(frequency)]
		value := complex(float64(v.Re), float64(v.Im))
		if frequency%2 != 0 {
			value = cmplx.Conj(value)
		}
		if cmplx.Abs(value-want) > 1e-5 {
			t.Errorf("frequency %d: %v, want %v", frequency, value, want)
		}
	}
}

// TestRoundTrip sends a signal through the two filter banks.
func TestRoundTrip(t *testing.T) {
	b, err := newBank()
	if err != nil {
		t.Fatal(err)
	}
	const blocks = 100
	input, output := noise(blocks*bandCount), make([]float32, blocks*bandCount)
	var a analysis
	var s synthesis
	var middle spectrum
	for i := range blocks {
		a.run(b, &middle, input[i*bandCount:][:bandCount])
		s.run(b, output[i*bandCount:][:bandCount], &middle, 1)
	}
	worst := 0.0
	for i, v := range output[bankDelay:] {
		worst = max(worst, math.Abs(float64(v-input[i])))
	}
	if worst > 2e-3 {
		t.Errorf("the largest difference is %g", worst)
	}
}

// TestTrees reads each code of each tree.
func TestTrees(t *testing.T) {
	for i, list := range []tree{fullTrees[0], fullTrees[1], sparseTrees[0], sparseTrees[1], channelTrees[0], channelTrees[1]} {
		for value := range len(list) + 1 {
			var w bitio.Writer
			list.write(&w, value)
			w.Bits(8, 0)
			r := bitio.NewReader(w.Bytes())
			if got := list.read(&r); got != value {
				t.Errorf("tree %d: %d, want %d", i, got, value)
			}
		}
	}
}

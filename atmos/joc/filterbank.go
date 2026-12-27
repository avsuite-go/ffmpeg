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

// Ported to Go from openjoc-qmf/src/lib.rs in OpenJOC 0.23.0. The calculation with a fast transform is different.

package joc

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avutil/tx"
)

const (
	bandCount  = 64 // The number of frequencies in the filter bank.
	taps       = 10 // The number of blocks in the prototype filter.
	windowSize = taps * bandCount
	bankDelay  = 577 // The delay of the two filter banks together, in samples.
)

// spectrum is the result of the filter bank for one block.
//
// The transform makes only the complex numbers for the frequencies 0, 2, 4, ... 126. The numbers of the frequencies above 63 are
// the conjugates of the numbers for the odd frequencies below 64. Refer to spectrumIndex. The factors of the objects are real, thus
// a change to the usual order is not necessary.
type spectrum [bandCount]tx.Complex[float32]

// spectrumIndex returns the position of a frequency in a [spectrum].
//
// Parameters:
//   - frequency: the number of the frequency, from 0 to 63.
func spectrumIndex(frequency int) int {
	if frequency%2 == 0 {
		return frequency / 2
	}
	return bandCount - 1 - frequency/2
}

// bank contains the parts that all filter banks of a decoder have in common.
type bank struct {
	transform *tx.Transform[float32]
	twiddles  [bandCount]tx.Complex[float32] // Turns by a quarter of the distance between two frequencies.
	input     spectrum                       // Memory for the input of the transform.
}

// newBank makes the common parts.
func newBank() (*bank, error) {
	t, err := tx.New[float32](tx.FFT, bandCount, true, 1, 0)
	if err != nil {
		return nil, err
	}
	b := &bank{transform: t}
	for i := range b.twiddles {
		sin, cos := math.Sincos(math.Pi * float64(i) / (2 * bandCount))
		b.twiddles[i] = tx.Complex[float32]{Re: float32(cos), Im: float32(sin)}
	}
	return b, nil
}

// analysis is a filter bank that divides a signal into frequencies.
type analysis struct{ history [windowSize]float32 } // The last samples, with the newest one first.

// run calculates the frequencies of the next block.
//
// Parameters:
//   - b: the common parts.
//   - dst: the result.
//   - samples: the block. If it is nil, the block is silent.
func (a *analysis) run(b *bank, dst *spectrum, samples []float32) {
	copy(a.history[bandCount:], a.history[:])
	clear(a.history[:bandCount])
	for i, v := range samples {
		a.history[bandCount-1-i] = v
	}
	var sums [2][bandCount]float32 // For the blocks with an even number and with an odd number.
	for i := range taps {
		sum, history, w := &sums[i%2], a.history[i*bandCount:][:bandCount], window[i*bandCount:][:bandCount]
		for j := range sum {
			sum[j] += float32(history[j] * w[j])
		}
	}
	for i, t := range b.twiddles {
		even, odd := sums[0][i], sums[1][i]
		b.input[i] = tx.Complex[float32]{Re: float32(even*t.Re) - float32(odd*t.Im), Im: float32(even*t.Im) + float32(odd*t.Re)}
	}
	b.transform.Complex(dst[:], b.input[:], 8)
}

// synthesis is a filter bank that makes a signal from its frequencies.
type synthesis struct{ sums [windowSize]float32 } // The parts of the next samples that come from the last blocks.

// run calculates the samples of the next block.
//
// Parameters:
//   - b: the common parts.
//   - dst: the samples.
//   - src: the frequencies.
//   - gain: the gain for the block.
func (s *synthesis) run(b *bank, dst []float32, src *spectrum, gain float32) {
	b.transform.Complex(b.input[:], src[:], 8)
	gain /= bandCount
	var parts [2][bandCount]float32
	for i, t := range b.twiddles {
		v := b.input[i]
		parts[0][i] = (float32(v.Im*t.Im) - float32(v.Re*t.Re)) * gain
		parts[1][i] = (float32(v.Re*t.Im) + float32(v.Im*t.Re)) * gain
	}
	for i := range taps {
		part, sum, w := &parts[i%2], s.sums[i*bandCount:][:bandCount], window[i*bandCount:][:bandCount]
		for j := range part {
			sum[j] += float32(part[j] * w[j])
		}
	}
	copy(dst, s.sums[:bandCount])
	copy(s.sums[:], s.sums[bandCount:])
	clear(s.sums[windowSize-bandCount:])
}

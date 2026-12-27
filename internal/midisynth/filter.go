// Low-pass filter with a resonance
//
// Copyright (C) 2003 Peter Hanappe and others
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

// Ported to Go from src/rvoice/fluid_iir_filter.c and src/rvoice/fluid_iir_filter_impl.cpp in FluidSynth 2.6.4.

package midisynth

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// angle contains the sine and the cosine of the angle for a cutoff frequency.
type angle struct{ sine, cosine float32 }

// angles contains the angles for each cent from lowestFilter to highestFilter.
type angles [highestFilter - lowestFilter + 1]angle

// newAngles calculates the angles for a sample rate.
//
// Parameters:
//   - rate: the sample rate.
func newAngles(rate float64) *angles {
	table, period := &angles{}, float32(2*math.Pi/rate)
	for i := range table {
		omega := period * float32(centsToHertz(float64(lowestFilter+i)))
		table[i] = angle{libm.Sin32(omega), libm.Cos32(omega)}
	}
	return table
}

// filter is the low-pass filter of a voice. It also multiplies the samples by the gain, which changes for each sample.
type filter struct {
	angles          *angles
	a1, a2, b02, b1 float32
	past1, past2    float64
	isStarted       bool

	target     float64 // The cutoff frequency in absolute cents without the modulation.
	cutoff     float64
	cutoffStep float64
	cutoffLeft int // The number of samples until the cutoff frequency gets to its new value.
	q          float64
	qStep      float64
	qLeft      int

	gain, gainStep float64
}

// reset removes the state before a new note.
func (f *filter) reset() {
	f.past1, f.past2, f.cutoff, f.q, f.isStarted, f.gain, f.gainStep = 0, 0, -1, 0, false, 0, 0
}

// setQ changes the height of the resonance. The change is slow if the note has started.
//
// Parameters:
//   - height: the height in centibels.
func (f *filter) setQ(height float64) {
	const flat = float64(float32(3.01)) // Decibels. At this height, the gain at the cutoff frequency is the usual one.
	q := libm.Pow(10, (min(max(height/10, 0), 96)-flat)/20)
	if !f.isStarted {
		f.q, f.qLeft = q, 0
		return
	}
	f.qStep, f.qLeft = (q-f.q)/blockSize, blockSize
}

// setCutoff changes the cutoff frequency for the next block. A large change is slow.
//
// Parameters:
//   - modulation: the difference to the target in cents.
//   - most: the maximum of the result in absolute cents.
func (f *filter) setCutoff(modulation, most float64) {
	cutoff := f.target + modulation
	if cutoff > most {
		cutoff = most
	} else if cutoff < lowestCutoff {
		cutoff = lowestCutoff
	}
	change := cutoff - f.cutoff
	switch {
	case !f.isStarted:
		f.cutoff, f.cutoffLeft, f.isStarted = cutoff, 0, true
	case math.Abs(change) > 1:
		samples := float64(blockSize * min(max(f.q, 1), 5))
		f.cutoffStep, f.cutoffLeft = change/samples, int(samples+0.5)
	default:
		f.cutoff, f.cutoffLeft = cutoff, 0
		if change == 0 {
			return
		}
	}
	f.a1, f.a2, f.b02, f.b1 = f.coefficients(f.index(float32(f.cutoff)), float32(f.q))
}

// index returns the position of a cutoff frequency in the table with the angles.
//
// Parameters:
//   - cutoff: the frequency in absolute cents.
func (f *filter) index(cutoff float32) int {
	return min(max(int(cutoff)-lowestFilter, 0), len(f.angles)-1)
}

// coefficients calculates the coefficients of the filter.
//
// Parameters:
//   - index: the position of the cutoff frequency in the table with the angles.
//   - q: the quality.
func (f *filter) coefficients(index int, q float32) (a1, a2, b02, b1 float32) {
	a := &f.angles[index]
	alpha := a.sine / (2 * q)
	scale := 1 / (1 + alpha)
	b1 = (1 - a.cosine) * scale * (1 / float32(math.Sqrt(float64(q))))
	return -2 * a.cosine * scale, (1 - alpha) * scale, b1 * 0.5, b1
}

// apply filters samples.
//
// Parameters:
//   - samples: the samples. The function replaces them.
func (f *filter) apply(samples []float64) {
	past1, past2, gain, gainStep := f.past1, f.past2, f.gain, f.gainStep
	f.cutoff, f.q = float64(float32(f.cutoff)), float64(float32(f.q)) // The original has this limited precision.
	moving := min(max(f.cutoffLeft, f.qLeft, 0), len(samples))
	a1, a2, b02, b1 := float64(f.a1), float64(f.a2), float64(f.b02), float64(f.b1)
	if moving > 0 {
		cutoff, q, last := float32(f.cutoff), float32(f.q), -1
		cutoffStep, qStep := float32(f.cutoffStep), float32(f.qStep)
		for i, v := range samples[:moving] {
			center := v - float64(a1*past1) - float64(a2*past2)
			samples[i] = gain * (float64(b02*(center+past2)) + float64(b1*past1))
			past2, past1, gain = past1, center, gain+gainStep
			if f.cutoffLeft > 0 {
				f.cutoffLeft--
				cutoff += cutoffStep
			}
			if f.qLeft > 0 {
				f.qLeft--
				q += qStep
				last = -1
			}
			if index := f.index(cutoff); index != last {
				f.a1, f.a2, f.b02, f.b1 = f.coefficients(index, q)
				a1, a2, b02, b1, last = float64(f.a1), float64(f.a2), float64(f.b02), float64(f.b1), index
			}
		}
		f.cutoff, f.q = float64(cutoff), float64(q)
	}
	for i, v := range samples[moving:] {
		center := v - float64(a1*past1) - float64(a2*past2)
		samples[moving+i] = gain * (float64(b02*(center+past2)) + float64(b1*past1))
		past2, past1, gain = past1, center, gain+gainStep
	}
	f.past1, f.past2, f.gain = flush(past1), flush(past2), gain
}

// flush changes very small numbers to 0. Calculations with such numbers can be slow.
//
// Parameters:
//   - x: the number.
func flush(x float64) float64 {
	if math.Abs(x) < float64(float32(1e-20)) {
		return 0
	}
	return x
}

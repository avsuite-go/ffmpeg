// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil/tx"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

const (
	filterLength = 640
	foldLength   = 2 * bandCount
	mostSlots    = mostLines / bandCount
)

// slot contains the samples of all subbands at one time. The samples are complex.
type slot struct{ re, im [bandCount]float32 }

// filterBank changes samples to subbands and back. All channels share it.
type filterBank struct {
	transform *tx.Transform[float32]
	reversed  [filterLength]float32 // The window from its end to its start.
	inputs    [2][bandCount]float32
	outputs   [2][bandCount]float32
}

// newFilterBank makes a filter bank.
func newFilterBank() (*filterBank, error) {
	b := &filterBank{reversed: filterWindow}
	slices.Reverse(b.reversed[:])
	var err error
	b.transform, err = tx.New[float32](tx.MDCT, bandCount, true, -1, 0)
	return b, err
}

// transformAll applies the transform to the two inputs.
func (b *filterBank) transformAll() {
	for i := range b.inputs {
		b.transform.Real(b.outputs[i][:], b.inputs[i][:], 1)
	}
}

// analyse calculates one slot.
//
// Parameters:
//   - s: the function writes the subbands here.
//   - samples: the last filterLength samples. The first one is the oldest.
func (b *filterBank) analyse(s *slot, samples []float32) {
	var u [foldLength]float32
	fold.Best(&u, (*[filterLength]float32)(samples), &b.reversed)

	// The cosine and sine transforms of the 128 sums are transforms with 64 lines.
	cosines, sines := &b.inputs[0], &b.inputs[1]
	last := bandCount - 1
	cosines[last], sines[0] = -(u[126] + u[127]), u[126]-u[127]
	for i := 1; i < bandCount; i += 2 {
		x, y := u[126-i], u[i-1]
		cosines[last-i], sines[i] = x-y, -(x + y)
	}
	for i := 2; i < bandCount; i += 2 {
		x, y := u[126-i], u[i-1]
		cosines[last-i], sines[i] = y-x, x+y
	}
	b.transformAll()
	for i := 0; i < bandCount; i += 2 {
		s.re[i], s.re[i+1] = -b.outputs[0][i], b.outputs[0][i+1]
		s.im[i], s.im[i+1] = -b.outputs[1][i], -b.outputs[1][i+1]
	}
}

// The synthesis filter keeps this number of samples from the last slots, and has this number of new samples.
const (
	synthesisLength  = 10 * foldLength
	synthesisHistory = synthesisLength - foldLength
)

// synthesizer makes the samples of a channel from its subbands.
type synthesizer struct {
	// The memory contains the newest samples first.
	memory [synthesisHistory + mostSlots*foldLength]float32
}

// synthesize calculates samples.
//
// Parameters:
//   - b: the filter bank.
//   - output: the function writes the samples here.
//   - slots: the subbands. There are bandCount samples for each slot.
func (y *synthesizer) synthesize(b *filterBank, output []float32, slots []slot) {
	const scale = 1.0 / bandCount
	copy(y.memory[len(slots)*foldLength:], y.memory[:synthesisHistory])
	for i := range slots {
		s := &slots[i]
		for k := 0; k < bandCount; k += 2 {
			b.inputs[0][k], b.inputs[0][k+1] = -s.re[bandCount-1-k]*scale, s.re[bandCount-2-k]*scale
			b.inputs[1][k], b.inputs[1][k+1] = -s.im[k]*scale, s.im[k+1]*scale
		}
		b.transformAll()
		memory := (*[synthesisLength]float32)(y.memory[(len(slots)-1-i)*foldLength:])
		for n := range bandCount {
			cosine, sine := b.outputs[0][n], b.outputs[1][n]
			if n&1 != 0 {
				cosine = -cosine
			}
			memory[n], memory[foldLength-1-n] = sine-cosine, sine+cosine
		}
		unfold.Best((*[bandCount]float32)(output[i*bandCount:]), memory, &filterWindow)
	}
}

// fold multiplies samples by the window and adds the products at the same position in the five parts. The parameters are:
//   - dst: the function writes the sums here.
//   - samples: the samples.
//   - window: the window.
var fold = kernel.New(func(dst *[foldLength]float32, samples, window *[filterLength]float32) {
	for i := range dst {
		sum := float32(0)
		for k := i; k < filterLength; k += foldLength {
			sum += float32(samples[k] * window[k])
		}
		dst[i] = sum
	}
})

// unfold calculates the output of the synthesis filter. It uses the first half and the last half of alternate blocks. The parameters
// are:
//   - dst: the function writes the samples here.
//   - memory: the samples of the last ten slots.
//   - window: the window.
var unfold = kernel.New(func(dst *[bandCount]float32, memory *[synthesisLength]float32, window *[filterLength]float32) {
	for i := range dst {
		sum := float32(0)
		for k := range filterLength / foldLength {
			sum += float32(memory[2*foldLength*k+i] * window[foldLength*k+i])
			sum += float32(memory[2*foldLength*k+3*bandCount+i] * window[foldLength*k+bandCount+i])
		}
		dst[i] = sum
	}
})

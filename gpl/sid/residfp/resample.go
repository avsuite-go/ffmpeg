// Conversion of the cycles of the SID to samples
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2004, 2010 Dag Lem <resid@nimrod.no>
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from SincResampler.cpp, TwoPassSincResampler.h, Resampler.h and Limiter.h in libresidfp 1.1.0.

package residfp

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/kernel"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	historyLength = 2048 // The largest length of a filter. It is a power of 2.
	resampleBits  = 16   // The accuracy of the filters.
	cycleUnit     = 1024 // The unit for a part of an input sample.
	lanes         = 8    // The length of a filter in the memory is a multiple of this number. The additional values are 0.
)

// resampler changes the sample rate with a filter that is a sine cardinal function in a Kaiser window. It keeps the filter for
// a set of positions between two input samples and does a linear interpolation between the two nearest positions.
type resampler struct {
	filters [][]int32
	length  int // The length of the filters without the additional values.
	step    int // The distance between two output samples, in units of cycleUnit.
	offset  int // The distance to the next output sample.
	index   int
	history [2*historyLength + lanes]int32 // The last input samples, two times. Thus a filter can always read them in sequence.
	output  int32
}

// newResampler calculates the filters.
//
// Parameters:
//   - input, output: the sample rates.
//   - highest: the highest frequency that must stay correct.
func newResampler(input, output, highest float64) *resampler {
	attenuation := float64(-20 * libm.Log10(1.0/(1<<resampleBits)))
	beta := 0.1102 * (attenuation - 8.7)
	pass := float64(2 * highest / output)
	transition := 2 * math.Pi * float64(1-pass)
	ratio, inverse := input/output, output/input

	order := int(float64((attenuation-7.95)/float64(2.285*transition)) + 0.5)
	order += order & 1
	r := &resampler{length: int(float64(order)*ratio) + 1 | 1, step: int(ratio * cycleUnit)}
	r.filters = make([][]int32, int(math.Ceil(math.Sqrt(1.234*(1<<resampleBits))*inverse)))

	scale, half, window := 32768.0*math.Pi*inverse/math.Pi, float64(r.length/2), besselI0(beta)
	for i := range r.filters {
		filter := make([]int32, (r.length+lanes-1)/lanes*lanes)
		phase := float64(float64(i)/float64(len(r.filters))) + half
		for j := range r.length {
			x := float64(j) - phase
			position, angle := x/half, math.Pi*x*inverse
			value := scale
			if math.Abs(angle) >= 1e-8 {
				value *= libm.Sin(angle) / angle
			}
			if math.Abs(position) >= 1 {
				value = 0
			} else {
				value *= besselI0(beta*math.Sqrt(1-float64(position*position))) / window
			}
			filter[j] = int32(value)
		}
		r.filters[i] = filter
	}
	return r
}

// besselI0 returns the modified Bessel function of the first kind and the order 0, with a small error.
//
// Parameters:
//   - x: the argument.
func besselI0(x float64) float64 {
	const precision = 1e-6
	sum, term := 1.0, 1.0
	for n := 1.0; ; n++ {
		factor := x / 2 / n
		term = float64(term * float64(factor*factor))
		if sum += term; term < float64(precision*sum) {
			return sum
		}
	}
}

// add adds an input sample. It returns true if there is a new output sample.
//
// Parameters:
//   - sample: the input sample.
func (r *resampler) add(sample int32) bool {
	r.history[r.index], r.history[r.index+historyLength] = sample, sample
	r.index = (r.index + 1) % historyLength
	isReady := r.offset < cycleUnit
	if isReady {
		r.output = r.interpolate(r.offset)
		r.offset += r.step
	}
	r.offset -= cycleUnit
	return isReady
}

// interpolate calculates an output sample.
//
// Parameters:
//   - offset: the position after the last input sample.
func (r *resampler) interpolate(offset int) int32 {
	position := offset * len(r.filters)
	first, fraction := position/cycleUnit, int32(position%cycleUnit)
	start := r.index - r.length + historyLength - 1
	before := convolve.Best(r.history[start:], r.filters[first])
	if first++; first == len(r.filters) {
		first = 0
		start++
	}
	after := convolve.Best(r.history[start:], r.filters[first])
	return before + fraction*(after-before)>>10
}

// convolve returns the sum of the products of samples and the values of a filter.
//
// Parameters:
//   - samples: the samples.
//   - filter: the filter with 15 bits for the fraction. Its length is a multiple of lanes.
var convolve = kernel.New(convolvePlain)

// convolvePlain is the plain version of [convolve].
//
// Parameters: refer to convolve.
func convolvePlain(samples, filter []int32) int32 {
	sum := int32(convolveRounding)
	samples = samples[:len(filter)]
	for i, value := range filter {
		sum += samples[i] * value
	}
	return sum >> convolveBits
}

const (
	convolveBits     = 15
	convolveRounding = 1 << (convolveBits - 1)
)

// limit makes a sample from an output value. High values go through a curve, thus they do not get a hard limit.
//
// Parameters:
//   - x: the value.
func limit(x int32) int16 {
	const threshold = 28000
	largest, sign := int32(math.MaxInt16), int32(1)
	if x < 0 {
		x, largest, sign = -x, -math.MinInt16, -1
	}
	if x >= threshold {
		full := float64(largest)
		room := 1 - threshold/full
		value := room * libm.Tanh(1/room*(float64(x-threshold)/full))
		x = int32(threshold + float64(value*full))
	}
	return int16(sign * x)
}

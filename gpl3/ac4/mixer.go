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
	"github.com/avsuite-go/ffmpeg/internal/audiodsp"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

const filterHistory = 14 // The number of slots that a filter for diffuse sound needs from the past.

// allPass contains the filters for diffuse sound for some subbands. A filter does not change the level of a frequency, only its phase.
type allPass struct {
	first, end int
	delay      int
	taps       [3][]float32 // The feedback of each type of filter.
}

// allPasses contains the filters for all subbands.
var allPasses = []allPass{
	{0, 7, 7, [3][]float32{
		{0.5306, -0.4533, -0.6248, 0.0424, 0.4237, 0.4311, 0.1688}, {-0.4178, 0.1082, -0.2368, -0.1014, -0.1052, -0.3528, 0.4665},
		{0.4007, 0.4747, 0.2611, -0.1211, -0.4248, -0.2989, -0.1932},
	}},
	{7, 23, 10, [3][]float32{
		{0.5561, -0.3039, -0.5024, -0.1850}, {0.0425, 0.3235, -0.1556, 0.4958}, {-0.4361, 0.0345, 0.5215, -0.4178},
	}},
	{23, bandCount, 12, [3][]float32{{0.5773, 0.3321}, {0.2327, -0.3901}, {-0.6057, 0.3804}}},
}

// diffuserState is a filter that makes diffuse sound. It also decreases the level after the sudden start of a sound.
type diffuserState struct {
	input, output [filterHistory + mostSlots]slot
	peak          [mostParameterBands]float32
	level         [mostParameterBands]float32
	difference    [mostParameterBands]float32
}

// run filters the slots of a frame. The input is in d.input after the history. The result is valid until the next call.
//
// Parameters:
//   - result: the function writes the slots here.
//   - kind: the type of the filter.
func (d *diffuserState) run(result []slot, kind int) {
	count := len(result)
	for t := range result {
		x := &d.input[filterHistory+t]
		y := &d.output[filterHistory+t]
		*y = slot{}
		for _, p := range allPasses {
			taps := p.taps[kind]
			n := len(taps)
			d.addTo(y, &d.input[filterHistory+t-p.delay], taps[n-1], p.first, p.end)
			for i, tap := range taps {
				if i+1 < n {
					d.addTo(y, &d.input[filterHistory+t-p.delay-i-1], taps[n-2-i], p.first, p.end)
				} else {
					d.addTo(y, &d.input[filterHistory+t-p.delay-n], 1, p.first, p.end)
				}
				d.addTo(y, &d.output[filterHistory+t-i-1], -tap, p.first, p.end)
			}
		}
		result[t] = *y
		d.duck(&result[t], x)
	}
	copy(d.input[:filterHistory], d.input[count:])
	copy(d.output[:filterHistory], d.output[count:])
}

// addTo adds some subbands of a slot to an other slot.
//
// Parameters:
//   - y, x: the slots.
//   - gain: the gain of x.
//   - first, end: the range of the subbands.
func (d *diffuserState) addTo(y, x *slot, gain float32, first, end int) {
	audiodsp.MulAdd.Best(y.re[first:end], x.re[first:end], gain)
	audiodsp.MulAdd.Best(y.im[first:end], x.im[first:end], gain)
}

// duck decreases the level of diffuse sound after the sudden start of a sound.
//
// Parameters:
//   - y: the diffuse sound.
//   - x: the sound before the filter.
func (d *diffuserState) duck(y, x *slot) {
	const (
		decay    = 0.76592833836465
		speed    = 0.25
		strength = 1.5
		smallest = 1e-9
	)
	for band := range mostParameterBands {
		first, end := bandStarts[band], bandStarts[band+1]
		energy := float32(0)
		for k := first; k < end; k++ {
			energy += float32(x.re[k]*x.re[k]) + float32(x.im[k]*x.im[k])
		}
		d.peak[band] = max(decay*d.peak[band], energy)
		d.level[band] += float32(speed * (energy - d.level[band]))
		d.difference[band] += float32(speed * (d.peak[band] - energy - d.difference[band]))
		if strength*d.difference[band] <= d.level[band] {
			continue
		}
		gain := d.level[band] / (strength * (d.difference[band] + smallest))
		for k := first; k < end; k++ {
			y.re[k] *= gain
			y.im[k] *= gain
		}
	}
}

// gainCurve contains the present gain of a coefficient for each subband.
type gainCurve struct {
	gains  spectralGains
	hasRun bool
}

// mixer makes the output channels from the slots. It keeps the gains for the next frame.
type mixer struct {
	shape     int
	count     int // The number of coefficients in the last frame.
	inputs    []gainCurve
	outputs   []gainCurve
	diffusers []*diffuserState
	diffuse   [][mostSlots]slot
}

// run calculates the output channels.
//
// Parameters:
//   - m: the coefficients.
//   - source: a function that returns the input of a slot, or nil if the slot is silent.
//   - target: a function that returns the output of a channel, or nil if the output does not have this channel. The memory of the
//     output contains zero.
//   - count: the number of slots of the filter bank.
func (x *mixer) run(m *mixing, source func(index int) []slot, target func(channel int) []slot, count int) {
	if x.shape != m.shape || len(x.inputs) != len(m.inputs) || len(x.outputs) != len(m.outputs) || len(x.diffusers) != len(m.diffusers) {
		x.shape = m.shape
		x.inputs, x.outputs = make([]gainCurve, len(m.inputs)), make([]gainCurve, len(m.outputs))
		x.diffusers = make([]*diffuserState, len(m.diffusers))
		for i := range x.diffusers {
			x.diffusers[i] = &diffuserState{}
		}
		x.diffuse = make([][mostSlots]slot, len(m.diffusers))
	}
	for _, d := range x.diffusers {
		clear(d.input[filterHistory:][:count])
	}
	for i := range m.inputs {
		c := &m.inputs[i]
		x.inputs[i].apply(c, x.diffusers[c.target].input[filterHistory:][:count], source(c.source))
	}
	for i, d := range x.diffusers {
		d.run(x.diffuse[i][:count], m.diffusers[i].kind)
	}
	for i := range m.outputs {
		c := &m.outputs[i]
		var input []slot
		if c.source >= diffuseSource {
			input = x.diffuse[c.source-diffuseSource][:count]
		} else {
			input = source(c.source)
		}
		x.outputs[i].apply(c, target(c.target), input)
	}
}

// apply adds the input to the output.
//
// Parameters:
//   - c: the coefficient.
//   - output, input: the slots. If one of them is nil, the function only keeps the gains for the next frame.
func (g *gainCurve) apply(c *coefficient, output, input []slot) {
	if !g.hasRun {
		g.hasRun = true
		for k := range g.gains {
			g.gains[k] = c.initial
		}
	}
	add := func(from, to int, step *spectralGains) {
		if output == nil || input == nil {
			return
		}
		gains := g.gains
		for t := from; t < min(to, len(output)); t++ {
			mix.Best(&output[t], &input[t], &gains, step, c.first, c.end)
		}
	}
	var none spectralGains
	if c.timing == nil {
		for k := range g.gains {
			g.gains[k] = c.gain[0][0]
		}
		add(0, len(output), &none)
		return
	}

	count := mostSlots
	if input != nil {
		count = len(input)
	}
	bands := &bandMaps[c.bands]
	if c.isSudden {
		start := 0
		for set := range c.sets {
			next := min(max(start, c.slots[set]), count)
			add(start, next, &none)
			start = next
			for k := range g.gains {
				g.gains[k] = c.gain[set][bands[k]]
			}
		}
		add(start, count, &none)
		return
	}
	start := 0
	for set := range c.sets {
		next := count
		if set+1 < c.sets {
			next = count / 2
		}
		var step spectralGains
		for k := range step {
			step[k] = (c.gain[set][bands[k]] - g.gains[k]) / float32(next-start)
		}
		add(start, next, &step)
		for k := range g.gains {
			g.gains[k] = c.gain[set][bands[k]]
		}
		start = next
	}
}

// mix adds a slot to an other one. The gain of each subband changes before the function uses it. The parameters are:
//   - output, input: the slots.
//   - gains: the gains.
//   - step: the change of the gains.
//   - first, end: the range of the subbands.
var mix = kernel.New(mixPlain)

// mixPlain is the version of mix for all processors.
//
// Parameters: refer to mix.
func mixPlain(output, input *slot, gains, step *spectralGains, first, end int) {
	for k := first; k < end; k++ {
		gains[k] += step[k]
		output.re[k] += float32(input.re[k] * gains[k])
		output.im[k] += float32(input.im[k] * gains[k])
	}
}

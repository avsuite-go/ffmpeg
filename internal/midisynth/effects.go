// Reverb and chorus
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

// Ported to Go from src/rvoice/fluid_rev_dattorro.cpp and src/rvoice/fluid_chorus.c in FluidSynth 2.6.4.

package midisynth

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// delayLine is a memory that gives each sample back after a constant time.
type delayLine struct {
	samples  []float32
	position int // The oldest sample.
	last     float32
}

// newDelayLine makes a delay line.
//
// Parameters:
//   - size: the delay in samples.
func newDelayLine(size int) delayLine { return delayLine{samples: make([]float32, size)} }

// reset removes the samples.
func (d *delayLine) reset() {
	clear(d.samples)
	d.position, d.last = 0, 0
}

// push replaces the oldest sample.
//
// Parameters:
//   - v: the new sample.
func (d *delayLine) push(v float32) {
	d.samples[d.position] = v
	if d.position++; d.position == len(d.samples) {
		d.position = 0
	}
}

// process stores a sample and returns the oldest one.
//
// Parameters:
//   - v: the new sample.
func (d *delayLine) process(v float32) float32 {
	d.last = d.samples[d.position]
	d.push(v)
	return d.last
}

// at returns a sample that is in the line.
//
// Parameters:
//   - offset: the position after the oldest sample.
func (d *delayLine) at(offset int) float32 {
	i := d.position + offset
	if i >= len(d.samples) {
		i -= len(d.samples)
	}
	return d.samples[i]
}

// allpass is an all-pass filter. It changes the phases of the frequencies, but not their amplitudes.
type allpass struct {
	delayLine
	feedback float32
}

// process filters a sample.
//
// Parameters:
//   - v: the sample.
func (a *allpass) process(v float32) float32 {
	oldest := a.samples[a.position]
	v = float32(v) + float32(oldest*a.feedback)
	a.push(v)
	return oldest - float32(v*a.feedback)
}

// smoother is a low-pass filter.
type smoother struct{ state, input, feedback float32 }

// process filters a sample.
//
// Parameters:
//   - v: the sample.
func (s *smoother) process(v float32) float32 {
	s.state = float32(s.input*v) + float32(s.feedback*s.state)
	return s.state
}

// reverb makes the echoes of a room with the method of Jon Dattorro. Two halves of a circle send their sound to each other.
type reverb struct {
	before       delayLine
	bandwidth    smoother
	inputs       [4]allpass
	halves       [2]reverbHalf
	taps         [2][7]int // The positions of the samples for the two sides of the output.
	decay        float32
	same, across float64 // The gains from each side of the circle to the same side and to the other side.
}

// reverbHalf is one half of the circle.
type reverbHalf struct {
	first       allpass
	firstDelay  delayLine
	damping     smoother
	second      allpass
	secondDelay delayLine
}

// process sends a sample through the half.
//
// Parameters:
//   - v: the sample.
//   - decay: the gain, which makes the echoes shorter.
func (h *reverbHalf) process(v, decay float32) {
	v = h.damping.process(h.firstDelay.process(h.first.process(v)))
	h.secondDelay.process(h.second.process(decay * v))
}

// output calculates the sum of samples from the two halves.
//
// Parameters:
//   - other: the second half. Its sound has the largest effect.
//   - taps: the positions of the samples.
func (h *reverbHalf) output(other *reverbHalf, taps *[7]int) float32 {
	return other.firstDelay.at(taps[0]) + other.firstDelay.at(taps[1]) - other.second.at(taps[2]) + other.secondDelay.at(taps[3]) -
		h.firstDelay.at(taps[4]) - h.second.at(taps[5]) - h.secondDelay.at(taps[6])
}

// newReverb makes the reverb with the standard values of FluidSynth.
//
// Parameters:
//   - rate: the sample rate.
func newReverb(rate float64) *reverb {
	const (
		originalRate             = 29761 // The times of the original design are samples at this rate.
		room, damp, width, level = 0.5, float32(0.2), float64(float32(0.8)), float64(float32(0.7))
		bandwidth                = float32(0.9999)
	)
	samples := func(seconds float32) int { return max(int(float64(float64(seconds)*rate)+0.5), 1) }
	line := func(size float64) delayLine { return newDelayLine(samples(float32(size / originalRate))) }
	half := func(sizes [4]float64) reverbHalf {
		return reverbHalf{
			first: allpass{line(sizes[0]), 0.7}, firstDelay: line(sizes[1]), damping: smoother{input: 1 - damp, feedback: damp},
			second: allpass{line(sizes[2]), 0.5}, secondDelay: line(sizes[3]),
		}
	}
	wet := level / (1 + float64(width*float64(float32(0.2))))
	r := &reverb{
		before:    newDelayLine(samples(float32(4) / 1000)),
		bandwidth: smoother{input: bandwidth, feedback: 1 - bandwidth},
		inputs:    [4]allpass{{line(142), 0.75}, {line(107), 0.75}, {line(379), 0.625}, {line(277), 0.625}},
		halves:    [2]reverbHalf{half([4]float64{672, 4453, 1800, 3720}), half([4]float64{908, 4217, 2656, 3163})},
		decay:     float32(float64(float32(0.2)) + float64(room*float64(float32(0.78)))),
		same:      wet * (width/2 + 0.5),
		across:    wet * ((1 - width) / 2),
	}
	for side, taps := range [2][7]float64{{266, 2974, 1913, 1996, 1990, 187, 1066}, {353, 3627, 1228, 2673, 2111, 335, 121}} {
		for i, tap := range taps {
			r.taps[side][i] = samples(float32(tap / originalRate))
		}
	}
	return r
}

// reset removes the echoes.
func (r *reverb) reset() {
	r.before.reset()
	r.bandwidth.state = 0
	for i := range r.inputs {
		r.inputs[i].reset()
	}
	for i := range r.halves {
		h := &r.halves[i]
		h.first.reset()
		h.firstDelay.reset()
		h.damping.state = 0
		h.second.reset()
		h.secondDelay.reset()
	}
}

// process adds the echoes to the output.
//
// Parameters:
//   - in: the sound without echoes.
//   - left: the left side of the output.
//   - right: the right side of the output.
func (r *reverb) process(in, left, right *block) {
	first, second := &r.halves[0], &r.halves[1]
	for i, v := range in {
		split := r.bandwidth.process(r.before.process(float32(v) * 0.6))
		for j := range r.inputs {
			split = r.inputs[j].process(split)
		}
		first.process(split+float32(r.decay*second.secondDelay.last), r.decay)
		second.process(split+float32(r.decay*first.secondDelay.last), r.decay)
		l, r2 := float64(first.output(second, &r.taps[0])), float64(second.output(first, &r.taps[1]))
		left[i] += float64(l*r.same) + float64(r2*r.across)
		right[i] += float64(r2*r.same) + float64(l*r.across)
	}
}

const (
	chorusVoices = 3
	chorusSize   = 2048 + 1
	chorusPeriod = 5 // The number of samples for which the speed of a voice is constant.
)

// chorus adds copies of the sound with a delay that changes slowly.
type chorus struct {
	line         [chorusSize]float64
	position     int     // The oldest sample.
	center       float64 // The position in the line for the average delay.
	depth        float64 // The maximum difference to the average delay in samples.
	time         int
	voices       [chorusVoices]chorusVoice
	same, across float64 // The gains from the voices of each side to the same side and to the other side.
}

// chorusVoice is one copy of the sound.
type chorusVoice struct {
	sine     sineWave
	position int
	fraction float64
	state    float64
}

// sineWave calculates a sine wave with a recursion.
type sineWave struct{ factor, last, previous, start float64 }

// newSineWave makes a wave.
//
// Parameters:
//   - step: the angle between two values.
//   - phase: the angle at the start.
func newSineWave(step, phase float64) sineWave {
	return sineWave{2 * libm.Cos(step), libm.Sin(phase), libm.Sin(phase - step), libm.Sin(math.Pi/2 - step)}
}

// next returns the next value. It corrects the errors of the recursion at each peak.
func (s *sineWave) next() float64 {
	v := float64(s.factor*s.last) - s.previous
	s.previous = s.last
	switch {
	case v >= 1:
		v, s.previous = 1, s.start
	case v <= -1:
		v, s.previous = -1, -s.start
	}
	s.last = v
	return v
}

// newChorus makes the chorus with the standard values of FluidSynth.
//
// Parameters:
//   - rate: the sample rate.
func newChorus(rate float64) *chorus {
	const width, level, speed, depth = 10, float64(float32(0.6)), float64(float32(0.2)), 4.25
	half := int(depth/1000.*rate) / 2
	wet := level / (1 + float64(width*float64(float32(0.2))))
	c := &chorus{
		center: float64(chorusSize - 1 - half), depth: float64(half), time: chorusPeriod,
		same: wet * (width/2 + 0.5), across: wet * ((1. - width) / 2),
	}
	step := 2 * math.Pi * float64(float32(speed*chorusPeriod)) / float64(float32(rate))
	for i := range c.voices {
		c.voices[i].sine = newSineWave(step, 2*math.Pi/360*float64(360/chorusVoices*i))
	}
	return c
}

// reset removes the sound from the memory.
func (c *chorus) reset() {
	clear(c.line[:])
	for i := range c.voices {
		c.voices[i].state, c.voices[i].fraction = 0, 0
	}
}

// voice returns the next sample of a voice.
//
// Parameters:
//   - v: the voice.
func (c *chorus) voice(v *chorusVoice) float64 {
	if c.time >= chorusPeriod {
		position := c.center + float64(v.sine.next()*c.depth)
		whole := int(position)
		if position < 0 {
			whole = int(position - 1)
			v.position = whole + chorusSize
		} else if v.position = whole; whole >= chorusSize {
			v.position -= chorusSize
		}
		v.fraction = position - float64(whole)
	}
	out := c.line[v.position]
	if v.position++; v.position >= chorusSize {
		v.position -= chorusSize
	}
	v.state = out + float64(v.fraction*(c.line[v.position]-v.state))
	return v.state
}

// process adds the chorus to the output.
//
// Parameters:
//   - in: the sound without the chorus.
//   - left: the left side of the output.
//   - right: the right side of the output.
func (c *chorus) process(in, left, right *block) {
	for i, sample := range in {
		c.time++
		first, second, third := c.voice(&c.voices[0]), c.voice(&c.voices[1]), c.voice(&c.voices[2])
		if c.time >= chorusPeriod {
			c.time = 0
			if c.center += chorusPeriod; c.center >= chorusSize {
				c.center -= chorusSize
			}
		}
		c.line[c.position] = sample
		if c.position++; c.position == chorusSize {
			c.position = 0
		}
		// The two sides have the same number of voices. Thus the last voice is on both sides.
		l, r := first+third, second+third
		left[i] += float64(l*c.same) + float64(r*c.across)
		right[i] += float64(r*c.same) + float64(l*c.across)
	}
}

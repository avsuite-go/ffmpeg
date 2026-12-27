// Envelopes and low-frequency oscillators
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

// Ported to Go from src/rvoice/fluid_adsr_env.h and src/rvoice/fluid_lfo.h in FluidSynth 2.6.4.

package midisynth

import "math"

// These are the stages of an envelope.
const (
	stageDelay = iota
	stageAttack
	stageHold
	stageDecay
	stageSustain
	stageRelease
	stageFinished
	stageCount
)

// stage tells how the value of an envelope changes in one stage. The new value is the value*factor+step.
type stage struct {
	count                   uint32 // The number of blocks.
	factor, step, low, high float64
}

// envelope is a value that changes in different stages during a note.
type envelope struct {
	stages [stageCount]stage
	stage  int
	count  uint32 // The number of blocks in the current stage.
	value  float64
}

// prepare sets the stages that are always the same.
func (e *envelope) prepare() {
	e.stages[stageSustain] = stage{math.MaxUint32, 1, 0, -1, 2}
	e.stages[stageFinished] = stage{math.MaxUint32, 0, 0, -1, 1}
}

// reset goes to the start of the envelope.
func (e *envelope) reset() { e.stage, e.count, e.value = stageDelay, 0, 0 }

// enter goes to a stage. The value stays the same.
//
// Parameters:
//   - stage: the stage.
func (e *envelope) enter(stage int) { e.stage, e.count = stage, 0 }

// advance calculates the value for the next block.
func (e *envelope) advance() {
	s := &e.stages[e.stage]
	for e.count >= s.count {
		if e.stage == stageDecay {
			e.value = s.low * s.factor
		}
		e.enter(e.stage + 1)
		s = &e.stages[e.stage]
	}
	x := float64(s.factor*e.value) + s.step
	switch {
	case x < s.low:
		x = s.low
		e.enter(e.stage + 1)
	case x > s.high:
		x = s.high
		e.enter(e.stage + 1)
	default:
		e.count++
	}
	e.value = x
}

// oscillator is a low-frequency oscillator with a triangular wave from -1 to 1.
type oscillator struct {
	value, step float64
	delay       uint32 // The number of samples before the start.
}

// reset goes to the start of the wave.
func (o *oscillator) reset() { o.value, o.step = 0, 0 }

// setStep changes the frequency.
//
// Parameters:
//   - step: the change of the value for each block.
func (o *oscillator) setStep(step float64) {
	if o.step < 0 {
		step = -step
	}
	o.step = step
}

// advance calculates the value for the next block.
//
// Parameters:
//   - time: the number of samples since the start of the note.
func (o *oscillator) advance(time uint32) {
	if time < o.delay {
		return
	}
	o.value += o.step
	switch {
	case o.value > 1:
		o.step, o.value = -o.step, 2-o.value
	case o.value < -1:
		o.step, o.value = -o.step, -2-o.value
	}
}

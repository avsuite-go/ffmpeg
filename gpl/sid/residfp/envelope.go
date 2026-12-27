// Envelope generators of the SID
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

// Ported to Go from EnvelopeGenerator.cpp and EnvelopeGenerator.h in libresidfp 1.1.0.

package residfp

// phase is a part of the envelope.
type phase uint8

const (
	attack phase = iota
	decay        // This is also the sustain.
	release
)

// counterStart is the start value of the shift register that counts the cycles between two steps.
const counterStart = 0x7fff

// ratePeriods has the values of the shift register at the end of the period, for each value of the registers for the rates.
var ratePeriods = [16]uint16{
	0x007f, 0x3000, 0x1e00, 0x0660, 0x0182, 0x5573, 0x000e, 0x3805, 0x2424, 0x2220, 0x090c, 0x0ecd, 0x010e, 0x23f7, 0x5237, 0x64a8,
}

// envelope is an envelope generator. A shift register with 15 bits gives the rate, and a second counter makes the decay and
// the release slower at low levels, which is an approximation to an exponential curve. Each change of a register goes
// through a pipeline of some cycles.
type envelope struct {
	counter uint16 // The shift register.
	rate    uint16 // The value of the shift register at which it starts again.

	divider       uint8 // The second counter.
	dividerPeriod uint8
	nextPeriod    uint8 // The period from the next cycle on, or 0.

	statePipeline, levelPipeline, dividerPipeline uint8 // The numbers of cycles before the changes.

	state, nextState phase
	isCounting       bool // The level did not stop at 0.
	hasGate          bool
	isPeriodEnd      bool

	level        uint8
	readable     uint8 // The value of the register ENV3.
	rates        [3]uint8
	sustainLevel uint8
}

// clock advances the generator by one cycle.
func (e *envelope) clock() {
	e.readable = e.level
	if e.nextPeriod != 0 {
		e.dividerPeriod, e.nextPeriod = e.nextPeriod, 0
	}
	if e.statePipeline != 0 {
		e.changeState()
	}
	if e.levelPipeline|e.dividerPipeline != 0 || e.isPeriodEnd {
		e.advance()
	}
	if e.counter != e.rate {
		e.counter = e.counter>>1 | (e.counter<<14^e.counter<<13)&0x4000
	} else {
		e.isPeriodEnd = true
	}
}

// advance does the steps of the pipelines.
func (e *envelope) advance() {
	if e.levelPipeline != 0 {
		if e.levelPipeline--; e.levelPipeline == 0 {
			e.step()
			return
		}
	}
	if e.dividerPipeline != 0 {
		if e.dividerPipeline--; e.dividerPipeline == 0 {
			e.divider = 0
			if e.state == decay && e.level != e.sustainLevel || e.state == release {
				e.levelPipeline = 1
			}
			return
		}
	}
	if !e.isPeriodEnd {
		return
	}
	e.counter, e.isPeriodEnd = counterStart, false
	if e.state == attack {
		e.divider, e.levelPipeline = 0, 2
	} else if e.isCounting {
		if e.divider++; e.divider == e.dividerPeriod {
			e.dividerPipeline = 2
			if e.dividerPeriod == 1 {
				e.dividerPipeline = 1
			}
		}
	}
}

// step changes the level by 1.
func (e *envelope) step() {
	if !e.isCounting {
		return
	}
	if e.state == attack {
		if e.level++; e.level == 0xff {
			e.nextState, e.statePipeline = decay, 3
		}
	} else if e.level--; e.level == 0 {
		e.isCounting = false
	}
	switch e.level {
	case 0xff, 0x00:
		e.nextPeriod = 1
	case 0x5d:
		e.nextPeriod = 2
	case 0x36:
		e.nextPeriod = 4
	case 0x1a:
		e.nextPeriod = 8
	case 0x0e:
		e.nextPeriod = 16
	case 0x06:
		e.nextPeriod = 30
	}
}

// changeState does the steps of the change to the next state.
func (e *envelope) changeState() {
	e.statePipeline--
	switch e.nextState {
	case attack:
		if e.statePipeline == 1 {
			// The generator uses the rate of the decay for one cycle.
			e.rate = ratePeriods[e.rates[decay]]
		} else if e.statePipeline == 0 {
			e.setState(attack)
			e.isCounting = true
		}
	case decay:
		if e.statePipeline == 0 {
			e.setState(decay)
		}
	case release:
		if e.state == attack && e.statePipeline == 0 || e.state == decay && e.statePipeline == 1 {
			e.setState(release)
		}
	}
}

// setState changes the state and the rate.
//
// Parameters:
//   - state: the new state.
func (e *envelope) setState(state phase) {
	e.state, e.rate = state, ratePeriods[e.rates[state]]
}

// setControl sets the control register of the voice.
//
// Parameters:
//   - value: the value of the register.
func (e *envelope) setControl(value uint8) {
	hasGate := value&1 != 0
	if hasGate == e.hasGate {
		return
	}
	e.hasGate = hasGate
	if !hasGate {
		e.nextState, e.statePipeline = release, 2
		if e.levelPipeline > 0 {
			e.statePipeline = 3
		}
		return
	}
	e.nextState, e.statePipeline = attack, 2
	switch {
	case e.dividerPipeline == 2, e.isPeriodEnd && e.dividerPeriod == 1:
		e.levelPipeline = 2
	case e.isPeriodEnd:
		e.levelPipeline = 4
	case e.dividerPipeline == 1:
		e.statePipeline = 3
	}
}

// setRate sets the rate of a state.
//
// Parameters:
//   - state: the state.
//   - value: a value from 0 to 15.
func (e *envelope) setRate(state phase, value uint8) {
	if e.rates[state] = value; e.state == state {
		e.rate = ratePeriods[value]
	}
}

// setAttackDecay sets the register for the attack and the decay.
//
// Parameters:
//   - value: the value of the register.
func (e *envelope) setAttackDecay(value uint8) {
	e.setRate(attack, value>>4)
	e.setRate(decay, value&15)
}

// setSustainRelease sets the register for the sustain and the release.
//
// Parameters:
//   - value: the value of the register.
func (e *envelope) setSustainRelease(value uint8) {
	e.sustainLevel = value&0xf0 | value>>4
	e.setRate(release, value&15)
}

// reset sets the registers to 0. It does not change the level.
func (e *envelope) reset() {
	*e = envelope{counter: e.counter, level: e.level, readable: e.readable, nextState: e.nextState,
		dividerPeriod: 1, isPeriodEnd: true, isCounting: true}
	e.setState(release)
}

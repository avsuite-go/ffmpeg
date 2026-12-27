// Registers of the SID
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

// Ported to Go from SID.cpp, SID.h and Voice.h in libresidfp 1.1.0.

package residfp

import "math"

const (
	voiceCount     = 3
	voiceRegisters = 7 // The number of registers for one voice.
)

// The registers after the registers of the voices.
const (
	registerCutoffLow = voiceCount*voiceRegisters + iota
	registerCutoffHigh
	registerResonance
	registerVolume
	registerPaddleX
	registerPaddleY
	registerOscillator3
	registerEnvelope3
)

// voice has the two generators of a voice.
type voice struct {
	waveform waveform
	envelope envelope
}

// Chip is a SID.
type Chip struct {
	voices   [voiceCount]voice
	filter   *filter
	external externalFilter
	first    *resampler // The resampler to a sample rate between the two sample rates. This is faster than one filter.
	second   *resampler
	gain     int32

	bus         uint8 // The last value on the data bus. A register that a program can only write gives this value.
	busTime     int   // The number of cycles before the value on the data bus goes away.
	busDuration int
	untilSync   int // The number of cycles before a voice possibly synchronizes the next voice.
}

// New creates a chip.
//
// Parameters:
//   - model: the version of the chip.
//   - clockRate: the number of cycles in a second.
//   - sampleRate: the number of samples in a second.
func New(model Model, clockRate, sampleRate float64) *Chip {
	c := &Chip{external: newExternalFilter(clockRate), gain: 5, busDuration: 0xa2000}
	if model == MOS6581 {
		c.gain, c.busDuration = 3, 0x1d00
	}
	m := models[model]()
	c.filter = newFilter(m)
	for i := range c.voices {
		w := &c.voices[i].waveform
		w.previous, w.next = &c.voices[(i+2)%voiceCount].waveform, &c.voices[(i+1)%voiceCount].waveform
		w.setModel(m)
		c.voices[i].envelope = envelope{counter: counterStart, level: 0xaa, nextState: release}
	}
	highest := min(sampleRate*0.45, 20000)
	if sampleRate > 44000 {
		highest = 20000
	}
	middle := 2*highest + math.Sqrt(2*highest*clockRate*(sampleRate-2*highest)/sampleRate)
	c.first, c.second = newResampler(clockRate, middle, highest), newResampler(middle, sampleRate, highest)
	c.Reset()
	return c
}

// Reset sets all registers to 0.
func (c *Chip) Reset() {
	for i := range c.voices {
		c.voices[i].waveform.reset()
		c.voices[i].envelope.reset()
	}
	c.filter.reset()
	c.bus, c.busTime = 0, 0
	c.findSync()
}

// Read returns the value of a register.
//
// Parameters:
//   - register: the number of the register from 0 to 31.
func (c *Chip) Read(register int) uint8 {
	switch register {
	case registerPaddleX, registerPaddleY:
		c.bus = 0xff
	case registerOscillator3:
		c.bus = uint8(c.voices[2].waveform.readable >> 4)
	case registerEnvelope3:
		c.bus = c.voices[2].envelope.readable
	default:
		c.busTime /= 2
		return c.bus
	}
	c.busTime = c.busDuration
	return c.bus
}

// Write sets a register.
//
// Parameters:
//   - register: the number of the register from 0 to 31.
//   - value: the new value.
func (c *Chip) Write(register int, value uint8) {
	c.bus, c.busTime = value, c.busDuration
	switch register {
	case registerCutoffLow:
		c.filter.setCutoff(c.filter.cutoff&^7 | int(value&7))
	case registerCutoffHigh:
		c.filter.setCutoff(c.filter.cutoff&7 | int(value)<<3)
	case registerResonance:
		c.filter.setResonance(value)
	case registerVolume:
		c.filter.setVolume(value)
	default:
		if register < registerCutoffLow {
			c.voices[register/voiceRegisters].write(register%voiceRegisters, value)
		}
	}
	c.findSync()
}

// write sets a register of a voice.
//
// Parameters:
//   - register: the number of the register from 0 to 6.
//   - value: the new value.
func (v *voice) write(register int, value uint8) {
	w := &v.waveform
	switch register {
	case 0:
		w.frequency = w.frequency&^0xff | uint32(value)
	case 1:
		w.frequency = w.frequency&0xff | uint32(value)<<8
	case 2:
		w.pulseWidth = w.pulseWidth&^0xff | uint32(value)
	case 3:
		w.pulseWidth = w.pulseWidth&0xff | uint32(value&15)<<8
	case 4:
		w.setControl(value)
		v.envelope.setControl(value)
	case 5:
		v.envelope.setAttackDecay(value)
	case 6:
		v.envelope.setSustainRelease(value)
	}
}

// findSync calculates the next cycle in which a voice possibly synchronizes the next voice.
func (c *Chip) findSync() {
	c.untilSync = math.MaxInt
	for i := range c.voices {
		if w := &c.voices[i].waveform; w.next.isSynchronized {
			c.untilSync = min(c.untilSync, w.cyclesToTop())
		}
	}
}

// Clock advances the chip and adds the new samples to a slice.
//
// Parameters:
//   - cycles: the number of cycles.
//   - samples: the slice.
func (c *Chip) Clock(cycles int, samples []int16) []int16 {
	if c.busTime != 0 {
		if c.busTime -= cycles; c.busTime <= 0 {
			c.bus, c.busTime = 0, 0
		}
	}
	for cycles > 0 {
		count := min(cycles, c.untilSync)
		for range count {
			for i := range c.voices {
				c.voices[i].waveform.clock()
				c.voices[i].envelope.clock()
			}
			output := c.external.clock(int32(c.filter.clock(&c.voices)) + math.MinInt16)
			if c.first.add(output) && c.second.add(c.first.output) {
				samples = append(samples, limit(c.gain*c.second.output/2))
			}
		}
		cycles -= count
		if c.untilSync -= count; c.untilSync == 0 {
			for i := range c.voices {
				c.voices[i].waveform.synchronize()
			}
			c.findSync()
		}
	}
	return samples
}

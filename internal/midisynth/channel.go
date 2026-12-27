// State of the MIDI channels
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

// Ported to Go from src/synth/fluid_chan.c and src/synth/fluid_synth.c in FluidSynth 2.6.4.

package midisynth

import "github.com/avsuite-go/ffmpeg/internal/soundfont"

// These are the numbers of the controllers.
const (
	controlBankHigh       = 0
	controlModulation     = 1
	controlPortamentoTime = 5
	controlDataHigh       = 6
	controlVolume         = 7
	controlBalance        = 8
	controlPan            = 10
	controlExpression     = 11
	controlLow            = 32 // The first controller with the lowest 7 bits of the controllers from 0 to 31.
	controlBankLow        = controlBankHigh + controlLow
	controlPortamentoLow  = controlPortamentoTime + controlLow
	controlDataLow        = controlDataHigh + controlLow
	controlSustain        = 64
	controlPortamento     = 65
	controlSostenuto      = 66
	controlLegato         = 68
	controlSound1         = 70
	controlSound7         = 76
	controlSound10        = 79
	controlPortamentoKey  = 84
	controlReverb         = 91
	controlChorus         = 93
	controlEffect5        = 95
	controlSpecificLow    = 98 // The parameters that depend on the manufacturer.
	controlSpecificHigh   = 99
	controlParameterLow   = 100 // The parameters from the MIDI specification.
	controlParameterHigh  = 101
	controlSoundsOff      = 120
	controlReset          = 121
	controlNotesOff       = 123
	controlLocal          = 122
	controlOmniOff        = 124
	controlOmniOn         = 125
	controlPolyOff        = 126
	controlPolyOn         = 127
)

// ChannelCount is the number of MIDI channels.
const ChannelCount = 16

const (
	drumChannel = 9
	drumBank    = 128
	noKey       = 255 // It is also the value of controlPortamentoKey without a message.
	centerBend  = 0x2000
	mostHeld    = 10 // The maximum number of keys that a channel with one voice remembers.
)

// mode is a set of bits that tells how a channel uses the messages.
type mode int

const (
	modeMono    mode = 1 << iota // The channel plays only one note at a time.
	modeOmniOff                  // The channel uses only the messages for its own number.
	modeBasic                    // It is the first channel of a group.
	modeEnabled

	modeMask = modeMono | modeOmniOff
)

// bankStyle tells how the messages for the bank operate.
type bankStyle int

const (
	bankGS  bankStyle = iota // The high part is the bank.
	bankGM                   // There are no banks.
	bankGM2                  // The high part selects drums or other instruments, and the low part is the bank.
	bankXG                   // It is almost the same as bankGM2.
)

// tuning contains the pitch of each key in cents.
type tuning [128]float64

// newTuning returns the usual pitches.
func newTuning() *tuning {
	t := &tuning{}
	for key := range t {
		t[key] = float64(key) * 100
	}
	return t
}

// heldKey is a key that is down.
type heldKey struct{ key, velocity int }

// channel is the state of a MIDI channel.
type channel struct {
	synth         *Synth
	number        int
	mode          mode
	groupSize     int // The number of channels in the group.
	monoValue     int // The size of the group from the last message.
	isDrum        bool
	bank, program int
	preset        *soundfont.Preset // It can be nil.
	tuning        *tuning
	tuningBank    int

	controls        [128]uint8
	keyPressure     [128]uint8
	pressure        uint8
	bend            int
	bendRange       float32 // Semitones.
	modulationRange float32 // Cents.

	// held contains the keys that are down. The last key is the newest one. A channel with many voices has only the last key.

	held          []heldKey
	isLegato      bool // At the last key, a different key was down.
	previousKey   int
	sustainedKey  int // The key that a pedal holds, if the channel has only one voice.
	sostenutoNote uint32

	specific       int // The number of the generator from the messages for a parameter.
	isSpecificLast bool
	parameters     [soundfont.GeneratorCount]float64
	overrides      map[soundfont.Generator]float64 // These values replace the values in the file.
}

// isOn tells if a controller for a pedal or a switch is on.
//
// Parameters:
//   - control: the number of the controller.
func (c *channel) isOn(control int) bool { return c.controls[control] >= 64 }

// isMono tells if the channel plays only one note at a time.
func (c *channel) isMono() bool { return c.mode&modeMono != 0 || c.isOn(controlLegato) }

// reset sets the state at the start.
func (c *channel) reset() {
	*c = channel{
		synth: c.synth, number: c.number, held: c.held[:0], previousKey: noKey, sustainedKey: noKey,
		isDrum: c.number == drumChannel,
	}
	if c.isDrum {
		c.bank = drumBank
	}
	c.preset = c.synth.font.Preset(c.bank, 0)
	c.resetControls(false)
}

// resetControls sets the usual values of the controllers.
//
// Parameters:
//   - keep: keep the values that the message for the reset of the controllers does not change.
func (c *channel) resetControls(keep bool) {
	c.pressure, c.bend, c.parameters, c.overrides = 0, centerBend, [soundfont.GeneratorCount]float64{}, nil
	for i := range c.controls {
		if keep {
			switch {
			case i >= controlSoundsOff, i >= controlReverb && i <= controlEffect5, i >= controlSound1 && i <= controlSound10:
				continue
			}
			switch i &^ controlLow {
			case controlBankHigh, controlVolume, controlPan, controlBalance:
				if i < 2*controlLow {
					continue
				}
			}
		}
		c.controls[i] = 0
	}
	c.controls[controlPortamentoKey] = noKey
	c.keyPressure = [128]uint8{}
	for _, i := range []int{
		controlParameterLow, controlParameterHigh, controlSpecificLow, controlSpecificHigh, controlExpression,
		controlExpression + controlLow,
	} {
		c.controls[i] = 127
	}
	if keep {
		return
	}
	switch {
	case c.synth.banks == bankGM2 && c.isDrum:
		c.controls[controlBankHigh] = 120
	case c.synth.banks == bankGM2:
		c.controls[controlBankHigh] = 121
	case c.synth.banks == bankXG && c.isDrum:
		c.controls[controlBankHigh] = 127
	}
	c.bendRange, c.modulationRange = 2, 50
	for i := controlSound1; i <= controlSound10; i++ {
		c.controls[i] = 64
	}
	c.controls[controlVolume], c.controls[controlPan], c.controls[controlBalance] = 100, 64, 64
}

// setBankHigh uses the high part of a bank.
//
// Parameters:
//   - value: the value of the controller.
func (c *channel) setBankHigh(value int) {
	switch c.synth.banks {
	case bankGS:
		if c.isDrum {
			value += drumBank
		}
		c.bank = value
	case bankGM2:
		switch value {
		case 120:
			c.isDrum, c.bank = true, drumBank
		case 121:
			c.isDrum, c.bank = false, c.bank&127
		}
	case bankXG:
		if c.isDrum = value == 120 || value == 126 || value == 127; c.isDrum {
			c.bank = drumBank
		}
	}
}

// setBankLow uses the low part of a bank.
//
// Parameters:
//   - value: the value of the controller.
func (c *channel) setBankLow(value int) {
	if (c.synth.banks == bankGM2 || c.synth.banks == bankXG) && !c.isDrum {
		c.bank = value
	}
}

// setProgram selects a preset. If the file does not have it, the function selects a similar one.
//
// Parameters:
//   - program: the number of the program.
func (c *channel) setProgram(program int) {
	c.program = program
	bank := 0
	if c.isDrum {
		bank = drumBank
	}
	for _, choice := range [][2]int{{c.bank, program}, {bank, program}, {bank, 0}} {
		if c.preset = c.synth.font.Preset(choice[0], choice[1]); c.preset != nil {
			return
		}
	}
}

// keyPitch returns the pitch of a key in cents with the tuning of the channel.
//
// Parameters:
//   - key: the key.
func (c *channel) keyPitch(key int) float64 {
	return c.tuning[min(max(key, 0), 127)] + float64(100*c.parameters[soundfont.CoarseTune]) + c.parameters[soundfont.FineTune]
}

// portamentoTime returns the time of a portamento in milliseconds.
//
// Parameters:
//   - from: the first key.
//   - to: the last key.
func (c *channel) portamentoTime(from, to int) uint32 {
	high, low := int(c.controls[controlPortamentoTime]), int(c.controls[controlPortamentoLow])
	if c.synth.hasPortamentoLow {
		return uint32(high*128 + low)
	}
	const most = 480 * 1000
	x := interpolate(&concave, float64(high))
	time := min(int(float64(most/2*2.5*x*interpolate(&concave, 128*x))+float64(400*interpolate(&convex, float64(high)/4))), most)
	return uint32(float32(time*max(to-from, from-to))/36 + 0.5)
}

// addKey stores a key that goes down.
//
// Parameters:
//   - key: the key.
//   - velocity: the velocity.
//   - isOnly: forget the other keys.
func (c *channel) addKey(key, velocity int, isOnly bool) {
	if c.isLegato = len(c.held) > 0; c.isLegato {
		c.previousKey = c.held[len(c.held)-1].key
	}
	switch {
	case isOnly:
		c.held = c.held[:0]
	case len(c.held) == mostHeld:
		copy(c.held, c.held[1:])
		c.held = c.held[:mostHeld-1]
	}
	c.held = append(c.held, heldKey{key, velocity})
}

// removeKey removes a key that goes up. It returns true if it was the newest one.
//
// Parameters:
//   - index: the position in the list.
func (c *channel) removeKey(index int) (wasLast bool) {
	if wasLast = index == len(c.held)-1; wasLast {
		c.previousKey = c.held[index].key
	}
	c.held = append(c.held[:index], c.held[index+1:]...)
	c.isLegato = len(c.held) > 0
	return wasLast
}

// clearKeys forgets the keys.
func (c *channel) clearKeys() {
	if n := len(c.held); n > 0 {
		c.previousKey, c.held, c.isLegato = c.held[n-1].key, c.held[:0], false
	}
}

// forgetPrevious forgets the previous key if the next note does not use it for a portamento.
func (c *channel) forgetPrevious() {
	if !c.isLegato && !c.isOn(controlPortamento) {
		c.previousKey = noKey
	}
}

// legatoFrom returns the key from which a legato starts, or noKey. It also selects the first key of the portamento.
//
// Parameters:
//   - from: the previous key, or noKey.
func (c *channel) legatoFrom(from int) int {
	s := c.synth
	if key := int(c.controls[controlPortamentoKey]); key != noKey {
		c.controls[controlPortamentoKey], s.portamentoFrom = noKey, key
		if from == noKey {
			return key
		}
		return from
	}
	s.portamentoFrom = noKey
	if c.isOn(controlPortamento) {
		if s.portamentoFrom = from; from == noKey {
			s.portamentoFrom = c.previousKey
		}
	}
	if from == noKey && c.isMono() && c.isLegato {
		return c.previousKey
	}
	return from
}

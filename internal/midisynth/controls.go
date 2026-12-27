// Messages for the controllers of a channel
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

// Ported to Go from src/synth/fluid_synth.c in FluidSynth 2.6.4.

package midisynth

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
	"github.com/avsuite-go/ffmpeg/internal/soundfont"
)

// Control changes the value of a controller.
//
// Parameters:
//   - number: the channel.
//   - control: the number of the controller.
//   - value: the value.
func (s *Synth) Control(number, control, value int) {
	if c := s.channel(number); c != nil {
		s.control(c, control, value)
		return
	}
	// The message for a disabled channel is for all channels of the next group, if they play only one note at a time.
	first := (number + 1) % ChannelCount
	const mode = modeMono | modeOmniOff | modeBasic
	if c := s.channels[first]; c.mode&mode == mode {
		for _, member := range s.channels[first : first+c.groupSize] {
			s.control(member, control, value)
		}
	}
}

// control changes the value of a controller of one channel.
//
// Parameters:
//   - c: the channel.
//   - control: the number of the controller.
//   - value: the value.
func (s *Synth) control(c *channel, control, value int) {
	old := c.controls[control]
	c.controls[control] = uint8(value)
	switch control {
	case controlLocal:
	case controlOmniOff, controlOmniOn, controlPolyOff, controlPolyOn:
		s.changeMode(c, control, value)
	case controlLegato:
		if n := len(c.held); c.mode&modeMono == 0 && n > 0 && value < 64 {
			c.held = append(c.held[:0], c.held[n-1])
		}
	case controlPortamento:
		c.forgetPrevious()
	case controlSustain:
		if value < 64 {
			s.damp(c, voiceSustained)
		}
	case controlSostenuto:
		if value < 64 {
			s.damp(c, voiceSostenuto)
		} else if old < 64 {
			c.sostenutoNote = s.nextNote
		}
	case controlBankHigh:
		c.setBankHigh(value)
	case controlBankLow:
		c.setBankLow(value)
	case controlNotesOff:
		s.endNotes(c)
	case controlSoundsOff:
		s.stopSounds(c)
	case controlReset:
		s.resetControls(c)
	case controlDataHigh, controlDataLow:
		data := c.data()
		if c.isSpecificLast {
			s.setSpecific(c, control, data)
		} else if c.controls[controlParameterHigh] == 0 {
			s.setParameter(c, data)
		}
	case controlSpecificHigh, controlSpecificLow, controlParameterHigh, controlParameterLow:
		c.selectParameter(control, value)
	default:
		if control == controlPortamentoLow {
			s.hasPortamentoLow = true
		}
		s.modulate(c, soundfont.FromController|soundfont.Source(control))
	}
}

// resetControls sets the usual values of the controllers and changes the voices.
//
// Parameters:
//   - c: the channel.
func (s *Synth) resetControls(c *channel) {
	c.resetControls(true)
	s.damp(c, voiceSustained)
	s.damp(c, voiceSostenuto)
	s.eachVoice(c, func(v *voice) { v.modulate(0, true) })
}

// damp releases the voices that a pedal holds.
//
// Parameters:
//   - c: the channel.
//   - state: the state of the voices.
func (s *Synth) damp(c *channel, state int) {
	s.eachVoice(c, func(v *voice) {
		switch {
		case v.state != state:
		case state == voiceSostenuto && c.isOn(controlSustain):
			v.state = voiceSustained
		default:
			if v.key == c.sustainedKey {
				c.sustainedKey = noKey
			}
			v.release()
		}
	})
}

// changeMode changes the mode of a group of channels. Only the first channel of a group uses the message.
//
// Parameters:
//   - c: the channel.
//   - control: the number of the controller.
//   - value: the value.
func (s *Synth) changeMode(c *channel, control, value int) {
	if c.mode&modeBasic == 0 {
		return
	}
	m, monoValue := c.mode&modeMask, c.monoValue
	switch control {
	case controlPolyOff:
		m |= modeMono
		monoValue = value
	case controlPolyOn:
		m &^= modeMono
	case controlOmniOff:
		m |= modeOmniOff
	case controlOmniOn:
		m &^= modeOmniOff
	}
	requested := 0
	if m == modeMono|modeOmniOff {
		requested = monoValue
	}
	size, ok := s.newGroupSize(c.number, m, requested)
	if !ok {
		return
	}
	c.monoValue = monoValue
	for _, member := range s.channels[c.number : c.number+c.groupSize] {
		s.eachVoice(member, func(v *voice) {
			if !v.isKeyUp {
				v.release()
			}
		})
		member.mode, member.groupSize = 0, 0
	}
	s.setGroup(c.number, m, size)
}

// newGroupSize returns the number of channels for a new group. It returns false if the group is not possible.
//
// Parameters:
//   - first: the first channel.
//   - m: the mode.
//   - requested: the number of channels from the message. If it is 0, the group continues until the next group.
func (s *Synth) newGroupSize(first int, m mode, requested int) (size int, ok bool) {
	size = requested
	switch {
	case m == modeOmniOff:
		return 1, true
	case requested == 0:
		size = ChannelCount - first
	case first+requested > ChannelCount:
		return 0, false
	}
	for i := first + 1; i < first+size; i++ {
		if s.channels[i].mode&modeBasic != 0 {
			return i - first, requested == 0
		}
	}
	return size, true
}

// data is the value for a parameter.
type data struct{ high, low int }

// both returns the value with 14 bits.
func (d data) both() int { return d.high<<7 + d.low }

// data returns the value for a parameter from the controllers.
func (c *channel) data() data {
	return data{int(c.controls[controlDataHigh]), int(c.controls[controlDataLow])}
}

// These are the high parts of the numbers of specific parameters.
const (
	specificRoland    = 1
	specificSoundFont = 120
	specificAWE32     = 127
)

// selectParameter selects the parameter for the next data.
//
// Parameters:
//   - control: the number of the controller.
//   - value: the value.
func (c *channel) selectParameter(control, value int) {
	c.controls[controlDataHigh], c.controls[controlDataLow] = 0, 0
	c.isSpecificLast = control == controlSpecificHigh || control == controlSpecificLow
	switch {
	case control == controlSpecificHigh:
		c.controls[controlSpecificLow], c.specific = 0, 0
	case control != controlSpecificLow || c.controls[controlSpecificHigh] != specificSoundFont:
	case value < 100:
		c.specific += value
	case value <= 102:
		// The values 100, 101 and 102 add 100, 1000 and 10000.
		c.specific += [...]int{100, 1000, 10000}[value-100]
	}
}

// setSpecific changes a parameter that depends on the manufacturer.
//
// Parameters:
//   - c: the channel.
//   - control: the controller of the last message.
//   - d: the data.
func (s *Synth) setSpecific(c *channel, control int, d data) {
	low := int(c.controls[controlSpecificLow])
	switch c.controls[controlSpecificHigh] {
	case specificSoundFont:
		if low >= 100 || control == controlDataLow {
			return
		}
		if g := soundfont.Generator(c.specific); c.specific < int(soundfont.GeneratorCount) {
			value := min(max(d.both()-8192, -8192), 8192)
			s.setGenerator(c, g, float64(float32(float64(value)*g.Step())))
		}
		c.specific = 0
	case specificAWE32:
		if low < len(awe32Parameters) {
			s.setAWE32(c, &awe32Parameters[low], d)
		}
	case specificRoland:
		if s.banks == bankGS && low >= 8 && low <= 10 {
			s.Control(c.number, controlSound7+low-8, d.high)
		}
	}
}

// setGenerator adds a value to a generator for all notes of a channel.
//
// Parameters:
//   - c: the channel.
//   - g: the generator.
//   - value: the value.
func (s *Synth) setGenerator(c *channel, g soundfont.Generator, value float64) {
	c.parameters[g] = value
	s.eachVoice(c, func(v *voice) {
		v.parameters[g] = value
		v.update(g)
	})
}

// setParameter changes a parameter from the MIDI specification.
//
// Parameters:
//   - c: the channel.
//   - d: the data.
func (s *Synth) setParameter(c *channel, d data) {
	switch c.controls[controlParameterLow] {
	case 0:
		c.bendRange = float32(d.high) + float32(d.low)/100
		s.modulate(c, soundfont.SourcePitchWheelRange)
	case 1:
		s.setGenerator(c, soundfont.FineTune, float64(float32(d.both()-8192)*(100./8192)))
	case 2:
		s.setGenerator(c, soundfont.CoarseTune, float64(d.high-64))
	case 3:
		s.selectTuning(c, c.tuningBank, d.high, true)
	case 4:
		c.tuningBank = d.high
	case 5:
		if !c.isDrum {
			c.modulationRange = float32(float32(d.high)*100) + float32(float32(d.low)*100/128)
			s.modulate(c, soundfont.FromController|controlModulation)
		}
	}
}

// awe32Parameter is a parameter of the sound card AWE32.
type awe32Parameter struct {
	generator soundfont.Generator
	isNow     bool // The parameter also changes the notes that play.
	isLow     bool // The value is only in the low part of the data.
	least     int
	most      int
	convert   func(value float64) float64
}

// awe32Parameters contains the parameters in the sequence of their numbers.
var awe32Parameters = [...]awe32Parameter{
	{soundfont.ModLFODelay, false, false, 0, 5900, awe32Time(4)},
	{soundfont.ModLFOFrequency, true, true, 0, 127, awe32Frequency},
	{soundfont.VibratoLFODelay, false, false, 0, 5900, awe32Time(4)},
	{soundfont.VibratoLFOFrequency, true, true, 0, 127, awe32Frequency},
	{soundfont.ModEnvelopeDelay, false, false, 0, 5900, awe32Time(4)},
	{soundfont.ModEnvelopeAttack, false, false, 0, 5940, awe32Time(1)},
	{soundfont.ModEnvelopeHold, false, false, 0, 8191, awe32Time(1)},
	{soundfont.ModEnvelopeDecay, false, false, 0, 5940, awe32Time(4)},
	{soundfont.ModEnvelopeSustain, false, true, 0, 127, awe32Linear(0.75*10, 0)},
	{soundfont.ModEnvelopeRelease, false, false, 0, 5940, awe32Time(4)},
	{soundfont.VolumeEnvelopeDelay, false, false, 0, 5900, awe32Time(4)},
	{soundfont.VolumeEnvelopeAttack, false, false, 0, 5940, awe32Time(1)},
	{soundfont.VolumeEnvelopeHold, false, false, 0, 8191, awe32Time(1)},
	{soundfont.VolumeEnvelopeDecay, false, false, 0, 5940, awe32Time(4)},
	{soundfont.VolumeEnvelopeSustain, false, true, 0, 127, awe32Linear(0.75*10, 0)},
	{soundfont.VolumeEnvelopeRelease, false, false, 0, 5940, awe32Time(4)},
	{generator: soundfont.Pitch},
	{soundfont.ModLFOToPitch, true, false, -127, 127, awe32Linear(9.375, 0)},
	{soundfont.VibratoLFOToPitch, true, false, -127, 127, awe32Linear(9.375, 0)},
	{soundfont.ModEnvelopeToPitch, false, false, -127, 127, awe32Linear(9.375, 0)},
	{soundfont.ModLFOToVolume, true, true, 0, 127, awe32Linear(0.1875*10, 0)},
	{soundfont.FilterFrequency, true, true, 0, 127, awe32Linear(59, 4500)},
	{soundfont.FilterQ, true, true, 0, 127, awe32Linear(22./127*10, 0)},
	{soundfont.ModLFOToFilter, true, false, -64, 63, awe32Linear(56.25, 0)},
	{soundfont.ModEnvelopeToFilter, false, false, -127, 127, awe32Linear(56.25, 0)},
	{soundfont.ChorusSend, false, false, 0, 255, awe32Effect},
	{soundfont.ReverbSend, false, false, 0, 255, awe32Effect},
}

// awe32Time returns a function that converts a time to the unit of the SoundFont files.
//
// Parameters:
//   - step: the unit of the time in milliseconds.
func awe32Time(step float64) func(float64) float64 {
	return func(value float64) float64 { return secondsToCents(value * (step / 1000)) }
}

// awe32Linear returns a function that multiplies the value.
//
// Parameters:
//   - factor: the factor.
//   - offset: the function adds this value.
func awe32Linear(factor, offset float64) func(float64) float64 {
	return func(value float64) float64 { return float64(value*factor) + offset }
}

// awe32Frequency converts a frequency to cents.
//
// Parameters:
//   - value: the value from the message.
func awe32Frequency(value float64) float64 { return hertzToCents(value * 0.084) }

// awe32Effect converts the amount of the sound for an effect.
//
// Parameters:
//   - value: the value from the message.
func awe32Effect(value float64) float64 { return value / 256 * effectAmount }

// setAWE32 changes a parameter of the sound card AWE32. The value replaces the value in the file.
//
// Parameters:
//   - c: the channel.
//   - p: the parameter.
//   - d: the data.
func (s *Synth) setAWE32(c *channel, p *awe32Parameter, d data) {
	if p.generator == soundfont.Pitch {
		s.PitchBend(c.number, d.both())
		return
	}
	value := d.both() - 8192
	if p.isLow {
		value = d.low
	}
	result := p.convert(float64(min(max(value, p.least), p.most)))
	if c.overrides == nil {
		c.overrides = map[soundfont.Generator]float64{}
	}
	c.overrides[p.generator] = result
	if p.isNow {
		s.eachVoice(c, func(v *voice) {
			v.set(p.generator, result)
			v.update(p.generator)
		})
	}
}

// secondsToCents converts a time to the logarithmic unit of the SoundFont files.
//
// Parameters:
//   - time: the time in seconds.
func secondsToCents(time float64) float64 {
	if time <= 0 {
		return math.MinInt16
	}
	return 1200 / math.Ln2 * libm.Log(time)
}

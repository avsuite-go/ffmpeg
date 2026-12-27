// MIDI synthesizer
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

// Ported to Go from src/synth/fluid_synth.c, src/synth/fluid_synth_monopoly.c, src/sfloader/fluid_defsfont.c and
// src/rvoice/fluid_rvoice_mixer.cpp in FluidSynth 2.6.4.

// Package midisynth makes sound from MIDI messages and a SoundFont file. The results are the same as those of FluidSynth with its
// standard settings.
package midisynth

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/soundfont"
)

// Config contains the settings of a synthesizer.
type Config struct {
	Rate      int     // The sample rate.
	Polyphony int     // The maximum number of voices.
	Gain      float64 // The gain, from 0 to 10.
	Reverb    bool
	Chorus    bool
}

// mostBlocks is the maximum number of blocks that the synthesizer calculates at a time.
const mostBlocks = 128

// Synth is a synthesizer with 16 channels.
type Synth struct {
	font     *soundfont.Font
	channels [ChannelCount]*channel
	voices   []*voice
	banks    bankStyle
	gain     float64
	shortest uint32 // The minimum length of a note in samples.
	tunings  map[[2]int]*tuning

	time     uint32 // The time in samples.
	note     uint32 // The number of the current note.
	nextNote uint32

	portamentoFrom   int // The first key of the portamento for the current note, or noKey.
	hasPortamentoLow bool

	// skipped contains the zones that the next note does not use, because one of their voices plays the note already.
	skipped map[*soundfont.VoiceZone]bool

	players  []*player // The players that calculate samples.
	finished []*player
	reverb   *reverb // It can be nil.
	chorus   *chorus // It can be nil.

	outputs  [sendCount][mostBlocks]block
	position int // The position in outputs in samples.
	count    int // The number of samples in outputs.
}

// velocityToFilter is the modulator that FluidSynth ignores.
var velocityToFilter = soundfont.Modulator{
	Destination: soundfont.FilterFrequency, Source1: soundfont.SourceVelocity | soundfont.Negative,
	Source2: soundfont.SourceVelocity | soundfont.Switch, Amount: -2400,
}

// standardModulators are the modulators of all voices, if the file does not replace them.
var standardModulators = []soundfont.Modulator{
	{Destination: soundfont.Attenuation, Source1: soundfont.SourceVelocity | soundfont.Negative | soundfont.Concave,
		Amount: peakAttenuation},
	velocityToFilter,
	{Destination: soundfont.VibratoLFOToPitch, Source1: soundfont.SourceChannelPressure, Amount: 50},
	{Destination: soundfont.VibratoLFOToPitch, Source1: soundfont.FromController | controlModulation, Amount: 50},
	{Destination: soundfont.Attenuation,
		Source1: soundfont.FromController | controlVolume | soundfont.Negative | soundfont.Concave, Amount: peakAttenuation},
	{Destination: soundfont.Pan, Source1: soundfont.FromController | controlPan | soundfont.Bipolar, Amount: 500},
	{Destination: soundfont.Attenuation,
		Source1: soundfont.FromController | controlExpression | soundfont.Negative | soundfont.Concave, Amount: peakAttenuation},
	{Destination: soundfont.ReverbSend, Source1: soundfont.FromController | controlReverb, Amount: effectAmount},
	{Destination: soundfont.ChorusSend, Source1: soundfont.FromController | controlChorus, Amount: effectAmount},
	{Destination: soundfont.FineTune, Source1: soundfont.SourcePitchWheel | soundfont.Bipolar,
		Source2: soundfont.SourcePitchWheelRange, Amount: 12700},
	{Destination: soundfont.Balance, Source1: soundfont.FromController | controlBalance | soundfont.Bipolar | soundfont.Concave,
		Amount: peakAttenuation},
}

// effectAmount is the amount of the sound for the reverb and the chorus in units of 0.1 % at the largest value of the controller.
const effectAmount = 200

// New makes a synthesizer.
//
// Parameters:
//   - font: the sounds.
//   - config: the settings.
func New(font *soundfont.Font, config Config) *Synth {
	prepareTables()
	rate := float64(config.Rate)
	s := &Synth{
		font: font, gain: float64(float32(config.Gain)), shortest: uint32(10 * rate / 1000), tunings: map[[2]int]*tuning{},
		skipped: map[*soundfont.VoiceZone]bool{}, portamentoFrom: noKey,
	}
	if config.Reverb {
		s.reverb = newReverb(rate)
	}
	if config.Chorus {
		s.chorus = newChorus(rate)
	}
	table := newAngles(rate)
	for range config.Polyphony {
		s.voices = append(s.voices, newVoice(table, rate))
	}
	for i := range s.channels {
		s.channels[i] = &channel{synth: s, number: i}
		s.channels[i].reset()
	}
	s.resetTuning()
	s.setGroup(0, 0, ChannelCount)
	s.ResetPrograms()
	return s
}

// channel returns a channel, or nil if the channel does not use messages.
//
// Parameters:
//   - number: the number of the channel.
func (s *Synth) channel(number int) *channel {
	if c := s.channels[number]; c.mode&modeEnabled != 0 {
		return c
	}
	return nil
}

// eachVoice calls a function for each voice of a channel that plays.
//
// Parameters:
//   - c: the channel. If it is nil, the function uses all channels.
//   - do: the function.
func (s *Synth) eachVoice(c *channel, do func(v *voice)) {
	for _, v := range s.voices {
		if v.isPlaying() && (c == nil || v.number == c.number) {
			do(v)
		}
	}
}

// NoteOn starts a note. If the velocity is 0, it is the same as NoteOff.
//
// Parameters:
//   - number: the channel.
//   - key: the key.
//   - velocity: the velocity.
func (s *Synth) NoteOn(number, key, velocity int) {
	c := s.channel(number)
	switch {
	case c == nil:
	case velocity == 0:
		s.NoteOff(number, key)
	case c.preset == nil:
	case !c.isMono():
		c.addKey(key, velocity, true)
		s.releaseSame(c, key)
		s.startLegato(c, noKey, key, velocity)
	default:
		c.addKey(key, velocity, false)
		if c.isLegato {
			s.startLegato(c, c.previousKey, key, velocity)
			return
		}
		s.releaseSame(c, c.sustainedKey)
		c.legatoFrom(noKey)
		s.startNote(c, key, velocity)
	}
}

// NoteOff ends a note.
//
// Parameters:
//   - number: the channel.
//   - key: the key.
func (s *Synth) NoteOff(number, key int) {
	c := s.channel(number)
	if c == nil {
		return
	}
	defer c.forgetPrevious()
	if !c.isMono() {
		if n := len(c.held); n > 0 && c.held[n-1].key == key {
			c.clearKeys()
		}
		s.endNote(c, key, false)
		return
	}
	for i, held := range c.held {
		if held.key != key {
			continue
		}
		wasLast := c.removeKey(i)
		switch {
		case !c.isLegato || c.preset == nil:
			s.endNote(c, key, true)
		case wasLast:
			// The previous key is still down. Thus its note plays again.
			previous := c.held[len(c.held)-1]
			s.startLegato(c, key, previous.key, previous.velocity)
		}
		return
	}
	s.endNote(c, key, false)
}

// endNote releases the voices of a key.
//
// Parameters:
//   - c: the channel.
//   - key: the key.
//   - isMono: the channel has only one voice. Then it remembers the key that a pedal holds.
func (s *Synth) endNote(c *channel, key int, isMono bool) {
	if isMono {
		c.sustainedKey = noKey
	}
	s.eachVoice(c, func(v *voice) {
		if !v.isHeld() || v.key != key {
			return
		}
		v.keyUp()
		if isMono && v.state != voiceOn {
			c.sustainedKey = key
		}
	})
}

// releaseSame gives the number to the next note and releases the voices with the same key.
//
// Parameters:
//   - c: the channel.
//   - key: the key, or noKey.
func (s *Synth) releaseSame(c *channel, key int) {
	s.note = s.nextNote
	s.nextNote++
	s.eachVoice(c, func(v *voice) {
		if v.key != key {
			return
		}
		if v.state == voiceSostenuto && !v.isKeyUp {
			s.note = v.id // The pedal must also hold the next note.
		}
		v.keyUp()
	})
}

// startLegato starts a note. The voices of the previous key continue with the new note if their zone contains it.
//
// Parameters:
//   - c: the channel.
//   - from: the previous key, or noKey.
//   - key: the key.
//   - velocity: the velocity.
func (s *Synth) startLegato(c *channel, from, key, velocity int) {
	if from = c.legatoFrom(from); from != noKey {
		s.eachVoice(c, func(v *voice) {
			switch {
			case !v.isHeld() || v.key != from:
			case s.uses(v.zone, key, velocity):
				v.changeKey(key, velocity)
				if s.portamentoFrom != noKey {
					v.startPortamento(s.portamentoFrom, key)
				}
				s.skipped[v.zone] = true
			default:
				v.release()
			}
		})
	}
	s.startNote(c, key, velocity)
}

// uses tells if a note uses a zone.
//
// Parameters:
//   - zone: the zone.
//   - key: the key.
//   - velocity: the velocity.
func (s *Synth) uses(zone *soundfont.VoiceZone, key, velocity int) bool {
	if s.skipped[zone] {
		delete(s.skipped, zone)
		return false
	}
	return zone.Range.Contains(key, velocity)
}

// startNote starts the voices for a note.
//
// Parameters:
//   - c: the channel.
//   - key: the key.
//   - velocity: the velocity.
func (s *Synth) startNote(c *channel, key, velocity int) {
	tuned := key
	if !c.isDrum {
		tuned = int(c.keyPitch(key)/100 + 0.5)
	}
	for _, zone := range c.preset.Zones {
		if !zone.Range.Contains(tuned, velocity) {
			continue
		}
		for _, part := range zone.Voices {
			if !s.uses(part, tuned, velocity) {
				continue
			}
			v := s.freeVoice()
			if v == nil {
				return
			}
			v.prepare(part, c, key, velocity)
			modulators := s.font.Defaults
			if modulators == nil {
				modulators = standardModulators
			}
			v.modulators = append(v.modulators, modulators[:min(len(modulators), soundfont.MaxModulators)]...)
			v.loadZones(c.preset, zone)
			s.start(v)
		}
	}
}

// freeVoice returns a voice that is available. If there is none, it stops the voice with the smallest importance. The result is nil
// if no voice can stop.
func (s *Synth) freeVoice() (result *voice) {
	least := float32(unstoppable - 1)
	for _, v := range s.voices {
		if !v.isPlaying() && !v.player.isLocked {
			return v
		}
		if importance := v.importance(s.time); importance < least {
			result, least = v, importance
		}
	}
	if result != nil {
		result.player.stop()
	}
	return result
}

// start starts a voice. The voices of the same exclusive class stop.
//
// Parameters:
//   - v: the voice.
func (s *Synth) start(v *voice) {
	if class := math.Trunc(v.value(soundfont.ExclusiveClass)); class != 0 {
		s.eachVoice(v.channel, func(other *voice) {
			if other.id != v.id && other.value(soundfont.ExclusiveClass) == class {
				other.cut()
			}
		})
	}
	v.begin()
	v.player.isLocked = true
	if len(s.players) < len(s.voices) {
		s.players = append(s.players, v.player)
		return
	}
	// Each voice has two players. Thus the list can be full.
	for i, p := range s.players {
		if p.volume.stage == stageFinished {
			s.finished = append(s.finished, p)
			s.players[i] = v.player
			return
		}
	}
}

// KeyPressure changes the pressure of a key.
//
// Parameters:
//   - number: the channel.
//   - key: the key.
//   - pressure: the pressure.
func (s *Synth) KeyPressure(number, key, pressure int) {
	if c := s.channel(number); c != nil {
		c.keyPressure[key] = uint8(pressure)
		s.eachVoice(c, func(v *voice) {
			if v.key == key {
				v.modulate(soundfont.SourceKeyPressure, false)
			}
		})
	}
}

// ChannelPressure changes the pressure of all keys.
//
// Parameters:
//   - number: the channel.
//   - pressure: the pressure.
func (s *Synth) ChannelPressure(number, pressure int) {
	if c := s.channel(number); c != nil {
		c.pressure = uint8(pressure)
		s.modulate(c, soundfont.SourceChannelPressure)
	}
}

// PitchBend changes the position of the wheel for the pitch.
//
// Parameters:
//   - number: the channel.
//   - position: the position from 0 to 16383.
func (s *Synth) PitchBend(number, position int) {
	if c := s.channel(number); c != nil {
		c.bend = position
		s.modulate(c, soundfont.SourcePitchWheel)
	}
}

// modulate changes the voices of a channel after a change of a source.
//
// Parameters:
//   - c: the channel.
//   - source: the source.
func (s *Synth) modulate(c *channel, source soundfont.Source) {
	s.eachVoice(c, func(v *voice) { v.modulate(source, false) })
}

// Program selects the preset of a channel.
//
// Parameters:
//   - number: the channel.
//   - program: the number of the program.
func (s *Synth) Program(number, program int) {
	if c := s.channel(number); c != nil {
		c.setProgram(program)
	}
}

// ResetPrograms selects the presets of all channels again.
func (s *Synth) ResetPrograms() {
	for i, c := range s.channels {
		s.Program(i, c.program)
	}
}

// Reset stops the sounds and sets the state at the start.
func (s *Synth) Reset() {
	s.stopSounds(nil)
	for _, c := range s.channels {
		c.reset()
	}
	s.resetTuning()
	s.setGroup(0, 0, ChannelCount)
	if s.reverb != nil {
		s.reverb.reset()
	}
	if s.chorus != nil {
		s.chorus.reset()
	}
	s.hasPortamentoLow = false
}

// clearKeys forgets the keys that are down.
//
// Parameters:
//   - c: the channel. If it is nil, the function uses all channels.
func (s *Synth) clearKeys(c *channel) {
	if c != nil {
		c.clearKeys()
		return
	}
	for _, c := range s.channels {
		c.clearKeys()
	}
}

// stopSounds stops the voices immediately.
//
// Parameters:
//   - c: the channel. If it is nil, the function uses all channels.
func (s *Synth) stopSounds(c *channel) {
	s.eachVoice(c, func(v *voice) { v.player.stop() })
	s.clearKeys(c)
}

// endNotes releases all keys.
//
// Parameters:
//   - c: the channel.
func (s *Synth) endNotes(c *channel) {
	s.eachVoice(c, (*voice).keyUp)
	s.clearKeys(c)
}

// setGroup makes a group of channels that have the same mode.
//
// Parameters:
//   - first: the first channel.
//   - m: the mode.
//   - size: the number of channels.
func (s *Synth) setGroup(first int, m mode, size int) {
	for _, c := range s.channels[first : first+size] {
		s.endNotes(c)
		c.mode, c.groupSize = m|modeEnabled, 0
	}
	s.channels[first].mode |= modeBasic
	s.channels[first].groupSize = size
}

// resetTuning gives the usual tuning to all channels.
func (s *Synth) resetTuning() {
	t := newTuning()
	s.tunings[[2]int{}] = t
	for _, c := range s.channels {
		c.tuning = t
	}
}

// setTuning replaces a tuning, also in the channels that use it.
//
// Parameters:
//   - bank: the number of the bank.
//   - program: the number of the program.
//   - t: the tuning.
//   - now: change the voices that play.
func (s *Synth) setTuning(bank, program int, t *tuning, now bool) {
	id := [2]int{bank, program}
	old := s.tunings[id]
	s.tunings[id] = t
	for _, c := range s.channels {
		if old != nil && c.tuning == old {
			s.useTuning(c, t, now)
		}
	}
}

// useTuning changes the tuning of a channel.
//
// Parameters:
//   - c: the channel.
//   - t: the tuning.
//   - now: change the voices that play.
func (s *Synth) useTuning(c *channel, t *tuning, now bool) {
	c.tuning = t
	if !now {
		return
	}
	s.eachVoice(c, func(v *voice) {
		if v.isHeld() {
			v.updatePitch()
			v.update(soundfont.Pitch)
		}
	})
}

// selectTuning gives a tuning with a number to a channel. If it does not exist, the function makes the usual tuning.
//
// Parameters:
//   - c: the channel.
//   - bank: the number of the bank.
//   - program: the number of the program.
//   - now: change the voices that play.
func (s *Synth) selectTuning(c *channel, bank, program int, now bool) {
	id := [2]int{bank, program}
	if s.tunings[id] == nil {
		s.tunings[id] = newTuning()
	}
	s.useTuning(c, s.tunings[id], now)
}

// Render calculates samples.
//
// Parameters:
//   - out: the buffer for the samples. Each sample for the left side is before the sample for the right side.
func (s *Synth) Render(out []float32) {
	for len(out) > 1 {
		if s.position >= s.count {
			s.renderBlocks(min((len(out)/2+blockSize-1)/blockSize, mostBlocks))
			s.position = 0
		}
		count := min(s.count-s.position, len(out)/2)
		for i := range count {
			at := s.position + i
			out[2*i] = float32(s.outputs[sendLeft][at/blockSize][at%blockSize])
			out[2*i+1] = float32(s.outputs[sendRight][at/blockSize][at%blockSize])
		}
		s.position += count
		out = out[2*count:]
	}
}

// renderBlocks calculates the next blocks of the outputs.
//
// Parameters:
//   - count: the number of blocks.
func (s *Synth) renderBlocks(count int) {
	s.time += uint32(count * blockSize)
	s.count = count * blockSize
	for i := range s.outputs {
		clear(s.outputs[i][:count])
	}
	for _, p := range s.players {
		if !s.renderPlayer(p, count) {
			s.finished = append(s.finished, p)
		}
	}
	for _, p := range s.finished {
		for i, other := range s.players {
			if other == p {
				last := len(s.players) - 1
				s.players[i], s.players = s.players[last], s.players[:last]
				break
			}
		}
		p.owner.playerFinished(p)
	}
	s.finished = s.finished[:0]
	left, right := &s.outputs[sendLeft], &s.outputs[sendRight]
	if s.reverb != nil {
		for i := range count {
			s.reverb.process(&s.outputs[sendReverb][i], &left[i], &right[i])
		}
	}
	if s.chorus != nil {
		for i := range count {
			s.chorus.process(&s.outputs[sendChorus][i], &left[i], &right[i])
		}
	}
}

// renderPlayer adds the samples of a player to the outputs. It returns false at the end of the sound.
//
// Parameters:
//   - p: the player.
//   - count: the number of blocks.
func (s *Synth) renderPlayer(p *player, count int) bool {
	var samples block
	for i := range count {
		n, result := p.render(&samples)
		switch result {
		case finished:
			return false
		case silent:
			continue
		}
		for send := range s.outputs {
			if send == sendReverb && s.reverb == nil || send == sendChorus && s.chorus == nil {
				continue
			}
			mix(&s.outputs[send][i], &samples, n, p.current[send], p.target[send])
			p.current[send] = p.target[send]
		}
		if n < blockSize {
			return false
		}
	}
	return true
}

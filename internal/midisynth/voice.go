// Voices of the synthesizer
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

// Ported to Go from src/synth/fluid_voice.c, src/synth/fluid_mod.c and src/sfloader/fluid_defsfont.c in FluidSynth 2.6.4.

package midisynth

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/soundfont"
)

// These are the states of a voice.
const (
	voiceFree = iota
	voiceOn
	voiceSustained // The key is up, but the sustain pedal is down.
	voiceSostenuto // The key is up, but the sostenuto pedal holds this note.
)

// noChannel is the channel of a voice that does not play.
const noChannel = -1

// voice plays one sample of a note. A note can have many voices.
type voice struct {
	channel   *channel
	number    int // The number of the channel, or noChannel.
	state     int
	key       int
	velocity  int
	isKeyUp   bool
	id        uint32 // All voices of a note have the same number.
	start     uint32 // The time of the start in samples.
	rate      float64
	gain      float64
	zone      *soundfont.VoiceZone
	sample    *soundfont.Sample
	player    *player
	spare     *player // It can continue with the end of the previous note.
	rootPitch float64 // Cents.
	cost      float64 // The attenuation, which has an effect on the selection of the voice that stops first.

	// The value of a generator is the sum of the value from the file, the changes from the modulators and the changes from the
	// parameter messages of the channel.

	values, changes, parameters [soundfont.GeneratorCount]float64

	modulators []soundfont.Modulator
}

// newVoice makes a voice.
//
// Parameters:
//   - table: the angles for the filters.
//   - rate: the sample rate.
func newVoice(table *angles, rate float64) *voice {
	v := &voice{number: noChannel, rate: rate, player: &player{}, spare: &player{}}
	v.modulators = make([]soundfont.Modulator, 0, soundfont.MaxModulators)
	v.player.prepare(v, table, rate)
	v.spare.prepare(v, table, rate)
	return v
}

// isPlaying tells if the voice makes a sound.
func (v *voice) isPlaying() bool { return v.state != voiceFree }

// isHeld tells if the key of the voice is down.
func (v *voice) isHeld() bool { return v.state == voiceOn && !v.isKeyUp }

// prepare gets the voice ready for a new note.
//
// Parameters:
//   - zone: the zone with the sample.
//   - c: the channel.
//   - key: the key.
//   - velocity: the velocity.
func (v *voice) prepare(zone *soundfont.VoiceZone, c *channel, key, velocity int) {
	if v.player.isLocked {
		v.player, v.spare = v.spare, v.player
	}
	v.zone, v.sample, v.channel, v.number, v.key, v.velocity = zone, zone.Sample, c, c.number, key, velocity
	v.id, v.start, v.isKeyUp, v.modulators = c.synth.note, c.synth.time, false, v.modulators[:0]
	v.player.reset(v.sample)
	v.changes, v.parameters = [soundfont.GeneratorCount]float64{}, c.parameters
	for g := range v.values {
		v.values[g] = soundfont.Generator(g).Default()
	}
	v.player.loop = soundfont.LoopNever
	v.gain = max(c.synth.gain, float64(float32(0.0000001)))
	v.player.setGain(v.gain)
}

// set changes the value from the file.
//
// Parameters:
//   - g: the generator.
//   - value: the value. The original has a limited precision.
func (v *voice) set(g soundfont.Generator, value float64) {
	v.values[g] = float64(float32(value))
	if g == soundfont.SampleModes {
		v.player.loop, v.player.mustCheck = int(value), true
	}
}

// loadZones sets the generators and the modulators from the file.
//
// Parameters:
//   - preset: the preset.
//   - zone: the zone of the preset.
func (v *voice) loadZones(preset *soundfont.Preset, zone *soundfont.PresetZone) {
	find := func(g soundfont.Generator, first, second *soundfont.Zone) (float64, bool) {
		value, ok := first.Get(g)
		if !ok && second != nil {
			value, ok = second.Get(g)
		}
		return value, ok
	}
	for g := range soundfont.GeneratorCount {
		if value, ok := find(g, v.zone.Zone, zone.Global); ok {
			v.set(g, value)
		}
		if value, ok := find(g, &zone.Zone, preset.Global); ok {
			v.values[g] += float64(float32(value))
		}
		if value, ok := v.channel.overrides[g]; ok {
			v.set(g, value)
		}
	}
	v.addModulators(zone.Global, v.zone.Zone, false)
	v.addModulators(preset.Global, &zone.Zone, true)
}

// addModulators adds the modulators of a zone.
//
// Parameters:
//   - global: the zone with the values for all zones. The function uses its modulators that the zone does not have. It can be nil.
//   - zone: the zone.
//   - add: add the amount to a modulator with the same sources and destination. If it is false, the function replaces the amount.
func (v *voice) addModulators(global, zone *soundfont.Zone, add bool) {
	list := make([]*soundfont.Modulator, 0, soundfont.MaxModulators)
	contains := func(list []*soundfont.Modulator, m *soundfont.Modulator) bool {
		for _, other := range list {
			if m.Same(other) {
				return true
			}
		}
		return false
	}
	for i := range zone.Modulators {
		list = append(list, &zone.Modulators[i])
	}
	if global != nil {
		local := list
		for i := range global.Modulators {
			if m := &global.Modulators[i]; len(list) < soundfont.MaxModulators && !contains(local, m) {
				list = append(list, m)
			}
		}
	}
	existing := v.modulators
next:
	for _, m := range list {
		if add && m.Amount == 0 {
			continue
		}
		for i := range existing {
			if existing[i].Same(m) {
				if add {
					existing[i].Amount += m.Amount
				} else {
					existing[i].Amount = m.Amount
				}
				continue next
			}
		}
		if len(v.modulators) < soundfont.MaxModulators {
			v.modulators = append(v.modulators, *m)
		}
	}
}

// startGenerators contains the generators that have an effect on the player at the start of a note.
var startGenerators = [...]soundfont.Generator{
	soundfont.StartOffset, soundfont.EndOffset, soundfont.LoopStartOffset, soundfont.LoopEndOffset, soundfont.ModLFOToPitch,
	soundfont.VibratoLFOToPitch, soundfont.ModEnvelopeToPitch, soundfont.FilterFrequency, soundfont.FilterQ,
	soundfont.ModLFOToFilter, soundfont.ModEnvelopeToFilter, soundfont.ModLFOToVolume, soundfont.ChorusSend, soundfont.ReverbSend,
	soundfont.Pan, soundfont.ModLFODelay, soundfont.ModLFOFrequency, soundfont.VibratoLFODelay, soundfont.VibratoLFOFrequency,
	soundfont.ModEnvelopeDelay, soundfont.ModEnvelopeAttack, soundfont.ModEnvelopeHold, soundfont.ModEnvelopeDecay,
	soundfont.ModEnvelopeRelease, soundfont.VolumeEnvelopeDelay, soundfont.VolumeEnvelopeAttack, soundfont.VolumeEnvelopeHold,
	soundfont.VolumeEnvelopeDecay, soundfont.VolumeEnvelopeRelease, soundfont.Attenuation, soundfont.OverrideRootKey,
	soundfont.Pitch,
}

// begin starts the sound.
func (v *voice) begin() {
	for i := range v.modulators {
		m := &v.modulators[i]
		v.changes[m.Destination] += v.modulation(m)
	}
	for _, g := range startGenerators {
		v.update(g)
	}
	if from := v.channel.synth.portamentoFrom; from != noKey {
		v.startPortamento(from, v.actualKey())
	}
	v.player.leastAttenuation = v.leastAttenuation()
	v.state = voiceOn
}

// value returns the value of a generator.
//
// Parameters:
//   - g: the generator.
func (v *voice) value(g soundfont.Generator) float64 {
	return v.values[g] + v.changes[g] + v.parameters[g]
}

// actualKey returns the key, or the key that the file gives for all keys.
func (v *voice) actualKey() int {
	if key := v.value(soundfont.KeyNumber); key >= 0 {
		return int(min(key, 127))
	}
	return v.key
}

// actualVelocity returns the velocity, or the velocity that the file gives for all velocities.
func (v *voice) actualVelocity() int {
	if velocity := v.value(soundfont.Velocity); velocity > 0 {
		return int(velocity)
	}
	return v.velocity
}

// pitch returns the pitch of a key in cents.
//
// Parameters:
//   - key: the key.
func (v *voice) pitch(key int) float64 {
	tuning := v.channel.tuning
	root := tuning[int(min(max(v.rootPitch*float64(float32(0.01)), 0), 127)+0.5)]
	return float64(v.values[soundfont.ScaleTuning]/100*(tuning[min(max(key, 0), 127)]-root)) + root
}

// updatePitch calculates the pitch of the key again.
func (v *voice) updatePitch() { v.values[soundfont.Pitch] = v.pitch(v.actualKey()) }

// startPortamento starts a slow change of the pitch.
//
// Parameters:
//   - from: the first key.
//   - to: the last key.
func (v *voice) startPortamento(from, to int) {
	milliseconds := float64(v.channel.portamentoTime(from, to))
	blocks := uint32(float64(v.rate*float64(float32(0.001))*milliseconds/blockSize) + 0.5)
	v.player.startPortamento(blocks, v.pitch(from)-v.pitch(to))
}

// modulation returns the change that a modulator causes.
//
// Parameters:
//   - m: the modulator.
func (v *voice) modulation(m *soundfont.Modulator) float64 {
	// FluidSynth has this modulator only to let files replace it.
	if m.Same(&velocityToFilter) {
		return 0
	}
	first := v.sourceValue(m.Source1)
	const vibrato = soundfont.FromController | controlModulation
	if (m.Destination == soundfont.VibratoLFOToPitch || m.Destination == soundfont.ModLFOToPitch) &&
		m.Source1&(soundfont.FromController|127) == vibrato {
		first *= float64(v.channel.modulationRange / 50)
	}
	result := m.Amount * first * v.sourceValue(m.Source2)
	if m.Absolute {
		return math.Abs(result)
	}
	return result
}

// sourceValue returns the value of a source with its curve.
//
// Parameters:
//   - s: the source.
func (v *voice) sourceValue(s soundfont.Source) float64 {
	c, span, n := v.channel, 128., s.Number()
	var value float64
	switch {
	case n == soundfont.SourceNone:
		return 1
	case s.Is(soundfont.FromController):
		value = float64(c.controls[n])
		if n == controlPortamentoKey && value == noKey {
			value = 0
		}
	case n == soundfont.SourceVelocity:
		value = float64(v.actualVelocity())
	case n == soundfont.SourceKey:
		value = float64(v.actualKey())
	case n == soundfont.SourceKeyPressure:
		value = float64(c.keyPressure[min(v.key, 127)])
	case n == soundfont.SourceChannelPressure:
		value = float64(c.pressure)
	case n == soundfont.SourcePitchWheel:
		value, span = float64(c.bend), 1<<14
	case n == soundfont.SourcePitchWheelRange:
		value = float64(c.bendRange)
	}
	return applyCurve(s, value, span)
}

// applyCurve changes the value of a source to the range from 0 to 1 or from -1 to 1.
//
// Parameters:
//   - s: the source.
//   - value: its value.
//   - span: the first number after the largest value.
func applyCurve(s soundfont.Source, value, span float64) float64 {
	largest := (span - 1) / span
	x := value / span
	if s.Is(soundfont.Negative) {
		x = 1 - 1/span - x
	}
	threshold, off, sign := 0.5, 0., 1.
	if s.Is(soundfont.Bipolar) {
		// The largest value stays the same. Thus the result is not more than 1.
		if x != largest {
			x = -1 + float64(2*x)
		}
		threshold, off = 0, -1
		if x < 0 {
			sign = -1
		}
	}
	curve := &convex
	switch s.Curve() {
	case soundfont.Switch:
		if x >= threshold {
			return 1
		}
		return off
	case soundfont.Concave:
		curve = &concave
	case soundfont.Convex:
	default:
		return x
	}
	x = interpolate(curve, curveSize*x*sign)
	if sign < 0 {
		return -x
	}
	return min(x, largest)
}

// modulate calculates the generators again that depend on a source.
//
// Parameters:
//   - source: the number of the source, and FromController for a controller.
//   - all: use all sources.
func (v *voice) modulate(source soundfont.Source, all bool) {
	const mask = soundfont.FromController | 127
	done := uint64(0)
	for i := range v.modulators {
		m := &v.modulators[i]
		g := m.Destination
		if done>>g&1 != 0 || !all && m.Source1&mask != source && m.Source2&mask != source {
			continue
		}
		sum := 0.
		for k := range v.modulators {
			if other := &v.modulators[k]; other.Destination == g {
				sum += v.modulation(other)
			}
		}
		v.changes[g] = sum
		v.update(g)
		done |= 1 << g
	}
}

// leastAttenuation returns the smallest attenuation that the controllers can cause during the note.
func (v *voice) leastAttenuation() float64 {
	const mask = soundfont.FromController | 127
	canChange := func(s soundfont.Source) bool {
		return s.Is(soundfont.FromController) || s&mask == soundfont.SourceChannelPressure || s&mask == soundfont.SourceKeyPressure ||
			s&mask == soundfont.SourcePitchWheel
	}
	reduction := 0.
	for i := range v.modulators {
		m := &v.modulators[i]
		if m.Destination != soundfont.Attenuation || !canChange(m.Source1) && !canChange(m.Source2) {
			continue
		}
		least := 0.
		if (m.Source1 | m.Source2).Is(soundfont.Bipolar) || m.Amount < 0 {
			least = -math.Abs(m.Amount)
		}
		if now := v.modulation(m); now > least {
			reduction += now - least
		}
	}
	return max(v.cost-reduction, 0)
}

// amplitude returns the gain of an output for samples with 24 bits.
//
// Parameters:
//   - gain: the gain without the gain of the synthesizer.
func (v *voice) amplitude(gain float64) float64 { return gain * v.gain / fullScale }

// holdBlocks returns the length of the hold stage or the decay stage of an envelope in blocks. The length depends on the key.
//
// Parameters:
//   - time: the generator with the time.
//   - keyToTime: the generator with the change for each key.
//   - most: the maximum of the time in timecents.
func (v *voice) holdBlocks(time, keyToTime soundfont.Generator, most float64) uint32 {
	keys := 60 - v.channel.keyPitch(v.actualKey())/100
	length := v.value(time) + float64(v.value(keyToTime)*keys)
	if time == soundfont.VolumeEnvelopeDecay || time == soundfont.ModEnvelopeDecay {
		length = max(length, -12000) // The decay stage always has a length.
	}
	return uint32(float64(v.rate*seconds(length, most)/blockSize) + 0.5)
}

// blocks returns the number of blocks for a time.
//
// Parameters:
//   - time: the time in timecents.
//   - least: the minimum of the time.
//   - most: the maximum of the time.
func (v *voice) blocks(time, least, most float64) uint32 {
	return uint32(v.rate * seconds(max(time, least), most) / blockSize)
}

// update changes the player after a change of a generator.
//
// Parameters:
//   - g: the generator.
func (v *voice) update(g soundfont.Generator) {
	const shortest, longDelay, longest, octaves = -12000, 5000, 8000, 12000 // Timecents and cents.
	p, x := v.player, v.value(g)
	position := func(start uint32, fine, coarse soundfont.Generator) int {
		p.mustCheck = true
		return int(start) + int(v.value(fine)) + 32768*int(v.value(coarse))
	}
	switch g {
	case soundfont.StartOffset, soundfont.StartCoarseOffset:
		p.start = position(v.sample.Start, soundfont.StartOffset, soundfont.StartCoarseOffset)
	case soundfont.EndOffset, soundfont.EndCoarseOffset:
		p.end = position(v.sample.End, soundfont.EndOffset, soundfont.EndCoarseOffset)
	case soundfont.LoopStartOffset, soundfont.LoopStartCoarseOffset:
		p.loopStart = position(v.sample.LoopStart, soundfont.LoopStartOffset, soundfont.LoopStartCoarseOffset)
	case soundfont.LoopEndOffset, soundfont.LoopEndCoarseOffset:
		p.loopEnd = position(v.sample.LoopEnd, soundfont.LoopEndOffset, soundfont.LoopEndCoarseOffset)

	case soundfont.Pan, soundfont.Balance:
		pan, balance := v.value(soundfont.Pan), v.value(soundfont.Balance)
		p.target[sendLeft] = v.amplitude(panGain(-pan) * balanceGain(-balance))
		p.target[sendRight] = v.amplitude(panGain(pan) * balanceGain(balance))
	case soundfont.ReverbSend:
		p.target[sendReverb] = v.amplitude(limit(x / 1000))
	case soundfont.ChorusSend:
		p.target[sendChorus] = v.amplitude(limit(x / 1000))
	case soundfont.Attenuation:
		v.cost = min(max(x, 0), attenuationSize-1)
		p.setAttenuation(v.cost)

	case soundfont.Pitch, soundfont.CoarseTune, soundfont.FineTune:
		p.pitch = v.value(soundfont.Pitch) + float64(100*v.value(soundfont.CoarseTune)) + v.value(soundfont.FineTune)
	case soundfont.OverrideRootKey:
		v.rootPitch = float64(v.sample.Pitch) * 100
		if key := v.values[g]; key > -1 {
			v.rootPitch = key * 100
		}
		p.rootFrequency = centsToHertz(v.rootPitch-float64(v.sample.Correction)) * (v.rate / float64(v.sample.Rate))
		v.updatePitch()

	case soundfont.FilterFrequency:
		p.filter.target = min(max(x, lowestFilter), highestFilter)
	case soundfont.FilterQ:
		p.filter.setQ(min(max(x, 0), peakAttenuation))

	case soundfont.ModLFOToPitch:
		p.tremoloToPitch = min(max(x, -octaves), octaves)
	case soundfont.ModLFOToFilter:
		p.tremoloToCutoff = min(max(x, -octaves), octaves)
	case soundfont.ModLFOToVolume:
		p.tremoloToVolume = min(max(x, -peakAttenuation), peakAttenuation)
	case soundfont.VibratoLFOToPitch:
		p.vibratoToPitch = min(max(x, -octaves), octaves)
	case soundfont.ModEnvelopeToPitch:
		p.modifierToPitch = min(max(x, -octaves), octaves)
	case soundfont.ModEnvelopeToFilter:
		p.modifierToCutoff = min(max(x, -octaves), octaves)

	case soundfont.ModLFODelay:
		p.tremolo.delay = uint32(v.rate * seconds(max(x, shortest), longDelay))
	case soundfont.VibratoLFODelay:
		p.vibrato.delay = uint32(v.rate * seconds(max(x, shortest), longDelay))
	case soundfont.ModLFOFrequency:
		p.tremolo.setStep(v.oscillatorStep(x))
	case soundfont.VibratoLFOFrequency:
		p.vibrato.setStep(v.oscillatorStep(x))

	case soundfont.VolumeEnvelopeDelay:
		p.volume.stages[stageDelay] = stage{v.blocks(x, shortest, longDelay), 0, 0, -1, 1}
	case soundfont.VolumeEnvelopeAttack:
		p.volume.stages[stageAttack] = attackStage(1 + v.blocks(x, shortest, longest))
	case soundfont.VolumeEnvelopeHold, soundfont.KeyToVolumeEnvelopeHold:
		p.volume.stages[stageHold] = stage{
			v.holdBlocks(soundfont.VolumeEnvelopeHold, soundfont.KeyToVolumeEnvelopeHold, longDelay), 1, 0, -1, 2}
	case soundfont.VolumeEnvelopeDecay, soundfont.VolumeEnvelopeSustain, soundfont.KeyToVolumeEnvelopeDecay:
		p.volume.stages[stageDecay] = decayStage(
			v.holdBlocks(soundfont.VolumeEnvelopeDecay, soundfont.KeyToVolumeEnvelopeDecay, longest),
			v.value(soundfont.VolumeEnvelopeSustain))
	case soundfont.VolumeEnvelopeRelease:
		const click = -7200 // A shorter time makes a noise.
		p.volume.stages[stageRelease] = releaseStage(1+v.blocks(x, click, longest), 1)

	case soundfont.ModEnvelopeDelay:
		p.modifier.stages[stageDelay] = stage{v.blocks(x, shortest, longDelay), 0, 0, -1, 1}
	case soundfont.ModEnvelopeAttack:
		p.modifier.stages[stageAttack] = attackStage(1 + v.blocks(x, shortest, longest))
	case soundfont.ModEnvelopeHold, soundfont.KeyToModEnvelopeHold:
		p.modifier.stages[stageHold] = stage{
			v.holdBlocks(soundfont.ModEnvelopeHold, soundfont.KeyToModEnvelopeHold, longDelay), 1, 0, -1, 2}
	case soundfont.ModEnvelopeDecay, soundfont.ModEnvelopeSustain, soundfont.KeyToModEnvelopeDecay:
		p.modifier.stages[stageDecay] = decayStage(
			v.holdBlocks(soundfont.ModEnvelopeDecay, soundfont.KeyToModEnvelopeDecay, longest),
			v.value(soundfont.ModEnvelopeSustain))
	case soundfont.ModEnvelopeRelease:
		p.modifier.stages[stageRelease] = releaseStage(1+v.blocks(x, shortest, longest), 2)
	}
}

// oscillatorStep returns the change of an oscillator for each block.
//
// Parameters:
//   - frequency: the frequency in absolute cents.
func (v *voice) oscillatorStep(frequency float64) float64 {
	return 4 * blockSize * centsToHertz(min(max(frequency, -16000), 4500)) / v.rate
}

// perBlock returns the change for each block. The original has this limited precision.
//
// Parameters:
//   - count: the number of blocks for a change of 1.
func perBlock(count uint32) float64 { return float64(1 / float32(count)) }

// attackStage returns a stage from 0 to 1.
//
// Parameters:
//   - count: the number of blocks.
func attackStage(count uint32) stage { return stage{count, 1, perBlock(count), -1, 1} }

// decayStage returns a stage from 1 to a constant value.
//
// Parameters:
//   - count: the number of blocks from 1 to 0.
//   - decrease: the difference to 1 in units of 0.1 %.
func decayStage(count uint32, decrease float64) stage {
	step := 0.
	if count > 0 {
		step = -perBlock(count)
	}
	return stage{count, 1, step, limit(1 - float64(float64(float32(0.001))*decrease)), 2}
}

// releaseStage returns a stage to 0.
//
// Parameters:
//   - count: the number of blocks from 1 to 0.
//   - high: the maximum of the value.
func releaseStage(count uint32, high float64) stage {
	return stage{count, 1, -perBlock(count), 0, high}
}

// changeKey uses the voice for the next note of a legato.
//
// Parameters:
//   - key: the new key.
//   - velocity: the new velocity.
func (v *voice) changeKey(key, velocity int) {
	v.key, v.velocity = key, velocity
	v.modulate(soundfont.SourceVelocity, false)
	for _, g := range []soundfont.Generator{
		soundfont.KeyToModEnvelopeHold, soundfont.KeyToModEnvelopeDecay, soundfont.KeyToVolumeEnvelopeHold,
		soundfont.KeyToVolumeEnvelopeDecay,
	} {
		v.update(g)
	}
	v.updatePitch()
	v.update(soundfont.Pitch)
	v.player.attackAgain()
}

// release starts the end of the sound.
func (v *voice) release() {
	v.player.keyUp(v.channel.synth.shortest)
	v.isKeyUp = true
}

// keyUp starts the end of the sound if no pedal holds the note.
func (v *voice) keyUp() {
	switch c := v.channel; {
	case c.isOn(controlSostenuto) && c.sostenutoNote > v.id:
		v.state = voiceSostenuto
	case c.isOn(controlSustain):
		v.state = voiceSustained
	default:
		v.release()
	}
}

// cut makes the end of the sound short, because a different note of the same class starts.
func (v *voice) cut() {
	v.set(soundfont.ExclusiveClass, 0)
	v.set(soundfont.VolumeEnvelopeRelease, -2000)
	v.update(soundfont.VolumeEnvelopeRelease)
	v.player.keyUp(v.channel.synth.shortest)
}

// playerFinished makes a player available again.
//
// Parameters:
//   - p: the player.
func (v *voice) playerFinished(p *player) {
	p.isLocked = false
	if p == v.player {
		v.number, v.state, v.isKeyUp, v.sample = noChannel, voiceFree, true, nil
	}
}

// importance tells which voice can stop if there are too many. The voice with the smallest value stops first.
//
// Parameters:
//   - now: the time in samples.
func (v *voice) importance(now uint32) float32 {
	const percussion, released, sustained, age, volume = 4000, -2000, -1000, 1000, 500
	if v.spare.isLocked {
		return unstoppable
	}
	result := float32(0)
	switch {
	case v.channel.isDrum:
		result = percussion
	case v.isKeyUp:
		result = released
	case v.state != voiceOn:
		result = sustained
	}
	result = float32(float64(result) + age*v.rate/float64(max(now-v.start, 1)))
	return float32(float64(result) + volume/max(v.cost, float64(float32(0.1))))
}

// unstoppable is the importance of a voice that cannot stop, because its two players continue.
const unstoppable = 999999

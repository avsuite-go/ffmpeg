// Part of a voice that calculates the samples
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

// Ported to Go from src/rvoice/fluid_rvoice.c and src/rvoice/fluid_rvoice_dsp.cpp in FluidSynth 2.6.4.

package midisynth

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
	"github.com/avsuite-go/ffmpeg/internal/soundfont"
)

const (
	blockSize  = 64 // The envelopes and the oscillators change after this number of samples.
	noiseFloor = 2e-7
	fullScale  = 1 << 23 // The samples have 24 bits.

	one  = 1 << 32 // The distance between two samples in a phase.
	half = one / 2
)

// block contains the samples of a voice for blockSize samples.
type block [blockSize]float64

// These are the outputs of a voice.
const (
	sendLeft = iota
	sendRight
	sendReverb
	sendChorus
	sendCount
)

// player calculates the samples of a voice. A voice has two players, because the end of a note can overlap with the next note.
type player struct {
	owner     *voice
	isLocked  bool // The mixer uses the player. The voice cannot use it for a new note.
	slot      int  // The position in the list of the mixer.
	time      uint32
	release   uint32 // The time when the key goes up. It is 0 if the key did not go up.
	volume    envelope
	modifier  envelope
	tremolo   oscillator // It changes the volume, the filter and the pitch.
	vibrato   oscillator
	filter    filter
	maxCutoff float64

	// These values are the effects of the envelope and the oscillators.

	tremoloToVolume, tremoloToPitch, tremoloToCutoff  float64
	modifierToPitch, modifierToCutoff, vibratoToPitch float64

	sample                       *soundfont.Sample
	loop                         int
	start, end                   int // The first and the last sample.
	loopStart, loopEnd           int // The first sample of the loop and the first sample after it.
	mustRestart, mustCheck       bool
	hasLooped                    bool
	phase                        uint64 // The position in the sample with 32 fractional bits.
	pitch, rootFrequency         float64
	portamento, portamentoStep   float64 // The difference to the pitch in cents, and its change for each block.
	attenuation, lastAttenuation float64
	leastAttenuation             float64 // The minimum that the controllers can cause.
	gain                         float64
	silentGain, silentLoopGain   float64 // The sound is silent below these gains.

	target, current [sendCount]float64 // The gains of the outputs.
}

// prepare sets the values that stay the same for all notes.
//
// Parameters:
//   - owner: the voice.
//   - table: the angles for the filter.
//   - rate: the sample rate of the output.
func (p *player) prepare(owner *voice, table *angles, rate float64) {
	p.owner, p.filter.angles, p.maxCutoff = owner, table, hertzToCents(float64(float32(0.45))*rate)
	p.volume.prepare()
	p.modifier.prepare()
}

// reset prepares the player for a new note.
//
// Parameters:
//   - sample: the sample.
func (p *player) reset(sample *soundfont.Sample) {
	p.hasLooped, p.time, p.release, p.portamento, p.portamentoStep = false, 0, 0, 0, 0
	p.target, p.current = [sendCount]float64{}, [sendCount]float64{}
	p.volume.reset()
	p.modifier.reset()
	p.vibrato.reset()
	p.tremolo.reset()
	p.filter.reset()
	p.sample, p.mustRestart, p.mustCheck = sample, true, true
}

// setGain changes the gain of the synthesizer.
//
// Parameters:
//   - gain: the gain.
func (p *player) setGain(gain float64) {
	p.gain, p.silentGain, p.silentLoopGain, p.mustCheck = gain, noiseFloor/gain, noiseFloor/gain, true
}

// setAttenuation changes the attenuation.
//
// Parameters:
//   - attenuation: the attenuation in centibels.
func (p *player) setAttenuation(attenuation float64) {
	p.lastAttenuation, p.attenuation = p.attenuation, attenuation
}

// startPortamento starts a slow change of the pitch.
//
// Parameters:
//   - blocks: the number of blocks.
//   - difference: the difference between the first and the last pitch in cents.
func (p *player) startPortamento(blocks uint32, difference float64) {
	if blocks > 0 {
		p.portamento += difference
		p.portamentoStep = -p.portamento / float64(blocks)
	}
}

// stop ends the sound immediately.
func (p *player) stop() {
	p.volume.enter(stageFinished)
	p.modifier.enter(stageFinished)
}

// keyUp starts the last stage of the envelopes.
//
// Parameters:
//   - shortest: the minimum length of a note in samples. If the note is shorter, the stage starts later.
func (p *player) keyUp(shortest uint32) {
	if shortest > p.time {
		p.release = shortest
		return
	}
	p.release = 0
	// The value of an envelope is linear in the attack stage and logarithmic in the other ones. Thus the function changes it.
	if p.volume.stage == stageAttack && p.volume.value > 0 {
		change := float64(p.tremolo.value * -p.tremoloToVolume)
		amplitude := p.volume.value * gain(change)
		p.volume.value = limit(-(float64((float64(-200/math.Ln10*libm.Log(amplitude))-change)/peakAttenuation) - 1))
	}
	if p.modifier.stage == stageAttack && p.modifier.value > 0 {
		p.modifier.value = limit(interpolate(&convex, 127*p.modifier.value))
	}
	p.volume.enter(stageRelease)
	p.modifier.enter(stageRelease)
}

// limit limits a number to the range from 0 to 1.
//
// Parameters:
//   - x: the number.
func limit(x float64) float64 { return min(max(x, 0), 1) }

// attackAgain starts the attack stage of the envelopes again for the next note of a legato. The volume does not jump.
func (p *player) attackAgain() {
	if p.volume.stage >= stageHold {
		p.volume.value = limit(gain(peakAttenuation * (1 - p.volume.value)))
	}
	p.volume.enter(stageAttack)
	p.volume.value = p.volume.value * gain(p.lastAttenuation) / gain(p.attenuation)
	attack := &p.volume.stages[stageAttack]
	if p.volume.value <= 1 {
		attack.step, attack.low, attack.high = perBlock(attack.count), -1, 1
	} else {
		attack.step, attack.low, attack.high = -p.volume.value/float64(attack.count), 1, p.volume.value
	}
	if p.modifier.stage >= stageHold {
		p.modifier.value = limit(gain((1 - p.modifier.value) * peakAttenuation / 2))
	}
	p.modifier.enter(stageAttack)
}

// isLooping tells if the player repeats the loop now.
func (p *player) isLooping() bool {
	return p.loop == soundfont.LoopAlways || p.loop == soundfont.LoopUntilRelease && p.volume.stage < stageRelease
}

// checkPositions corrects the positions in the sample after a change.
func (p *player) checkPositions() {
	first, last := int(p.sample.Start), int(p.sample.End)
	p.start, p.end = min(max(p.start, first), last), min(max(p.end, first), last)
	if p.start > p.end {
		p.start, p.end = p.end, p.start
	}
	if p.start == p.end {
		p.stop()
		return
	}
	if p.loop == soundfont.LoopAlways || p.loop == soundfont.LoopUntilRelease {
		p.loopStart, p.loopEnd = min(max(p.loopStart, first), last+1), min(max(p.loopEnd, first), last+1)
		if p.loopStart > p.loopEnd {
			p.loopStart, p.loopEnd = p.loopEnd, p.loopStart
		}
		if p.loopStart >= int(p.sample.LoopStart) && p.loopEnd <= int(p.sample.LoopEnd) {
			p.silentLoopGain = p.silentGain
			if p.loop == soundfont.LoopAlways {
				p.silentLoopGain = p.sample.SilentAmplitude / p.gain
			}
		}
	}
	if p.mustRestart {
		p.phase = uint64(p.start) << 32
	}
	if p.isLooping() && int(p.phase>>32) >= p.loopEnd {
		p.phase = uint64(p.loopStart) << 32
	}
	p.mustRestart, p.mustCheck = false, false
}

// These are the results of a calculation.
type outcome int

const (
	audible  outcome = iota
	silent           // The block is silent, but the voice continues.
	finished         // The voice is silent until its end.
)

// updateGain calculates the gain for the end of the next block.
func (p *player) updateGain() outcome {
	if p.volume.stage == stageDelay {
		return silent
	}
	change, target := float64(p.tremolo.value*-p.tremoloToVolume), gain(p.attenuation)
	if p.volume.stage == stageAttack {
		target = target * gain(change) * p.volume.value
	} else {
		target *= gain(float64(peakAttenuation*(1-p.volume.value)) + change)
		floor := p.silentGain
		if p.hasLooped {
			floor = p.silentLoopGain
		}
		if gain(p.leastAttenuation)*p.volume.value < floor {
			return finished
		}
	}
	p.filter.gainStep = (target - p.filter.gain) / blockSize
	if p.filter.gain == 0 && p.filter.gainStep == 0 {
		return silent
	}
	return audible
}

// step returns the distance between two samples of the output and updates the portamento.
//
// Parameters:
//   - modifier: the value of the envelope.
func (p *player) step(modifier float64) float64 {
	const most = math.MaxInt32 - 127
	cents := p.pitch + p.portamento + float64(p.tremolo.value*p.tremoloToPitch) + float64(p.vibrato.value*p.vibratoToPitch) +
		float64(modifier*p.modifierToPitch)
	step := min(max(centsToHertz(cents)/p.rootFrequency, 0), most)
	if p.portamentoStep != 0 {
		p.portamento += p.portamentoStep
		if p.portamentoStep > 0 == (p.portamento > 0) && p.portamento != 0 {
			p.portamento, p.portamentoStep = 0, 0
		}
	}
	return step
}

// render calculates the next samples. The gains of the outputs are not in the result.
//
// Parameters:
//   - out: the buffer for the samples.
//
// The function returns the number of samples. It is less than blockSize at the end of a sample. The outcome is finished if there
// are no samples.
func (p *player) render(out *block) (int, outcome) {
	if p.mustCheck {
		p.checkPositions()
	}
	now := p.time
	if p.release != 0 && now >= p.release {
		p.keyUp(0)
	}
	p.time += blockSize
	p.volume.advance()
	if p.volume.stage == stageFinished {
		return 0, finished
	}
	p.modifier.advance()
	p.tremolo.advance(now)
	p.vibrato.advance(now)
	result := p.updateGain()
	if result == finished {
		return 0, finished
	}
	modifier := p.modifier.value
	if p.modifier.stage == stageAttack {
		modifier = interpolate(&convex, 127*modifier)
	}
	step := p.step(modifier)
	if p.loop == soundfont.StartOnRelease && p.volume.stage < stageRelease {
		return 0, silent
	}
	isLooping := p.isLooping() && p.loopEnd >= p.loopStart+2
	p.filter.setCutoff(float64(p.tremolo.value*p.tremoloToCutoff)+float64(modifier*p.modifierToCutoff), p.maxCutoff)

	whole := uint64(step)
	phaseStep := max(whole<<32|uint64(uint32((step-float64(whole))*one)), 1)
	if result == silent {
		if p.skip(phaseStep, isLooping) < blockSize {
			return 0, finished
		}
		return 0, silent
	}
	var count int
	if uint32(p.phase) == 0 && step == float64(whole) {
		count = p.copy(out, phaseStep, isLooping)
	} else {
		count = p.resample(out, phaseStep, isLooping)
	}
	if count == 0 {
		return 0, finished
	}
	p.filter.apply(out[:count])
	return count, audible
}

// stepsTo returns the number of steps to a position.
//
// Parameters:
//   - boundary: the position.
//   - step: the length of a step.
//   - most: the maximum of the result.
func (p *player) stepsTo(boundary, step uint64, most int) int {
	if boundary <= p.phase {
		return 0
	}
	return int(min((boundary-p.phase-1)/step+1, uint64(most)))
}

// wrap goes back to the start of the loop.
//
// Parameters:
//   - round: half if the player uses the nearest sample, or 0.
func (p *player) wrap(round uint64) {
	length := uint64(p.loopEnd - p.loopStart)
	p.phase -= ((p.phase+round)>>32 - uint64(p.loopStart)) / length * length << 32
	p.hasLooped = true
}

// blocks calls a function for each part of a block that has no jump to the start of the loop. It uses the nearest samples.
//
// Parameters:
//   - step: the distance between two samples of the output.
//   - isLooping: repeat the loop.
//   - do: the function gets the position in the block and the number of samples. It can be nil.
//
// The function returns the number of samples before the end.
func (p *player) nearest(step uint64, isLooping bool, do func(at, count int)) (position int) {
	last := p.end
	if isLooping {
		last = p.loopEnd - 1
	}
	boundary, wrapped := uint64(last+1)<<32-half, false
	for position < blockSize {
		count := p.stepsTo(boundary, step, blockSize-position)
		if do != nil {
			do(position, count)
		}
		p.phase += uint64(count) * step
		position += count
		if !isLooping {
			break
		}
		if p.phase >= boundary {
			p.wrap(half)
			wrapped = true
		}
	}
	// The nearest sample of a phase before the loop can be the first sample of the loop.
	if wrapped && p.phase < uint64(p.loopStart)<<32 {
		p.phase += uint64(p.loopEnd-p.loopStart) << 32
	}
	return position
}

// skip changes the phase without a calculation of the samples. It returns the number of samples before the end.
//
// Parameters:
//   - step: the distance between two samples of the output.
//   - isLooping: repeat the loop.
func (p *player) skip(step uint64, isLooping bool) int { return p.nearest(step, isLooping, nil) }

// copy uses the samples without interpolation. It returns the number of samples before the end.
//
// Parameters:
//   - out: the buffer for the samples.
//   - step: the distance between two samples of the output.
//   - isLooping: repeat the loop.
func (p *player) copy(out *block, step uint64, isLooping bool) int {
	return p.nearest(step, isLooping, func(at, count int) {
		phase := p.phase + half
		for i := range out[at : at+count] {
			out[at+i] = float64(p.sample.At(uint32(phase >> 32)))
			phase += step
		}
	})
}

// resample calculates samples with a cubic interpolation. It returns the number of samples before the end.
//
// Parameters:
//   - out: the buffer for the samples.
//   - step: the distance between two samples of the output.
//   - isLooping: repeat the loop.
func (p *player) resample(out *block, step uint64, isLooping bool) (position int) {
	at := func(i int) float64 {
		if uint(i) >= uint(len(p.sample.Data)) {
			return 0
		}
		return float64(p.sample.At(uint32(i)))
	}
	// The sample before the first one is the last sample of the loop. The samples after the last one are the first ones of the loop.
	first, last, before, after := p.start, p.end, at(p.start), [2]float64{at(p.end), at(p.end)}
	if isLooping {
		last, after = p.loopEnd-1, [2]float64{at(p.loopStart), at(p.loopStart + 1)}
		if p.hasLooped {
			first, before = p.loopStart, at(p.loopEnd-1)
		}
	}
	for {
		index := int(p.phase >> 32)
		isBefore := index <= first && position < blockSize
		switch {
		case index > last && !isBefore:
			if !isLooping {
				return position
			}
			if !p.hasLooped {
				first, before = p.loopStart, at(p.loopEnd-1)
			}
			p.wrap(0)
		case position == blockSize:
			return position
		case !isBefore && index+2 <= last:
			count := p.stepsTo(uint64(last-1)<<32, step, blockSize-position)
			p.phase = interpolateSamples(out[position:position+count], p.sample, p.phase, step)
			position += count
		default:
			// Near the start and the end, the four samples are not adjacent.
			points := [4]float64{before, at(index), at(index + 1), at(index + 2)}
			if !isBefore {
				points[0] = at(index - 1)
				if index == last {
					points[2], points[3] = after[0], after[1]
				} else {
					points[3] = after[0]
				}
			}
			c := &cubic[uint8(p.phase>>24)]
			out[position] = float64(c[0]*points[0]) + float64(c[1]*points[1]) + float64(c[2]*points[2]) + float64(c[3]*points[3])
			p.phase += step
			position++
		}
	}
}

// interpolateSamples calculates samples at positions that have adjacent samples on the two sides. It returns the next phase.
//
// Parameters:
//   - out: the buffer for the samples.
//   - sample: the sample.
//   - phase: the first position.
//   - step: the distance between two samples of the output.
func interpolateSamples(out []float64, sample *soundfont.Sample, phase, step uint64) uint64 {
	data := sample.Data
	for i := range out {
		index, c := phase>>32, &cubic[uint8(phase>>24)]
		d := data[index-1 : index+3 : index+3]
		p0, p1, p2, p3 := int32(d[0])<<8, int32(d[1])<<8, int32(d[2])<<8, int32(d[3])<<8
		if sample.Low != nil {
			l := sample.Low[index-1 : index+3 : index+3]
			p0, p1, p2, p3 = p0|int32(l[0]), p1|int32(l[1]), p2|int32(l[2]), p3|int32(l[3])
		}
		out[i] = float64(c[0]*float64(p0)) + float64(c[1]*float64(p1)) + float64(c[2]*float64(p2)) + float64(c[3]*float64(p3))
		phase += step
	}
	return phase
}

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
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// jointState keeps the data of the joint coding of all channels for the next frame.
type jointState struct {
	readers [20]parameterReader
	core    int // The channels of the tracks in the last frame.
	hasLast bool
}

// The numbers of the tracks for each side: the front track and the track behind it.
var jointSlots = [2][2]int{{slotA, slotD}, {slotB, slotE}}

// jointChannels contains the channels for each side.
var jointChannels = [2]struct{ front, inner, side, back, topFront, topBack avutil.Channel }{
	{frontLeft, innerLeft, sideLeft, backLeft, topFrontLeft, topBackLeft},
	{frontRight, innerRight, sideRight, backRight, topFrontRight, topBackRight},
}

const jointLevel = 2 + 1/math.Sqrt2 // The gain of the tracks.

// tripleValues contains the parameters that make three channels from a track.
type tripleValues struct {
	*timing
	dry [2]values
	wet [3]values
}

// read reads the parameters and adds the coefficients. The result is false if a parameter is not correct.
//
// Parameters:
//   - r: the reader.
//   - hasFive: there are five channels in front.
//   - m: the function adds the coefficients here.
func (j *jointState) read(r *reader, hasFive bool, m *mixing) bool {
	shape := parameterShape{hasNoTime: r.Flag(), bands: r.number(2)}
	m.place(slotC, frontCentre)
	if hasFive {
		return j.readFive(r, &shape, m)
	}
	core, isCoarsePair, isCoarse := r.number(1), r.Flag(), r.Flag()
	var pairs [2]pairValues
	var triples [2]tripleValues
	for i := range pairs {
		pairs[i].timing = readTiming(r)
		triples[i].timing = pairs[i].timing
	}
	isValid := true
	for i := range pairs {
		isValid = isValid && j.readers[i].read(r, &shape, pairs[i].sets, alphaParameter, isCoarsePair, &pairs[i].alpha)
	}
	for i := range pairs {
		isValid = isValid && j.readers[2+i].read(r, &shape, pairs[i].sets, betaParameter, isCoarsePair, &pairs[i].beta)
		scaleBeta(&pairs[i].alpha, &pairs[i].beta)
	}
	if !isValid || !readTriples(r, &shape, isCoarse, j.readers[4:], triples[:]) {
		return false
	}
	if !j.hasLast {
		j.core, j.hasLast = core, true
	}
	for i := range pairs {
		j.addSide(m, i, core, shape.bands, &pairs[i], &triples[i])
	}
	j.core = core
	return true
}

// readFive reads the parameters if there are five channels in front. Each track then contains three channels.
//
// Parameters:
//   - r, m: refer to [jointState.read].
//   - shape: the number of bands.
func (j *jointState) readFive(r *reader, shape *parameterShape, m *mixing) bool {
	isCoarse := [2]bool{r.Flag(), r.Flag()}
	var triples [2][2]tripleValues // The first index is 0 for the front.
	for i := range triples {
		for side := range triples[i] {
			triples[i][side].timing = readTiming(r)
		}
	}
	// All dry parameters are before the wet ones.
	readers := j.readers[:]
	for i := range triples {
		if !readDry(r, shape, isCoarse[i], readers[4*i:], triples[i][:]) {
			return false
		}
	}
	for i := range triples {
		if !readWet(r, shape, isCoarse[i], readers[8+6*i:], triples[i][:]) {
			return false
		}
	}
	for side, c := range jointChannels {
		slots := jointSlots[side]
		m.addTriple(&triples[0][side], shape.bands, slots[0], [2]int{m.diffuse(0, whole(slots[0], 1)), m.diffuse(2, whole(slots[0], 1))},
			[3]avutil.Channel{c.front, c.topFront, c.inner}, [3]float32{1, math.Sqrt2, 1})
		m.addTriple(&triples[1][side], shape.bands, slots[1], [2]int{m.diffuse(1, whole(slots[1], 1)), m.diffuse(2, whole(slots[1], 1))},
			[3]avutil.Channel{c.side, c.back, c.topBack}, [3]float32{math.Sqrt2, math.Sqrt2, math.Sqrt2})
	}
	return true
}

// readTriples reads the parameters that make three channels from a track.
//
// Parameters:
//   - r, shape, isCoarse: refer to [parameterReader.read].
//   - readers: the readers.
//   - triples: the function writes the values here.
func readTriples(r *reader, shape *parameterShape, isCoarse bool, readers []parameterReader, triples []tripleValues) bool {
	return readDry(r, shape, isCoarse, readers, triples) && readWet(r, shape, isCoarse, readers[4:], triples)
}

// readDry reads the gains of the tracks.
//
// Parameters:
//   - r, shape, isCoarse, readers, triples: refer to [readTriples].
func readDry(r *reader, shape *parameterShape, isCoarse bool, readers []parameterReader, triples []tripleValues) bool {
	for i := range triples {
		t := &triples[i]
		for n := range t.dry {
			if !readers[len(t.dry)*i+n].read(r, shape, t.sets, dryParameter, isCoarse, &t.dry[n]) {
				return false
			}
		}
	}
	return true
}

// readWet reads the gains of the diffuse sound.
//
// Parameters:
//   - r, shape, isCoarse, readers, triples: refer to [readTriples].
func readWet(r *reader, shape *parameterShape, isCoarse bool, readers []parameterReader, triples []tripleValues) bool {
	for i := range triples {
		t := &triples[i]
		for n := range t.wet {
			if !readers[len(t.wet)*i+n].read(r, shape, t.sets, wetParameter, isCoarse, &t.wet[n]) {
				return false
			}
		}
	}
	return true
}

// place adds the centre channel, which has a track of its own.
//
// Parameters:
//   - slot: the slot.
//   - channel: the channel.
func (m *mixing) place(slot int, channel avutil.Channel) { m.add(slot, channel, jointLevel) }

// addTriple adds the coefficients that make three channels from a track.
//
// Parameters:
//   - t: the parameters.
//   - bands: the index in bandMaps.
//   - slot: the slot of the track.
//   - diffuse: the sources with diffuse sound.
//   - channels: the channels.
//   - gains: the gains of the channels.
func (m *mixing) addTriple(t *tripleValues, bands, slot int, diffuse [2]int, channels [3]avutil.Channel, gains [3]float32) {
	third := combine(func(v []float32) float32 { return 1 - v[0] - v[1] }, &t.dry[0], &t.dry[1])
	sums := [2]values{combine(sum, &t.wet[0], &t.wet[2]), combine(sum, &t.wet[2], &t.wet[1])}
	rows := [3]struct {
		dry  *values
		wet  [2]*values
		sign float32
	}{
		{&t.dry[0], [2]*values{&sums[0], &sums[1]}, 1},
		{&t.dry[1], [2]*values{&t.wet[2], &t.wet[1]}, -1},
		{&third, [2]*values{&t.wet[0], &t.wet[2]}, -1},
	}
	for i, row := range rows {
		add := func(source int, gain float32, v *values) {
			m.addJoint(t.timing, bands, source, channels[i], gains[i]*gain, v)
		}
		add(slot, 1, row.dry)
		for n, v := range row.wet {
			add(diffuse[n], row.sign/math.Sqrt2, v)
		}
	}
}

// sum adds two numbers.
//
// Parameters:
//   - v: the numbers.
func sum(v []float32) float32 { return v[0] + v[1] }

// addJoint adds a coefficient.
//
// Parameters:
//   - t: the timing of the gain.
//   - bands: the index in bandMaps.
//   - source: the source.
//   - channel: the channel.
//   - gain: a factor for the gain.
//   - v: the gain.
func (m *mixing) addJoint(t *timing, bands, source int, channel avutil.Channel, gain float32, v *values) {
	gain *= jointLevel
	m.outputs = append(m.outputs, coefficient{
		target: int(channel), source: source, end: bandCount, timing: t, bands: bands,
		gain: combine(func(v []float32) float32 { return gain * v[0] }, v),
	})
}

// addSide adds the coefficients for the channels of one side. One track contains two channels and the other one three. The core
// tells which one.
//
// Parameters:
//   - m: the function adds the coefficients here.
//   - side: the index of the side.
//   - core: 0 if the front track contains two channels.
//   - bands: the index in bandMaps.
//   - pair, triple: the parameters.
func (j *jointState) addSide(m *mixing, side, core, bands int, pair *pairValues, triple *tripleValues) {
	c, slots := jointChannels[side], jointSlots[side]

	// If the core changes, the input of the filter that both forms use changes slowly.
	share := [2]float32{float32(j.core), float32(1 - j.core)}
	target := [2]float32{float32(core), float32(1 - core)}
	var shared [2]coefficient
	for i, slot := range slots {
		shared[i] = coefficient{source: slot, end: bandCount, timing: &timing{sets: 1}, initial: share[i]}
		for band := range shared[i].gain[0] {
			shared[i].gain[0][band] = target[i]
		}
	}
	front, both, behind := m.diffuse(0, whole(slots[0], 1)), m.diffuse(2, shared[:]...), m.diffuse(1, whole(slots[1], 1))

	addPair := func(slot, diffuse int, channels [2]avutil.Channel, gains [2]float32) {
		for i, channel := range channels {
			sign := float32(1)
			if i == 1 {
				sign = -1
			}
			direct := combine(func(v []float32) float32 { return (1 + float32(sign*v[0])) / 2 }, &pair.alpha)
			m.addJoint(pair.timing, bands, slot, channel, gains[i], &direct)
			m.addJoint(pair.timing, bands, diffuse, channel, gains[i]*sign/2, &pair.beta)
		}
	}
	// The frame has the coefficients of both forms. The gains of the form that it does not use are zero.
	const all = math.Sqrt2
	two, three := float32(1-core), float32(core)
	addPair(slots[0], front, [2]avutil.Channel{c.front, c.topFront}, [2]float32{two, two * all})
	m.addTriple(triple, bands, slots[1], [2]int{both, behind}, [3]avutil.Channel{c.side, c.back, c.topBack},
		[3]float32{two * all, two * all, two * all})
	m.addTriple(triple, bands, slots[0], [2]int{front, both}, [3]avutil.Channel{c.front, c.side, c.back},
		[3]float32{three, three * all, three * all})
	addPair(slots[1], behind, [2]avutil.Channel{c.topFront, c.topBack}, [2]float32{three * all, three * all})
}

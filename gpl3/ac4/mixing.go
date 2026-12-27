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

// The parameters of the tools that make many channels from a small number of tracks. The numbers are indexes in couplingCodes.
const (
	alphaParameter = iota // The part of the sound that is in the first channel of a pair.
	betaParameter         // The level of the diffuse sound that is different in the two channels.
	centreParameter
	mixParameter
	dryParameter
	wetParameter
)

const (
	mostParameterBands = 15
	mostParameterSets  = 2
	largestParameter   = 80
)

// parameterBands is the number of bands with a parameter for each number in the stream.
var parameterBands = [4]int{15, 12, 9, 7}

// bandStarts contains the first subband of each band if there are 15 bands.
var bandStarts = [mostParameterBands + 1]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 11, 14, 18, 23, 35, bandCount}

// bandMaps contains the band for each subband. The first index is the same as for parameterBands.
var bandMaps [4][bandCount]uint8

func init() {
	bands := [4][mostParameterBands]uint8{
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}, {0, 1, 2, 3, 4, 4, 5, 5, 6, 6, 7, 8, 9, 10, 11},
		{0, 1, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8}, {0, 1, 2, 2, 3, 3, 3, 3, 4, 4, 4, 5, 5, 6, 6},
	}
	for i := range bandMaps {
		for band, value := range bands[i] {
			for subband := bandStarts[band]; subband < bandStarts[band+1]; subband++ {
				bandMaps[i][subband] = value
			}
		}
	}
}

// timing tells when the parameters change in a frame.
type timing struct {
	isSudden bool // The parameters change at the given time slots. If this is false, they change slowly.
	sets     int  // The number of values of each parameter in the frame.
	slots    [mostParameterSets]int
}

// readTiming reads the timing.
//
// Parameters:
//   - r: the reader.
func readTiming(r *reader) *timing {
	t := &timing{isSudden: r.Flag(), sets: r.number(1) + 1}
	if t.isSudden {
		for i := range t.sets {
			t.slots[i] = r.number(5)
		}
	}
	return t
}

// values contains the values of a parameter for each set and band.
type values [mostParameterSets][mostParameterBands]float32

// combine calculates a value from parameters with the same timing.
//
// Parameters:
//   - calculate: the function that calculates one value.
//   - parameters: the parameters of the function.
func combine(calculate func(v []float32) float32, parameters ...*values) (result values) {
	arguments := make([]float32, len(parameters))
	for set := range result {
		for band := range result[set] {
			for i, p := range parameters {
				arguments[i] = p[set][band]
			}
			result[set][band] = calculate(arguments)
		}
	}
	return result
}

// parameterShape describes how the stream contains the parameters of a channel element.
type parameterShape struct {
	bands     int // The index in parameterBands.
	first     int // The first band with a parameter.
	hasNoTime bool
}

// parameterReader reads one parameter. It keeps the last quantized values for the next frame.
type parameterReader struct{ last [mostParameterBands]int }

// read reads the values of a parameter for one frame. The result is false if a value is not correct.
//
// Parameters:
//   - r: the reader.
//   - shape: the number of bands.
//   - sets: the number of sets.
//   - kind: the type of the parameter.
//   - isCoarse: the steps of the quantized values are two times larger.
//   - result: the function writes the values here. The values of alpha and beta stay quantized.
func (p *parameterReader) read(r *reader, shape *parameterShape, sets, kind int, isCoarse bool, result *values) bool {
	step, size := float32(1), 0
	if isCoarse {
		step, size = 2, 1
	}
	codes := &couplingCodes[kind][size]
	for set := range sets {
		isTime := !shape.hasNoTime && r.Flag()
		value := 0
		for band := shape.first; band < parameterBands[shape.bands]; band++ {
			switch {
			case isTime:
				value = p.last[band] + r.difference(codes[timeChange])
			case band > shape.first:
				value += r.difference(codes[frequencyChange])
			case kind == mixParameter:
				value = r.difference(codes[firstValue])
			default:
				value = int(r.VLC(codes[firstValue].VLC))
			}
			if max(value, -value) > largestParameter {
				return false
			}
			p.last[band] = value
			result[set][band] = parameterValue(kind, float32(value)*step)
		}
	}
	return r.Left() >= 0
}

// parameterValue calculates the value of a parameter.
//
// Parameters:
//   - kind: refer to [parameterReader.read].
//   - q: the quantized value with small steps.
func parameterValue(kind int, q float32) float32 {
	switch kind {
	case alphaParameter: // The steps are small near -2, 0 and 2.
		distance := q - 16
		size := absolute(distance)
		value := curve(min(size, 16-size))
		if size > 8 {
			value = 2 - value
		}
		if distance < 0 {
			return -value
		}
		return value
	case betaParameter:
		return float32(q*0.2) + float32(q*q*0.0375)
	case centreParameter:
		return q * 0.125
	case mixParameter:
		return q * 1638 / 16384
	case dryParameter:
		return float32(q*0.1) - 0.6
	}
	return float32(q*0.1) - 2
}

// absolute returns the size of a number without its sign.
//
// Parameters:
//   - v: the number.
func absolute(v float32) float32 { return max(v, -v) }

// curve returns the distance of alpha from the values 0 or 2.
//
// Parameters:
//   - q: the number of steps.
func curve(q float32) float32 { return float32(q*0.2) - float32(q*q*0.009375) }

// pairValues contains the parameters that make two channels from one track.
type pairValues struct {
	*timing
	alpha, beta values
}

// scaleBeta calculates beta. Its value in the stream is relative to a limit that is different for each alpha.
//
// Parameters:
//   - alpha, beta: the values of the parameters.
func scaleBeta(alpha, beta *values) {
	for set := range beta {
		for band, a := range alpha[set] {
			beta[set][band] *= 0.25 + float32(0.75*absolute(1-absolute(a)))
		}
	}
}

// coefficient is the gain from an input signal to an output signal. It can be different for each band.
type coefficient struct {
	target     int // An [avutil.Channel], or the index of a filter for diffuse sound.
	source     int // The index of a slot, or diffuseSource plus the index of a filter for diffuse sound.
	first, end int // The subbands that have this coefficient.
	*timing        // If this is nil, the gain is constant and contains only one number.
	bands      int // The index in bandMaps.
	gain       values
	initial    float32 // The gain before the first frame.
}

// diffuseSource is the first number of a filter for diffuse sound as the source of a coefficient.
const diffuseSource = 32

// diffuser selects a filter that makes diffuse sound.
type diffuser struct{ kind int }

// mixing describes how the decoder makes the channels from the slots in one frame.
type mixing struct {
	shape     int // Two frames with the same number have the same list of coefficients.
	inputs    []coefficient
	outputs   []coefficient
	diffusers []diffuser
}

// add adds a constant gain for all subbands.
//
// Parameters:
//   - slot: the source.
//   - channel: the target.
//   - gain: the gain.
func (m *mixing) add(slot int, channel avutil.Channel, gain float32) {
	m.addPart(slot, channel, gain, 0, bandCount)
}

// addPart adds a constant gain for some subbands.
//
// Parameters:
//   - slot, channel, gain: refer to [mixing.add].
//   - first, end: the range of the subbands.
func (m *mixing) addPart(slot int, channel avutil.Channel, gain float32, first, end int) {
	m.outputs = append(m.outputs, coefficient{
		target: int(channel), source: slot, first: first, end: end, gain: values{{gain}}, initial: gain,
	})
}

// diffuse adds a filter for diffuse sound and returns its number as a source.
//
// Parameters:
//   - kind: the type of the filter. Channels with different types have different diffuse sound.
//   - inputs: the gains for the input signal of the filter. The function sets the target.
func (m *mixing) diffuse(kind int, inputs ...coefficient) int {
	index := len(m.diffusers)
	m.diffusers = append(m.diffusers, diffuser{kind})
	for _, c := range inputs {
		c.target = index
		m.inputs = append(m.inputs, c)
	}
	return diffuseSource + index
}

// whole returns a coefficient with a constant gain for all subbands. The target is not set.
//
// Parameters:
//   - slot: the source.
//   - gain: the gain.
func whole(slot int, gain float32) coefficient {
	return coefficient{source: slot, end: bandCount, gain: values{{gain}}, initial: gain}
}

// split is a tool that makes two channels from one track and its diffuse sound. Below a given subband, a second track contains the
// difference of the two channels.
type split struct {
	first, second int // The slots.
	kind          int // The type of the filter for diffuse sound.
	channels      [2]avutil.Channel
	gains         [2]float32
}

// addSplit adds the coefficients of such a tool.
//
// Parameters:
//   - s: the slots and the channels.
//   - p: the parameters.
//   - c: the configuration. It contains the first subband that has parameters.
func (m *mixing) addSplit(s split, p *pairValues, c *couplingConfig) {
	diffuse := m.diffuse(s.kind, whole(s.first, 1))
	for i, channel := range s.channels {
		gain, sign := s.gains[i], float32(1)
		if i == 1 {
			sign = -1
		}
		if c.subband > 0 {
			m.addPart(s.first, channel, gain, 0, c.subband)
			m.addPart(s.second, channel, sign*gain, 0, c.subband)
		}
		direct := coefficient{
			target: int(channel), source: s.first, first: c.subband, end: bandCount, timing: p.timing, bands: c.shape.bands,
			gain: combine(func(v []float32) float32 { return gain * (1 + float32(sign*v[0])) }, &p.alpha), initial: gain,
		}
		other := direct
		other.source, other.initial = diffuse, 0
		other.gain = combine(func(v []float32) float32 { return gain * sign * v[0] }, &p.beta)
		m.outputs = append(m.outputs, direct, other)
	}
}

// couplingConfig contains the configuration of the parameters.
type couplingConfig struct {
	shape       parameterShape
	isCoarse    bool
	isCoarseMix bool
	subband     int // The first subband that has parameters.
}

// readCouplingConfig reads the configuration of the parameters for pairs.
//
// Parameters:
//   - r: the reader.
//   - isPartial: the lower subbands do not have parameters.
func readCouplingConfig(r *reader, isPartial bool) couplingConfig {
	c := couplingConfig{shape: parameterShape{bands: r.number(2)}, isCoarse: r.Flag()}
	if isPartial {
		c.subband = r.number(3) + 1
		c.shape.first = int(bandMaps[c.shape.bands][c.subband])
	}
	return c
}

// parameters reads the parameters of a channel element. It keeps the last values for the next frame.
type parameters struct{ readers [20]parameterReader }

// readPair reads the parameters of one pair of channels.
//
// Parameters:
//   - r: the reader.
//   - c: the configuration.
//   - index: the index of the pair in the channel element.
func (p *parameters) readPair(r *reader, c *couplingConfig, index int) (*pairValues, bool) {
	v := &pairValues{timing: readTiming(r)}
	isValid := p.readers[2*index].read(r, &c.shape, v.sets, alphaParameter, c.isCoarse, &v.alpha) &&
		p.readers[2*index+1].read(r, &c.shape, v.sets, betaParameter, c.isCoarse, &v.beta)
	scaleBeta(&v.alpha, &v.beta)
	return v, isValid
}

// readMatrix reads the parameters that make five channels from two tracks, and adds their coefficients.
//
// Parameters:
//   - r: the reader.
//   - c: the configuration.
//   - m: the function adds the coefficients here.
func (p *parameters) readMatrix(r *reader, c *couplingConfig, m *mixing) bool {
	t := readTiming(r)
	var alpha, beta [2]values
	var centre values
	var mix [6]values
	read := func(index, kind int, isCoarse bool, v *values) bool {
		return p.readers[index].read(r, &c.shape, t.sets, kind, isCoarse, v)
	}
	isValid := true
	for i := range alpha {
		isValid = isValid && read(i, alphaParameter, c.isCoarse, &alpha[i])
	}
	for i := range beta {
		isValid = isValid && read(2+i, betaParameter, c.isCoarse, &beta[i])
		scaleBeta(&alpha[i], &beta[i])
	}
	isValid = isValid && read(4, centreParameter, c.isCoarse, &centre)
	for i := range mix {
		isValid = isValid && read(5+i, mixParameter, c.isCoarseMix, &mix[i])
	}
	if !isValid {
		return false
	}

	const level = 1 + math.Sqrt2 // The gain of the two tracks.
	term := func(source int, calculate func(v []float32) float32, parameters ...*values) coefficient {
		return coefficient{source: source, end: bandCount, timing: t, bands: c.shape.bands, gain: combine(calculate, parameters...)}
	}
	scaled := func(v []float32) float32 {
		sum := float32(0)
		for _, x := range v {
			sum += x
		}
		return level * sum
	}
	var diffuse [3]int
	for i := range 2 {
		diffuse[i] = m.diffuse(i, term(slotA, scaled, &mix[2*i]), term(slotB, scaled, &mix[2*i+1]))
	}
	diffuse[2] = m.diffuse(2, term(slotA, scaled, &mix[0], &mix[2], &mix[4]), term(slotB, scaled, &mix[1], &mix[3], &mix[5]))
	add := func(channel avutil.Channel, c coefficient) {
		c.target = int(channel)
		m.outputs = append(m.outputs, c)
	}
	for i, channels := range [2][2]avutil.Channel{
		{frontLeft, sideLeft}, {frontRight, sideRight},
	} {
		for j, channel := range channels {
			gain, sign := float32(0.5), float32(1)
			if j == 1 {
				gain, sign = math.Sqrt2/2, -1
			}
			direct := func(v []float32) float32 { return level * gain * v[0] * (1 + float32(sign*v[1])) }
			add(channel, term(slotA, direct, &mix[2*i], &alpha[i]))
			add(channel, term(slotB, direct, &mix[2*i+1], &alpha[i]))
			add(channel, term(diffuse[i], func(v []float32) float32 { return gain * sign * v[0] }, &beta[i]))
			add(channel, term(diffuse[2], func(v []float32) float32 { return gain / 2 * v[0] * (1 + float32(sign*v[1])) }, &centre, &alpha[i]))
		}
	}
	middle := func(v []float32) float32 { return math.Sqrt2 * level * v[0] }
	add(frontCentre, term(slotA, middle, &mix[4]))
	add(frontCentre, term(slotB, middle, &mix[5]))
	add(frontCentre, term(diffuse[2], func(v []float32) float32 { return -math.Sqrt2 / 2 * v[0] }, &centre))
	return true
}

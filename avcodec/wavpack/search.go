// WavPack lossless audio encoder: search for the best prediction
// Copyright (c) 2020 David Bryant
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

// Ported to Go from libavcodec/wavpackenc.c in FFmpeg 9.1.

package wavpack

import (
	"math"
	"math/bits"
)

// tooLarge is the size of a block if one of its samples is too large.
const tooLarge = math.MaxUint32

// effort contains the settings for a compression level.
type effort struct {
	presets  []preset
	steps    int // The number of steps in the presets.
	passes   int // The number of presets that the encoder tries for each block. Zero keeps the prediction of the last block.
	branches int // The number of kinds that the encoder examines more for the first step.

	hasSearch bool // The encoder tries steps that are not in the presets.
	sortFirst bool // It also changes the order of the steps, before and after it changes the speed of the adaptation.
	sortLast  bool
}

// newEffort returns the settings for a compression level.
//
// Parameters:
//   - level: the level, from 0 to 8.
func newEffort(level int) effort {
	switch {
	case level <= 0:
		return effort{presets: presetsFast[:], steps: 2}
	case level == 1:
		return effort{presets: presetsNormal[:], steps: 5, passes: 2}
	case level == 2:
		return effort{presets: presetsHigh[:], steps: 10, passes: 4}
	}
	return effort{
		presets: presetsVeryHigh[:], steps: maxTerms, passes: 9,
		hasSearch: level >= 4, sortFirst: level >= 5, sortLast: level >= 8, branches: min(max(level-4, 1), 4),
	}
}

// prediction has the steps that the encoder selected.
type prediction struct {
	terms [maxTerms]term
	count int
}

// search finds the best prediction for a block.
type search struct {
	effort
	predictor
	prediction
	channelChoice int     // 1 for the sum and the difference of the channels, 0 for left and right, or -1 for automatic.
	best          int     // The index of the best preset. The search in the next block starts there.
	mask          int     // The bit of the index that the search changes next.
	delta         float32 // The mean speed of the adaptation.

	limit  uint32 // The largest logarithm of a sample.
	size   uint32 // The approximate size of the best result.
	trial  [maxTerms]term
	stages [maxTerms + 1]pair // The samples before each step of the trial, and after the last one.
	result pair               // The best result.

	joint       pair // The sum and the difference of the channels.
	hasJoint    bool
	usesJoint   bool // The block has the sum and the difference.
	presetJoint bool // The best preset of the last block has this value.
}

// newSearch makes the memory for a search.
//
// Parameters:
//   - level: refer to newEffort.
//   - channels: the largest number of channels in a block.
//   - samples: the largest number of samples in a block.
func newSearch(level, channels, samples int) *search {
	s := &search{effort: newEffort(level), delta: 2, result: newPair(channels, samples), joint: newPair(channels, samples)}
	count := min(samples, firstSamples)
	s.reversed, s.unused = newPair(channels, count), newPair(channels, count)
	stages := s.steps + 1
	if !s.hasSearch {
		stages = 2 // The steps use the memory in turn.
	}
	for i := range s.stages {
		if i < stages {
			s.stages[i] = newPair(channels, samples)
		} else {
			s.stages[i] = s.stages[i-2]
		}
	}
	return s
}

// find selects the prediction for a block. It returns the samples after the prediction, and the samples after the best preset,
// from which the encoder calculates the first limits of the codes.
//
// Parameters:
//   - samples: the samples. They are not all zero.
//   - bitCount: the number of bits in the samples.
//   - isNew: the encoder does not use the prediction of the last block.
func (s *search) find(samples pair, bitCount int, isNew bool) (result, forCodes pair) {
	const manyPasses, largestLimit = 7, 6912
	channels, count := len(samples), len(samples[0])
	if isNew || s.passes >= manyPasses {
		s.best, s.mask = 0, 0
	}
	s.limit = min(uint32(bitCount+4)<<8, largestLimit)
	s.hasJoint, s.size = false, tooLarge

	for pass := 0; pass < max(s.passes, 1); {
		index := s.best
		if pass > 0 {
			// Change one bit of the best index, and remove the bits above it.
			if index = s.best&(s.mask-1) | s.mask; s.mask == 0 {
				index = 0
			}
			if index == s.best {
				s.advance()
				continue
			}
		}
		s.tryPreset(samples, index)
		if pass > 0 {
			s.advance()
		}
		pass++
	}
	s.usesJoint = channels == 2 && s.isJoint(&s.presets[s.best])

	result = s.result.slice(channels, count)
	if !s.hasSearch {
		return result, result
	}
	forCodes = newPair(channels, count)
	forCodes.copyFrom(result)
	if s.usesJoint {
		samples = s.joint.slice(channels, count)
	}
	s.improve(samples)
	return result, forCodes
}

// advance selects the next bit of the index of a preset.
func (s *search) advance() {
	if s.mask == 0 {
		s.mask = 1
	} else {
		s.mask = s.mask << 1 & (len(s.presets) - 1)
	}
}

// isJoint tells if the encoder uses the sum and the difference of two channels.
//
// Parameters:
//   - p: the preset.
func (s *search) isJoint(p *preset) bool {
	return s.channelChoice > 0 || s.channelChoice < 0 && p.isJoint
}

// tryPreset calculates the size of a block with a preset. If the result is the smallest one, the function keeps it.
//
// Parameters:
//   - samples: the samples.
//   - index: the index of the preset.
func (s *search) tryPreset(samples pair, index int) {
	channels, count, p := len(samples), len(samples[0]), &s.presets[index]
	if channels == 2 && s.isJoint(p) {
		joint := s.joint.slice(channels, count)
		if !s.hasJoint {
			s.hasJoint = true
			joint.copyFrom(samples)
			join(joint)
		}
		samples = joint
	}
	for steps := s.steps; ; steps >>= 1 {
		var terms [maxTerms]term
		in := samples
		for i := range steps {
			t := term{kind: int(p.kinds[i]), delta: p.delta}
			if t.kind < 0 && channels == 1 {
				t.kind = 1
			}
			s.learn(&t, in, i == 0)
			terms[i] = t
			out := s.stages[i+1].slice(channels, count)
			s.remove(&t, out, in)
			in = out
		}
		size := cost(in, s.limit)
		if size < s.size {
			s.size, s.best, s.count, s.terms = size, index, steps, terms
			s.result.slice(channels, count).copyFrom(in)
		}
		if size != tooLarge || steps == 0 {
			return // With less steps, the numbers are smaller.
		}
	}
}

// join replaces two channels by their difference and their mean.
//
// Parameters:
//   - samples: the channels.
func join(samples pair) {
	left, right := samples[0], samples[1][:len(samples[0])]
	for i, r := range right {
		left[i] -= r
		right[i] = r + left[i]>>1
	}
}

// cost calculates the approximate size of samples: the sum of their logarithms. It is tooLarge if a logarithm is not smaller than
// the limit.
//
// Parameters:
//   - samples: the samples.
//   - limit: the limit.
func cost(samples pair, limit uint32) (sum uint32) {
	for _, s := range samples {
		for _, v := range s {
			number := uint32(max(v, -v))
			size := bits.Len32(number)
			number += number >> 9
			// The shifts put the highest bit at the same position for all sizes.
			logarithm := uint32(size)<<8 + uint32(logTable[number<<(32-size)>>23&0xFF])
			if logarithm >= limit && number >= 1<<8 {
				return tooLarge
			}
			sum += logarithm
		}
	}
	return sum
}

// calculate calculates one step of the trial.
//
// Parameters:
//   - step: the index of the step. The field trial has its kind and its speed.
//   - channels, count: the size of the block.
func (s *search) calculate(step, channels, count int) {
	in, out := s.stages[step].slice(channels, count), s.stages[step+1].slice(channels, count)
	wanted := &s.trial[step]
	t := term{kind: wanted.kind, delta: wanted.delta + 1}
	switch {
	case wanted.delta == 7:
		t.delta = 7
	case wanted.delta < 2:
		t.delta = 3
	}
	s.learn(&t, in, step == 0)
	t.delta = wanted.delta
	*wanted = t
	if t.delta == 0 {
		// The weights do not change. Thus use the mean of weights that change slowly.
		t.delta = 1
		sums := s.remove(&t, out, in)
		for ch := range channels {
			wanted.weights[ch] = sums[ch] / int32(count)
		}
		t = *wanted
	}
	s.remove(&t, out, in)
}

// keep compares the trial with the best result, and keeps it if it is better.
//
// Parameters:
//   - steps: the number of steps of the trial.
//   - channels, count: the size of the block.
//
// The results are the size, and true if it is the smallest one.
func (s *search) keep(steps, channels, count int) (size uint32, isBetter bool) {
	out := s.stages[steps].slice(channels, count)
	if size = cost(out, s.limit); size >= s.size {
		return size, false
	}
	s.size, s.terms = size, [maxTerms]term{}
	copy(s.terms[:], s.trial[:steps])
	s.result.slice(channels, count).copyFrom(out)
	s.count = steps
	return size, true
}

// improve tries steps that are not in the presets.
//
// Parameters:
//   - samples: the samples.
func (s *search) improve(samples pair) {
	channels, count, steps := len(samples), len(samples[0]), s.count
	s.stages[0].slice(channels, count).copyFrom(samples)
	s.trial = s.terms
	in := samples
	for i := range steps {
		out := s.stages[i+1].slice(channels, count)
		s.remove(&s.trial[i], out, in)
		in = out
	}
	s.size = cost(in, math.MaxUint32)
	s.branch(0, steps, channels, count, int32(math.Floor(float64(s.delta)+0.5)), cost(samples, math.MaxUint32))
	if s.sortFirst {
		s.sort(channels, count)
	}
	s.changeSpeed(channels, count)
	if s.count > 0 {
		s.delta = float32((float64(s.delta)*2 + float64(s.terms[0].delta)) / 3)
	} else {
		s.delta = 2
	}
	if s.sortLast {
		s.sort(channels, count)
	}
}

// branch tries all kinds for one step, and then examines the best ones more.
//
// Parameters:
//   - step: the index of the step.
//   - steps: the number of steps.
//   - channels, count: the size of the block.
//   - delta: the speed of the adaptation.
//   - before: the size without this step.
func (s *search) branch(step, steps, channels, count int, delta int32, before uint32) {
	const first, last = -3, 18
	branches, isLast := max(s.branches-step, 1), step+1 >= steps
	if isLast {
		branches = 1
	}
	var sizes [last - first + 1]uint32
	for kind := first; kind <= last; kind++ {
		if kind == 0 || kind > maxDistance && kind < 17 || kind == 17 && branches == 1 && !isLast || kind < 0 && channels == 1 {
			continue
		}
		s.trial[step] = term{kind: kind, delta: delta}
		s.calculate(step, channels, count)
		sizes[kind-first], _ = s.keep(step+1, channels, count)
	}
	if isLast {
		return
	}
	for range branches {
		best, kind := before, 0
		for i, size := range sizes {
			if size != 0 && size < best {
				best, kind = size, i+first
			}
		}
		if kind == 0 {
			return
		}
		sizes[kind-first] = 0
		s.trial[step] = term{kind: kind, delta: delta}
		s.calculate(step, channels, count)
		s.branch(step+1, steps, channels, count, delta, best)
	}
}

// sort exchanges two steps that come one after the other, while this makes the result smaller.
//
// Parameters:
//   - channels, count: the size of the block.
func (s *search) sort(channels, count int) {
	for isBetter := true; isBetter; {
		isBetter = false
		s.trial = s.terms
		steps := s.count
		for i := 0; i+1 < steps; i++ {
			if s.terms[i].kind == s.terms[i+1].kind {
				s.calculate(i, channels, count)
				continue
			}
			s.trial[i], s.trial[i+1] = s.terms[i+1], s.terms[i]
			for j := i; j < steps; j++ {
				s.calculate(j, channels, count)
			}
			if _, ok := s.keep(steps, channels, count); ok {
				isBetter = true
				continue
			}
			s.trial[i], s.trial[i+1] = s.terms[i], s.terms[i+1]
			s.calculate(i, channels, count)
		}
	}
}

// changeSpeed changes the speed of the adaptation while this makes the result smaller.
//
// Parameters:
//   - channels, count: the size of the block.
func (s *search) changeSpeed(channels, count int) {
	const fastest = 7
	steps := s.count
	if steps == 0 {
		return
	}
	try := func(delta int32) bool {
		for i := range steps {
			s.trial[i].kind, s.trial[i].delta = s.terms[i].kind, delta
			s.calculate(i, channels, count)
		}
		_, isBetter := s.keep(steps, channels, count)
		return isBetter
	}
	start, isSlower := s.terms[0].delta, false
	for delta := start - 1; delta >= 0 && try(delta); delta-- {
		isSlower = true
	}
	for delta := start + 1; !isSlower && delta <= fastest && try(delta); delta++ {
	}
}

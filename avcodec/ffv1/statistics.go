// Statistics for two passes of the FFV1 encoder
// Copyright (c) 2003-2013 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/ffv1enc.c in FFmpeg 9.1.

package ffv1

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
)

// tally has the numbers of zeros and ones.
type tally [2]uint64

// add adds the numbers of a different tally.
//
// Parameters:
//   - other: the different tally.
func (t *tally) add(other tally) {
	t[0] += other[0]
	t[1] += other[1]
}

// contextTally has the decisions for each state of a context.
type contextTally [len(rangecoder.States{})]tally

// statistics counts the decisions of the first pass. The second pass uses them to find better states for the start of a slice and a
// better table for the transitions.
type statistics struct {
	states   [256]tally     // For each value of a state.
	contexts []contextTally // For each context of the table that the encoder uses.
}

// newStatistics returns empty statistics.
//
// Parameters:
//   - count: the number of contexts.
func newStatistics(count int) *statistics { return &statistics{contexts: make([]contextTally, count)} }

// add counts a decision.
//
// Parameters:
//   - context: the context.
//   - index: the index of the state.
//   - state: the value of the state.
//   - isOne: the decision.
func (s *statistics) add(context, index int, state uint8, isOne bool) {
	i := 0
	if isOne {
		i = 1
	}
	s.states[state][i]++
	s.contexts[context][index][i]++
}

// FinalStatistics implements [avcodec.FinalStatisticsEncoder].
func (e *encoder) FinalStatistics() string {
	if !e.flags.Has(avcodec.FlagFirstPass) {
		return ""
	}
	total := newStatistics(e.tables[e.context].count)
	for i := range e.slices {
		s := e.slices[i].statistics
		for v := range s.states {
			total.states[v].add(s.states[v])
		}
		for c := range s.contexts {
			for k, t := range s.contexts[c] {
				total.contexts[c][k].add(t)
			}
		}
	}
	var text []byte
	write := func(t tally) {
		text = append(strconv.AppendUint(text, t[0], 10), ' ')
		text = append(strconv.AppendUint(text, t[1], 10), ' ')
	}
	for _, t := range total.states {
		write(t)
	}

	for i := range e.tables {
		for c := range e.tables[i].count {
			var context contextTally
			if i == e.context {
				context = total.contexts[c]
			}
			for _, t := range context {
				write(t)
			}
		}
	}
	return string(strconv.AppendInt(text, int64(e.keyCount), 10)) + "\n"
}

// useStatistics changes the transitions and the states at the start of a slice.
func (s *encoderSettings) useStatistics() error {
	errStatistics := errors.New("the statistics of the first pass are not correct")
	words := strings.Fields(s.statistics)
	numbers := make([]uint64, len(words))
	for i, word := range words {
		var err error
		if numbers[i], err = strconv.ParseUint(word, 10, 63); err != nil {
			return errStatistics
		}
	}
	size := 256*len(tally{}) + 1
	for i := range s.tables {
		size += s.tables[i].count * len(contextTally{}) * len(tally{})
	}
	if len(numbers) == 0 || len(numbers)%size != 0 || numbers[len(numbers)-1] == 0 {
		return errStatistics
	}
	numbers = numbers[len(numbers)-size:] // The file can have the results of more than one first pass. The last one is correct.
	next := func() (t tally) {
		t[0], t[1], numbers = numbers[0], numbers[1], numbers[2:]
		return t
	}
	var states [256]tally
	for i := range states {
		states[i] = next()
	}
	contexts := make([][]contextTally, len(s.tables))
	for i := range contexts {
		contexts[i] = make([]contextTally, s.tables[i].count)
		for c := range contexts[i] {
			for k := range contexts[i][c] {
				contexts[i][c][k] = next()
			}
		}
	}
	keyCount := float64(numbers[0])

	if s.coder == coderCustom {
		sortTransitions(&s.transitions, &states)
	}
	best := s.bestStates()
	for i := range s.tables {
		s.tables[i].initial = initialStates(contexts[i], best, keyCount)
	}
	return nil
}

// sortTransitions exchanges states until the size of the first pass does not become smaller.
//
// Parameters:
//   - t: the transitions.
//   - states: the numbers of decisions for each state.
func sortTransitions(t *rangecoder.Transitions, states *[256]tally) {
	const first, last, middle, distance = 12, 244, rangecoder.Middle, 3
	var costs [257]float64 // The number of bits for a decision with a probability.
	for i := range costs {
		costs[i] = -math.Log2(float64(i) / 256)
	}
	// size returns the number of bits if two states and their opposite states get the probabilities of different states.
	size := func(a, toA, b, toB int) (total float64) {
		for _, pair := range [][2]int{{a, toA}, {256 - a, 256 - toA}, {b, toB}, {256 - b, 256 - toB}} {
			total += float64(float64(states[pair[0]][0]) * costs[256-pair[1]])
			total += float64(float64(states[pair[0]][1]) * costs[pair[1]])
		}
		return total
	}
	exchange := func(a, b int) {
		t[a], t[b] = t[b], t[a]
		states[a], states[b] = states[b], states[a]
	}
	// rename changes the value a to b and the value b to a.
	rename := func(v *uint8, a, b int) {
		switch int(*v) {
		case a:
			*v = uint8(b)
		case b:
			*v = uint8(a)
		}
	}
	for hasChange := true; hasChange; {
		hasChange = false
		for a := first; a < last; a++ {
			for b := a + 1; b <= min(last, a+distance); b++ {
				before := size(a, a, b, b)
				if before-size(a, b, b, a) <= before*1e-14 || a == middle || b == middle {
					continue
				}
				exchange(a, b)
				isPair := a == 256-b
				if !isPair {
					exchange(256-a, 256-b)
				}
				for i := 1; i < len(t); i++ {
					rename(&t[i], a, b)
					if !isPair {
						rename(&t[256-i], 256-a, 256-b)
					}
				}
				hasChange = true
			}
		}
	}
}

// stateTable has the best first state for each probability of a one and for each number of decisions.
type stateTable [256][256]uint8

// bestStates finds the best first states.
func (s *encoderSettings) bestStates() *stateTable {
	const most = 10 // The largest difference between a probability and the first state.
	var costs [257]uint64
	for i := 1; i < 256; i++ {
		costs[i] = uint64(uint32(-math.Log2(float64(i)/256) * (1 << 31 / 8)))
	}
	table := new(stateTable)
	s.threads.Each(len(table), func(i int) {
		one, zero := uint64(i), uint64(256-i)
		var least [256]uint64
		for k := range least {
			least[k] = math.MaxUint64
		}
		for start := max(i-most, 1); start <= min(i+most, 255); start++ {
			if s.transitions[start] == 0 {
				continue
			}
			var parts [256]uint32 // The probability of each state.
			parts[start] = math.MaxUint32
			size := uint64(0)
			for k := range least {
				var next [256]uint32
				for state := 1; state < 256; state++ {
					part := uint64(parts[state])
					if part == 0 {
						continue
					}
					size += part * ((one*costs[state] + zero*costs[256-state]) >> 8) >> 8
					next[s.transitions[state]] += uint32(part * one >> 8)
					next[uint8(-s.transitions[256-state])] += uint32(part * zero >> 8)
				}
				if size < least[k] {
					least[k], table[i][k] = size, uint8(start)
				}
				parts = next
			}
		}
	})
	return table
}

// initialStates calculates the states at the start of a slice. If the first pass has only a small number of decisions for a context,
// the state also uses the decisions of the contexts before it.
//
// Parameters:
//   - contexts: the numbers of decisions for each context.
//   - best: the best states.
//   - keyCount: the number of key frames.
func initialStates(contexts []contextTally, best *stateTable, keyCount float64) []rangecoder.States {
	const sufficient = 200
	states, isDefault := make([]rangecoder.States, len(contexts)), true
	for k := range states[0] {
		zeros, ones, filled := 0.0, 0.0, 0
		p := 0.0 // The probability of a one, from 0 to 256.
		// state returns the best state for the current numbers. Without decisions, the probability does not change.
		state := func() uint8 {
			if zeros+ones != 0 {
				p = 256 * ones / (zeros + ones)
			}
			v := best[min(max(int(math.Round(p)), 1), 255)][int(min((zeros+ones)/keyCount, 255))]
			isDefault = isDefault && v == rangecoder.Middle
			return v
		}
		for c := range contexts {
			t := contexts[c][k]
			p = 128
			if c > 0 && t[0]+t[1] > sufficient || zeros+ones > sufficient {
				for v := state(); filled < c; filled++ {
					states[filled][k] = v
				}
				zeros, ones = 0, 0
			}
			zeros += float64(t[0])
			ones += float64(t[1])
			states[c][k] = state()
		}
	}
	if isDefault {
		return nil
	}
	return states
}

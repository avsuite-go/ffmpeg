// G.723.1 encoder: pulses
// Copyright (c) 2010 Mohamed Naufal Basheer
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

// Ported to Go from libavcodec/g723_1enc.c in FFmpeg 9.1.

package g723

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/celp"
)

// pulseSet is a set of pulses that the encoder compares.
type pulseSet struct {
	score     int32 // A smaller number is better.
	gain      int
	offset    int
	isTrain   bool
	positions [mostPulses]int
	sizes     [mostPulses]int16
}

// searchPulses finds the best pulses of a subframe. The result is the excitation of these pulses.
//
// Parameters:
//   - index: the index of the subframe.
//   - target: the samples that the encoder needs.
//   - response: the response of the filters to one pulse.
func (e *encoder) searchPulses(index int, target, response *[subframe]int16) (excitation [subframe]int16) {
	count, lag := pulseCounts[index], e.lags[index>>1]
	best := pulseSet{score: math.MaxInt32}
	best.improve(target, *response, count)
	if lag < subframe-2 {
		repeated := *response
		repeatPulses(repeated[:], lag)
		candidate := best
		if candidate.improve(target, repeated, count); candidate.score < best.score {
			best = candidate
			best.isTrain = true
		}
	}
	for i, at := range best.positions[:count] {
		excitation[at] = best.sizes[i]
	}
	f := &e.subframes[index]
	f.gain, f.offset, f.isTrain = best.gain, best.offset, best.isTrain
	f.setPulses(&excitation, count)
	if f.isTrain {
		repeatPulses(excitation[:], lag)
	}
	return excitation
}

// setPulses calculates the codes for the positions and for the signs.
//
// Parameters:
//   - excitation: the pulses.
//   - count: the number of pulses.
func (s *subframeFields) setPulses(excitation *[subframe]int16, count int) {
	s.positions, s.signs = 0, 0
	row := mostPulses - count
	for i := 0; i < subframe/2 && row < mostPulses; i++ {
		v := excitation[s.offset+2*i]
		if v == 0 {
			s.positions += combinations[row][i]
			continue
		}
		s.signs <<= 1
		if v < 0 {
			s.signs++
		}
		row++
	}
}

// improve searches for better pulses.
//
// Parameters:
//   - target: the samples that the encoder needs.
//   - response: the response to one pulse, or to a pulse that comes again after each lag.
//   - count: the number of pulses.
func (s *pulseSet) improve(target *[subframe]int16, response [subframe]int16, count int) {
	var half, own [subframe]int16 // own has the similarity of the response and the same response after some samples.
	for i, v := range response {
		half[i] = v >> 1
	}
	shift := 0
	var similarity [subframe]int32 // The similarity of the target and the response at each position.
	for i := range own {
		v := dot(half[i:], half[:])
		if i == 0 {
			shift = 30 - celp.Log2(v)
		}
		own[i] = high(int64(v) << shift)
	}
	for i := range similarity {
		if v := dot(target[i:], response[:]); shift < 4 {
			similarity[i] = v >> (4 - shift)
		} else {
			similarity[i] = celp.ClipInt32(int64(v) << (shift - 4))
		}
	}

	for offset := range 2 {
		first, largest := 0, int32(0)
		for i := offset; i < subframe; i += 2 {
			if v := max(similarity[i], -similarity[i]); v >= largest {
				first, largest = i, v
			}
		}
		// Find the gain for the largest pulse, and then try the gains around it.
		gain, smallest := len(pulseGains)-2, int32(1<<30)
		for i := gain; i >= 2; i-- {
			difference := celp.ClipInt32(int64(pulseGains[i])*int64(own[0])<<1) - largest
			if difference = max(difference, -difference); difference < smallest {
				smallest, gain = difference, i
			}
		}
		for i := gain - 2; i < gain+2; i++ {
			candidate := pulseSet{gain: i, offset: offset}
			candidate.place(similarity, &own, first, count)
			if candidate.score = candidate.measure(target, &response, count); candidate.score < s.score {
				*s = candidate
			}
		}
	}
}

// place selects the positions of the pulses. Each new pulse is at the largest part of the rest.
//
// Parameters:
//   - rest: the similarity of the target and the response at each position.
//   - own: refer to [pulseSet.improve].
//   - first: the position of the first pulse.
//   - count: the number of pulses.
func (s *pulseSet) place(rest [subframe]int32, own *[subframe]int16, first, count int) {
	var isUsed [subframe]bool
	at := first
	for i := range count {
		if i > 0 {
			last, size := at, int64(s.sizes[i-1])*2
			largest := int32(math.MinInt32)
			for j := s.offset; j < subframe; j += 2 {
				if isUsed[j] {
					continue
				}
				rest[j] -= celp.ClipInt32(int64(own[max(j-last, last-j)]) * size)
				if v := max(rest[j], -rest[j]); v > largest {
					at, largest = j, v
				}
			}
		}
		isUsed[at] = true
		if s.positions[i], s.sizes[i] = at, pulseGains[s.gain]; rest[at] < 0 {
			s.sizes[i] = -s.sizes[i]
		}
	}
}

// measure returns the difference of the target and the sound of the pulses, without the energy of the target.
//
// Parameters:
//   - target: the samples that the encoder needs.
//   - response: the response to one pulse.
//   - count: the number of pulses.
func (s *pulseSet) measure(target, response *[subframe]int16, count int) (score int32) {
	// The order of the positions is important, because each step limits the result.
	var sizes [subframe]int16
	for i, at := range s.positions[:count] {
		sizes[at] = s.sizes[i]
	}
	var sound [subframe]int32
	for at := s.offset; at < subframe; at += 2 {
		if size := int64(sizes[at]) * 2; size != 0 {
			for i, v := range response[:subframe-at] {
				sound[at+i] = add(sound[at+i], celp.ClipInt32(size*int64(v)))
			}
		}
	}
	for i, v := range sound {
		v := int64(int16(v >> 14))
		score = celp.ClipInt32(int64(score) - int64(celp.ClipInt32(int64(target[i])*v*2)))
		score = celp.ClipInt32(int64(score) + v*v)
	}
	return score
}

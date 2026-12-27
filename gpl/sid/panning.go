// Positions of the sound chips between the speakers
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2000-2004 Simon White
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from PSID.cpp and simpleMixer.cpp in libsidplayfp 3.2.0.

package sid

import "math"

// pan is the position of a sound chip.
type pan uint8

const (
	center pan = iota
	left
	right
)

// panLayout is the sequence of the positions.
type panLayout uint8

const (
	layoutSides       panLayout = iota // Left, right.
	layoutThree                        // Left, center, right.
	layoutCenterFirst                  // The chips in the center, and then left, right.
	layoutCenter                       // All chips in the center.
)

// panMode is a change of the sequence.
type panMode uint8

const (
	modeDirect  panMode = iota
	modeReverse         // The left side and the right side change places.
	modeGroup           // Chips with the same position are together in small groups.
	modeSpread          // All chips with the same position are together.
)

// repeat adds a position some times to a list.
//
// Parameters:
//   - pans: the list.
//   - position: the position.
//   - count: the number of chips.
func repeat(pans []pan, position pan, count int) []pan {
	for range count {
		pans = append(pans, position)
	}
	return pans
}

// arrange calculates the positions of the sound chips.
//
// Parameters:
//   - count: the number of chips.
//   - layout: the sequence.
//   - mode: the change of the sequence.
func arrange(count int, layout panLayout, mode panMode) []pan {
	if count < 2 || layout == layoutCenter {
		return make([]pan, count)
	}
	sides := count / 3 // The number of chips on each side if some chips are in the center.
	centers := count - 2*sides
	pans := make([]pan, 0, count)
	switch mode {
	case modeDirect, modeReverse:
		return arrangeAlternating(count, centers, layout, mode == modeReverse)
	case modeSpread:
		switch layout {
		case layoutSides:
			return repeat(repeat(pans, left, (count+1)/2), right, count/2)
		case layoutThree:
			return repeat(repeat(repeat(pans, left, sides), center, centers), right, sides)
		}
		return repeat(repeat(repeat(pans, center, centers), left, sides), right, sides)
	}
	// The mode is modeGroup.
	switch layout {
	case layoutSides:
		size := min(count-1, 2)
		for len(pans) < count {
			pans = repeat(repeat(pans, left, size), right, size)
		}
		return pans[:count]
	case layoutThree:
		const mostTogether, firstPart = 9, 6
		part := count
		if count > mostTogether {
			part = firstPart
		}
		for len(pans) < count {
			sides := (part + 1) / 3
			pans = repeat(repeat(repeat(pans, left, sides), center, part-2*sides), right, sides)
			part = count - part
		}
		return pans
	}
	pans = repeat(pans, center, centers)
	size := 2
	if sides%2 != 0 {
		size = min(sides, 3)
	}
	for ; sides > 0; size = 2 {
		pans = repeat(repeat(pans, left, size), right, size)
		sides -= size
	}
	return pans
}

// arrangeAlternating calculates the positions if they change from one chip to the next one.
//
// Parameters:
//   - count: the number of chips.
//   - centers: the number of chips in the center for layoutCenterFirst.
//   - layout: the sequence.
//   - isReverse: the left side and the right side change places.
func arrangeAlternating(count, centers int, layout panLayout, isReverse bool) []pan {
	cycle := []pan{left, right}
	if layout == layoutThree {
		cycle = []pan{left, center, right}
	}
	if isReverse {
		first, last := 0, len(cycle)-1
		cycle[first], cycle[last] = cycle[last], cycle[first]
	}
	var pans []pan
	if layout == layoutCenterFirst && !isReverse {
		pans = repeat(pans, center, centers)
	}
	end := count
	if layout == layoutCenterFirst && isReverse {
		end -= centers // The chips in the center are the last chips.
	}
	for i := 0; len(pans) < end; i++ {
		pans = append(pans, cycle[i%len(cycle)])
	}
	return repeat(pans, center, count-end)
}

// mixer combines the samples of the sound chips to the samples of the speakers.
type mixer struct {
	gains [][]float64 // The gain of each chip for each speaker.
	total []int32     // The gain for the sum. The unit is 1/gainUnit.
}

const gainUnit = 1 << 16

// newMixer creates a mixer. It has one output for one chip, and two outputs for more chips.
//
// Parameters:
//   - chips: the number of chips.
//   - pans: the positions of the chips, or nil.
func newMixer(chips int, pans []pan) *mixer {
	switch {
	case chips == 1:
		return &mixer{gains: [][]float64{{1}}, total: []int32{gainUnit}}
	case pans == nil && chips <= 3:
		gain := []int32{int32(gainUnit / math.Sqrt(float64(chips)))}
		m := &mixer{total: append(gain, gain[0])}
		if chips == 2 {
			m.gains = [][]float64{{1, 0.5}, {0.5, 1}}
		} else {
			m.gains = [][]float64{{1, 1, 0.5}, {0.5, 1, 1}}
		}
		return m
	}
	m := &mixer{gains: [][]float64{make([]float64, chips), make([]float64, chips)}, total: make([]int32, 2)}
	for side, absent := range []pan{right, left} {
		count := int32(0)
		for i := range chips {
			if pans == nil || pans[i] != absent {
				m.gains[side][i] = 1
				count++
			}
		}
		m.total[side] = gainUnit / max(count, 1)
	}
	return m
}

// mix writes the samples of the speakers.
//
// Parameters:
//   - out: the samples as bytes, with the lowest byte first. The samples of the speakers alternate.
//   - chips: the samples of each chip. All chips have the same number.
func (m *mixer) mix(out []uint8, chips [][]int16) {
	for i := range chips[0] {
		for side, gains := range m.gains {
			sum := 0.0
			for chip, samples := range chips {
				sum += float64(float64(samples[i]) * gains[chip])
			}
			// The product is exact, because the sum has at most one bit after the point.
			value := int16(sum * float64(m.total[side]) / gainUnit)
			position := 2 * (len(m.gains)*i + side)
			out[position], out[position+1] = uint8(value), uint8(value>>8)
		}
	}
}

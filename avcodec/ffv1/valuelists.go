// Lists of values for the FFV1 encoder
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
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// valueLists replaces the samples of a slice with their positions in a sorted list of all values that the slice uses. Pictures with
// floating-point numbers use only a small part of the possible values.
type valueLists struct {
	indexes [mostPlanes][]uint16 // For samples with 16 bits: the position for each value.
	pixels  [mostPlanes][]uint32 // For samples with 32 bits: the position for each pixel.
	sorted  []uint64             // The values of a plane in the upper 32 bits, and the numbers of the pixels.
	search  *multiplierSearch
}

// replace replaces a row of samples.
//
// Parameters:
//   - rows: the samples of each plane.
//   - start: the number of the first pixel in the slice.
func (l *valueLists) replace(rows *[mostPlanes][]int32, start int) {
	for i, row := range rows {
		if l.pixels[i] != nil {
			for x, v := range l.pixels[i][start:][:len(row)] {
				row[x] = int32(v)
			}
			continue
		}
		for x, v := range row {
			row[x] = int32(l.indexes[i][uint16(v)])
		}
	}
}

// writeLists writes the list of values for each plane. Refer to [slice.readMaps].
//
// Parameters:
//   - f: the frame.
func (s *sliceEncoder) writeLists(f *avutil.Frame) {
	if s.depth == 32 {
		s.writeLargeLists(f)
		return
	}
	var used [mostPlanes]*[1 << 16]uint16 // Has a one for each value that the slice uses.
	start := func(plane int) {
		if s.lists.indexes[plane] == nil {
			s.lists.indexes[plane] = make([]uint16, 1<<16)
		}
		clear(s.lists.indexes[plane])
		used[plane] = (*[1 << 16]uint16)(s.lists.indexes[plane])
	}
	if s.colors == colorYUV {
		for _, p := range s.parts() {
			start(p.mapping)
			for y := range p.height {
				row := avutil.View[uint16](picture.Row(f, p.index, p.y+y))[p.x:]
				for x := range p.width {
					used[p.mapping][row[x*p.step]] = 1
				}
			}
		}
	} else {
		for y := range s.height {
			s.readColors(f, y, false)
			for i, row := range s.pixels {
				if y == 0 && row != nil {
					start(i)
				}
				for _, v := range row {
					used[i][uint16(v)] = 1
				}
			}
		}
	}
	for i, list := range used {
		if list != nil {
			s.counts[i] = s.writeList(list)
		}
	}
}

// writeList writes the list for samples with 16 bits. It returns the number of values.
//
// Parameters:
//   - used: has a one for each value that the slice uses. The function replaces it with the position in the list.
func (s *sliceEncoder) writeList(used *[1 << 16]uint16) int {
	const sign = 1 << 15
	flip := 0
	if s.mapping == 2 {
		flip = sign - 1
	}
	first := rangecoder.NewStates()
	s.coder.Number(&first, 0, false) // The list has no multipliers.
	states := [2]rangecoder.States{rangecoder.NewStates(), rangecoder.NewStates()}
	count, run, last := 0, int32(0), uint16(0)
	for i := range used {
		value := i
		if i&sign == 0 {
			value ^= flip
		}
		isUsed := used[value]
		used[value] = uint16(count)
		if count += int(isUsed); isUsed == last {
			run++
			continue
		}
		if s.coder.Number(&states[last], run, false); run == 0 {
			last = isUsed
		}
		run = 0
	}
	if run != 0 {
		s.coder.Number(&states[last], run, false)
	}
	return count
}

// These are the limits for the search of the multipliers.
const (
	mostCountBits      = 10 // The base-2 logarithm of the largest number of multipliers.
	mostMultiplierBits = 22 // The base-2 logarithm of the largest multiplier.
)

// multiplierSearch finds the multipliers for the values with 32 bits. Such a list has parts of the same size. In each part, the
// distances between the values are about a multiple of the multiplier. Thus the numbers in the stream are smaller.
type multiplierSearch struct {
	method
	multipliers [mostCountBits + 1][1<<mostCountBits + 1]int32 // For each number of parts. The values are negative.
	current     [1<<mostCountBits + 1]int32                    // The multipliers become positive when they are in the stream.
	scores      [1<<mostCountBits + 1][mostMultiplierBits + 1]float32
}

// method tells how to search.
type method struct {
	mostCount, countStep int  // The base-2 logarithm of the largest number of parts, and the distance between two attempts.
	most, step           int  // The same for the multipliers.
	compares             bool // Write the list with each number of parts to compare the sizes.
	hasStairs            bool // Also use the multipliers of numbers that came from numbers with 16 bits.
	isFast               bool // Use the bits of a floating-point number instead of a logarithm.
}

// methods has the method for each effort.
var methods = [...]method{
	{mostCount: 1, countStep: 1, most: 1, step: 1, isFast: true},
	{mostCount: 1, countStep: 1, most: 8, step: 8, isFast: true},
	{mostCount: 1, countStep: 1, most: 8, step: 1, isFast: true},
	{mostCount: 9, countStep: 9, most: 9, step: 1, compares: true, hasStairs: true, isFast: true},
	{mostCount: 9, countStep: 9, most: 22, step: 1, compares: true},
	{mostCount: 10, countStep: 1, most: 22, step: 1, compares: true},
}

// writeLargeLists writes the lists for samples with 32 bits.
//
// Parameters:
//   - f: the frame.
func (s *sliceEncoder) writeLargeLists(f *avutil.Frame) {
	l := &s.lists
	count := s.width * s.height
	if l.search == nil {
		l.search = &multiplierSearch{method: methods[s.effort]}
		l.sorted = make([]uint64, count)
	}
	planes := 3
	if s.hasAlpha {
		planes++
	}
	for i := range planes {
		if l.pixels[i] == nil {
			l.pixels[i] = make([]uint32, count)
		}
		flip := uint32(0)
		if s.mapping == 2 && i < 3 {
			flip = 1<<31 - 1
		}
		for y := range s.height {
			row := avutil.View[uint32](picture.Row(f, i, s.y+y))[s.x:][:s.width]
			for x, v := range row {
				if v>>31 == 0 {
					v ^= flip
				}
				at := y*s.width + x
				l.sorted[at] = uint64(v)<<32 | uint64(at)
			}
		}
		slices.Sort(l.sorted)
		s.counts[i] = l.search.write(&s.coder, l.sorted, l.pixels[i])
	}
}

// write writes a list. It returns the number of values.
//
// Parameters:
//   - w: gets the numbers.
//   - sorted: refer to [valueLists].
//   - positions: gets the position in the list for each pixel.
func (m *multiplierSearch) write(w *rangecoder.Encoder, sorted []uint64, positions []uint32) int {
	best, least := 0, float32(0)
	for bits := 0; bits <= m.mostCount; bits += m.countStep {
		score := m.selectMultipliers(sorted, bits)
		if m.compares {
			attempt := *w
			m.writeValues(&attempt, sorted, bits, nil)
			score = float32(attempt.Bits())
		}
		if bits == 0 || score < least {
			best, least = bits, score
		}
	}
	return m.writeValues(w, sorted, best, positions)
}

// stair returns the multiplier for numbers that came from floating-point numbers with 16 bits. There are 512 parts.
//
// Parameters:
//   - part: the number of the part.
func stair(part int) int32 {
	const first, count = 0x378 / 8, 24 // These parts have the numbers that are very small in the format with 16 bits.
	if part >= first && part < first+count {
		return 0x800080 >> (part - first)
	}
	return 1
}

// selectMultipliers selects the best multiplier for each part. It returns a number for the comparison with other numbers of parts.
//
// Parameters:
//   - sorted: the values.
//   - bits: the base-2 logarithm of the number of parts.
func (m *multiplierSearch) selectMultipliers(sorted []uint64, bits int) float32 {
	const stairBits = 9
	clear(m.scores[:])
	hasStairs := m.hasStairs && bits == stairBits
	// multiplier returns a multiplier.
	multiplier := func(i, part int) int32 {
		if hasStairs && i == m.most {
			return stair(part)
		}
		return int32(int64(0x10001) << i >> 16)
	}
	last, lastPart := int64(-1), -1
	for _, v := range sorted {
		value := int64(v >> 32)
		part := int((value + 1) << bits >> 32)
		if value != last {
			scores := &m.scores[(last+1)<<bits>>32]
			for i := 0; i <= m.most; i += m.step {
				factor := int32(1)
				if last >= 0 {
					factor = multiplier(i, part)
				}
				scores[i] += m.score(value-last, int64(factor), bits > 0, part != lastPart)
			}
		}
		last, lastPart = value, part
	}

	total := float32(2 * bits)
	if m.isFast {
		total = float32(math.Float32bits(float32(int(1) << (2 * bits))))
	}
	list := m.multipliers[bits][:1<<bits+1]
	for part := range list[:1<<bits] {
		best, scores := 0, &m.scores[part]
		for i := 0; i <= m.most; i += m.step {
			if scores[i] < scores[best] {
				best = i
			}
		}
		list[part] = -multiplier(best, part)
		total += scores[best]
	}
	list[1<<bits] = 1
	return total
}

// score returns the approximate size of a distance between two values.
//
// Parameters:
//   - distance: the distance.
//   - factor: the multiplier.
//   - hasParts: whether there is more than one part.
//   - isFirst: whether the value is the first one in its part.
func (m *multiplierSearch) score(distance, factor int64, hasParts, isFirst bool) float32 {
	steps := max((distance+factor/2)/factor, 1)
	score := float32(1)
	if factor > 1 {
		rest := distance - steps*factor
		score = float32(max(rest, -rest) + 1)
		if hasParts {
			score = float32(score * score)
		}
	}
	score = float32(score * float32(steps))
	score = float32(score * score)
	if isFirst {
		score = float32(score * float32(factor))
	}
	if m.isFast {
		return float32(math.Float32bits(score))
	}
	return float32(math.Log2(float64(score)))
}

// writeValues writes the multipliers and the values. It returns the number of values. Refer to [slice.readMap].
//
// The list has runs of values that the samples do not use, and runs of values that they use. The size of a run with used values
// comes before its values. Thus the function goes through such a run two times: first it finds the size, and then it writes the
// values.
//
// Parameters:
//   - w: gets the numbers.
//   - sorted: refer to [valueLists].
//   - bits: the base-2 logarithm of the number of parts.
//   - positions: gets the position in the list for each pixel. It can be nil.
func (m *multiplierSearch) writeValues(w *rangecoder.Encoder, sorted []uint64, bits int, positions []uint32) int {
	const end = 1 << 32
	list := m.current[:1<<bits+1]
	copy(list, m.multipliers[bits][:])
	first := rangecoder.NewStates()
	w.Number(&first, 1<<bits, false)
	var states [2][3]rangecoder.States // The states for runs, corrections and multipliers.
	for i := range states {
		for k := range states[i] {
			states[i][k].Reset()
		}
	}
	// cursor is a position in the values.
	type cursor struct {
		i    int
		last int64 // The value before the position.
		part int   // The part of the multiplier for the next distance, or -1.
	}
	at, runStart := cursor{last: -1, part: -1}, cursor{}
	isUsed, run, writesRun, position := 0, int32(0), false, -1
	for ; at.i <= len(sorted); at.i++ {
		multiplier := int64(1)
		if at.part >= 0 {
			multiplier = int64(max(list[at.part], -list[at.part]))
		}
		var value int64
		if at.i < len(sorted) {
			value = int64(sorted[at.i] >> 32)
		} else if at.last == end-1 && (run == 0 || writesRun) {
			break
		} else { // Add values after the last possible one to end the runs.
			value = at.last + (end-at.last+multiplier-1)/multiplier*multiplier + int64(isUsed)*multiplier
		}
		if value != at.last {
			distance := value - at.last
			steps := max(1, (distance+multiplier/2)/multiplier)
			correction := int32(distance - steps*multiplier)
			if isUsed != 0 {
				if run == 0 {
					runStart = cursor{at.i - 1, at.last, at.part}
				}
				if steps != 1 { // This is the end of the run.
					if writesRun {
						if run == 0 {
							isUsed = 0
						}
						at.i--
						at.last += multiplier
					} else {
						w.Number(&states[isUsed][0], run, false)
						at = runStart
					}
					writesRun, run = !writesRun, 0
					continue
				}
				if writesRun && multiplier > 1 {
					w.Number(&states[isUsed][1], correction, true)
				}
				run++
			} else {
				w.Number(&states[0][0], int32(steps-1), false)
				if multiplier > 1 {
					w.Number(&states[0][1], correction, true)
				}
				if steps == 1 {
					isUsed = 1
				}
			}
			at.last, at.part = value, int((value+1)<<bits>>32)
			if run == 0 || writesRun {
				if list[at.part] < 0 {
					list[at.part] = -list[at.part]
					w.Number(&states[0][2], list[at.part], false)
				}
				if at.i < len(sorted) {
					position++
				}
			}
		}
		if (run == 0 || writesRun) && positions != nil && at.i < len(sorted) {
			positions[uint32(sorted[at.i])] = uint32(position)
		}
	}
	return position + 1
}

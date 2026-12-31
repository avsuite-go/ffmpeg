// Quantizer and codes of the DV encoder
// Copyright (c) 2002 Fabrice Bellard
// Copyright (c) 2004 Roman Shaposhnik
// Copyright (c) 2006 Daniel Maas <dmaas@maasdigital.com>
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

// Ported to Go from libavcodec/dvenc.c and libavcodec/dv_tablegen.h in FFmpeg 9.1.

package dv

import (
	"sync"

	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// These are the factors for the coefficients. They are approximately the inverse of the weights of the decoder.
var (
	inverseWeights = [64]int32{
		131072, 257107, 257107, 242189, 252167, 242189, 235923, 237536, 237536, 235923, 229376, 231390, 223754, 231390, 229376, 222935,
		224969, 217965, 217965, 224969, 222935, 200636, 218652, 211916, 212325, 211916, 218652, 200636, 188995, 196781, 205965, 206433,
		206433, 205965, 196781, 188995, 185364, 185364, 200636, 200704, 200636, 185364, 185364, 174609, 180568, 195068, 195068, 180568,
		174609, 170091, 175557, 189591, 175557, 170091, 165371, 170627, 170627, 165371, 160727, 153560, 160727, 144651, 144651, 136258,
	}
	inverseFieldWeights = [64]int32{
		131072, 262144, 257107, 257107, 242189, 242189, 242189, 242189, 237536, 237536, 229376, 229376, 200636, 200636, 224973, 224973,
		223754, 223754, 235923, 235923, 229376, 229376, 217965, 217965, 211916, 211916, 196781, 196781, 185364, 185364, 206433, 206433,
		211916, 211916, 222935, 222935, 200636, 200636, 205964, 205964, 200704, 200704, 180568, 180568, 175557, 175557, 195068, 195068,
		185364, 185364, 188995, 188995, 174606, 174606, 175557, 175557, 170627, 170627, 153560, 153560, 165371, 165371, 144651, 144651,
	}
)

// highWeights returns the factors for the coefficients with high resolution.
//
// Parameters:
//   - weights: the weights of the decoder.
func highWeights(weights *[64]uint32) *[64]int32 {
	var factors [64]int32
	for i, w := range weights {
		factors[i] = int32((1<<20 + w/2) / w)
	}
	return &factors
}

const (
	largestLevel = 255 // The largest absolute value of a coefficient.
	endCode      = 6
	endSize      = 4
)

// levelCodes has the codes for all pairs of a number of zeros and the absolute level after them. The last bit of a code is the sign.
type levelCodes struct {
	codes [64][largestLevel + 1]uint32
	sizes [64][largestLevel + 1]uint8
}

// newLevelCodes returns the codes. If a pair has no code, the result has a code for the zeros and one for the level.
var newLevelCodes = sync.OnceValue(func() *levelCodes {
	c := new(levelCodes)
	// The decoder has the codes in ascending order. The shortest code of a pair is before the others.
	code := uint32(0)
	eachCode(func(length int8, run, level int) {
		current := code >> uint(32-length)
		code += 1 << uint(32-length)
		if run < len(c.codes) && c.sizes[run][level] == 0 {
			if level != 0 {
				current, length = current<<1, length+1
			}
			c.codes[run][level], c.sizes[run][level] = current, uint8(length)
		}
	})
	for run := 1; run < len(c.codes); run++ {
		for level := 1; level <= largestLevel; level++ {
			if c.sizes[run][level] == 0 {
				c.codes[run][level] = c.codes[0][level] | c.codes[run-1][0]<<c.sizes[0][level]
				c.sizes[run][level] = c.sizes[run-1][0] + c.sizes[0][level]
			}
		}
	}
	return c
})

// size returns the number of bits of a code.
//
// Parameters:
//   - before, at: the positions of the previous coefficient and of this one.
//   - level: the absolute level.
func (c *levelCodes) size(before, at int, level int16) int {
	return int(c.sizes[(at-before-1)&63][uint8(level)])
}

// codedBlock has the coefficients of a block. The coefficients that are not zero make a list, because the encoder removes more of them
// for each larger step of the quantizer.
type codedBlock struct {
	levels    [64]int16 // The absolute levels in the sequence of the codes. The first one is the mean value and has a sign.
	next      [64]uint8 // The position of the next coefficient of the list. It is 64 after the last one.
	signs     [64]uint8
	sizes     [classes]int     // The number of bits of each area.
	steps     [classes]uint8   // The number of times that the encoder divided each area by two.
	before    [classes + 1]int // The position of the last coefficient before each area.
	class     int
	hasFields bool

	// These are for blocks with high resolution. There, the quantizer always starts with the original levels.
	weighted      [64]int16
	quantizer     int // The quantizer and the class of the field levels, as a number of the table levelSteps. Zero if there is none.
	smallestLevel int // The number of the smallest step that gives correct levels.

	at          int // The position of the last coefficient that the encoder wrote.
	pending     uint32
	pendingSize int
}

// reset removes the state of the bitstream.
func (b *codedBlock) reset() { b.at, b.pending, b.pendingSize, b.steps = 0, 0, 0, [classes]uint8{} }

// prepare weights the coefficients for standard resolution, and selects the class of the block.
//
// Parameters:
//   - b: gets the result.
//   - values: the coefficients.
//   - deadZone: the function removes the coefficients that are not larger.
//   - codes: the codes for the coefficients.
//   - bias: the function adds it to the class.
func (b *codedBlock) prepare(values *blocks.Block, deadZone int32, codes *levelCodes, bias int) {
	const (
		shift     = 22 // The scale of the weights, of the transform and of the coefficients in the format.
		usual     = 2  // The class of most blocks that are not empty. The class 3 is for blocks with large levels, and divides them by two.
		lastClass = 3
	)
	order, factors := &blocks.Zigzag, &inverseWeights
	if b.hasFields {
		order, factors = &fieldOrder, &inverseFieldWeights
	}
	b.reset()
	b.levels[0] = values[0]
	largest, previous, i := int16(0), 0, 1
	for area, end := range areaEnds {
		b.before[area] = previous
		size := endSize / classes
		for ; i < end; i++ {
			v := int32(values[order[i&63]&63])
			sign := v >> 31
			v = v ^ sign - sign
			if v <= deadZone {
				continue
			}
			level := int16((v*factors[i&63] + 1<<(shift-1)) >> shift)
			if level == 0 {
				continue
			}
			b.signs[i&63], b.levels[i&63] = uint8(sign&1), level
			largest = max(largest, level)
			size += codes.size(previous, i, level)
			b.next[previous&63], previous = uint8(i), i
		}
		b.sizes[area] = size
	}
	b.next[previous&63] = uint8(len(b.levels))
	switch {
	case largest == 0:
		b.class = bias
	case largest > largestLevel:
		b.class = lastClass
	default:
		b.class = usual + bias
	}
	if b.class == lastClass {
		b.halveAll(codes)
	}
}

// halveAll divides all levels by two.
//
// Parameters:
//   - codes: the codes for the coefficients.
func (b *codedBlock) halveAll(codes *levelCodes) {
	previous, i := 0, int(b.next[0])
	for area, end := range areaEnds {
		b.before[area] = previous
		size := endSize / classes
		for ; i < end; i = int(b.next[i&63]) {
			if b.levels[i&63] >>= 1; b.levels[i&63] != 0 {
				size += codes.size(previous, i, b.levels[i&63])
				b.next[previous&63], previous = uint8(i), i
			}
		}
		b.sizes[area] = size
	}
	b.next[previous&63] = uint8(len(b.levels))
}

// halve divides the levels of one area by two.
//
// Parameters:
//   - area: the number of the area.
//   - codes: the codes for the coefficients.
func (b *codedBlock) halve(area int, codes *levelCodes) {
	b.steps[area]++
	previous, end, size := b.before[area], areaEnds[area], endSize/classes
	for i := int(b.next[previous&63]); i < end; i = int(b.next[i&63]) {
		if b.levels[i&63] >>= 1; b.levels[i&63] != 0 {
			size += codes.size(previous, i, b.levels[i&63])
			previous = i
			continue
		}
		next := int(b.next[i&63])
		if next >= end && next < len(b.levels) {
			// The next coefficient is in a different area. The number of zeros before it is now larger.
			other := area + 1
			for ; next >= areaEnds[other]; other++ {
				b.before[other] = previous
			}
			level := b.levels[next&63]
			b.sizes[other] += codes.size(previous, next, level) - codes.size(i, next, level)
			b.before[other] = previous
		}
		b.next[previous&63] = uint8(next)
	}
	b.sizes[area], b.before[area+1] = size, previous
}

// size returns the number of bits of the block.
func (b *codedBlock) size() int { return b.sizes[0] + b.sizes[1] + b.sizes[2] + b.sizes[3] }

// removeSmall removes all levels that are smaller than a limit.
//
// Parameters:
//   - limit: the smallest level that remains.
//   - codes: the codes for the coefficients.
//
// It returns the number of bits without the code for the end of the block.
func (b *codedBlock) removeSmall(limit int, codes *levelCodes) (size int) {
	previous := b.before[0]
	for i := int(b.next[previous&63]); i < len(b.levels); i = int(b.next[i&63]) {
		if level := b.levels[i&63]; int(level) < limit {
			b.next[previous&63] = b.next[i&63]
		} else {
			size += codes.size(previous, i, level)
			previous = i
		}
	}
	return size
}

// write writes the codes of the block until the end of the block or of the space.
//
// Parameters:
//   - cells: get the bits.
//   - codes: the codes for the coefficients.
//
// It returns the number of cells that are full. If there is no more space, this does not include the last cell.
func (b *codedBlock) write(cells []cell, codes *levelCodes) (full int) {
	code, size := b.pending, b.pendingSize
	b.pending, b.pendingSize = 0, 0
	c := &cells[0]
	for {
		for size > c.size-c.used {
			if left := c.size - c.used; left != 0 {
				size -= left
				c.add(left, code>>uint(size))
				code &= 1<<uint(size) - 1
			}
			if full+1 == len(cells) {
				b.pending, b.pendingSize = code, size
				return full
			}
			full++
			c = &cells[full]
		}
		c.add(size, code)
		if b.at >= len(b.levels) {
			return full
		}
		previous := b.at
		if b.at = int(b.next[previous&63]); b.at >= len(b.levels) {
			code, size = endCode, endSize
			continue
		}
		run, level := (b.at-previous-1)&63, uint8(b.levels[b.at&63])
		code, size = codes.codes[run][level]|uint32(b.signs[b.at&63]), int(codes.sizes[run][level])
	}
}

// quantize selects the quantizers for standard resolution.
func (w *segmentWriter) quantize() {
	const (
		budget = (100*4 + 68*2) * segmentSize // The number of bits for the coefficients.
		finest = 15
	)
	list := w.blocks[:segmentSize*w.profile.Blocks]
	size := 0
	for i := range list {
		size += list[i].size()
	}
	for m := range w.quantizers {
		w.quantizers[m] = finest
	}
	if size <= budget {
		return
	}
	sizes := [segmentSize]int{1 << 24, 1 << 24, 1 << 24, 1 << 24, 1 << 24} // They are too large until the first step is complete.
	for q := finest - 1; q >= 0; q-- {
		for m := range segmentSize {
			w.quantizers[m], sizes[m] = q, 0
			group := w.list(m)
			for i := range group {
				b := &group[i]
				for area, shift := range quantizerShifts[q+classQuantizers[b.class]] {
					if b.steps[area] != shift {
						b.halve(area, w.codes)
					}
				}
				sizes[m] += b.size()
			}
			if sizes[0]+sizes[1]+sizes[2]+sizes[3]+sizes[4] <= budget {
				return
			}
		}
	}
	// The largest steps are not sufficient, thus remove the smallest levels.
	size = budget + 1
	for limit := 2; size > budget; limit *= 2 {
		size = len(list) * endSize
		for i := range list {
			size += list[i].removeSmall(limit, w.codes)
		}
	}
}

// levelSteps has the quantizers and the classes for high resolution. The steps are in ascending order.
var levelSteps = [...]struct{ quantizer, class uint8 }{
	{1, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 0}, {5, 0}, {6, 0}, {7, 0}, {8, 0}, {5, 1}, {6, 1}, {7, 1}, {9, 0}, {10, 0}, {11, 0}, {12, 0},
	{13, 0}, {14, 0}, {9, 1}, {10, 1}, {11, 1}, {12, 1}, {13, 1}, {15, 0}, {14, 1}, {9, 2}, {10, 2}, {11, 2}, {12, 2}, {13, 2}, {15, 3},
}

// prepareHigh weights the coefficients for high resolution.
//
// Parameters:
//   - values: the coefficients.
//   - factors: the factors for them.
func (b *codedBlock) prepareHigh(values *blocks.Block, factors *[64]int32) {
	const shift, round = 18, 1<<12 + 1<<17
	b.reset()
	b.quantizer = 0
	largest := int32(0)
	for i, at := range &blocks.Zigzag {
		v := int32(values[at&63])
		sign := v >> 31
		b.signs[i] = uint8(sign & 1)
		v = ((v^sign-sign)*factors[i] + round) >> shift
		b.weighted[i] = int16(v)
		largest = max(largest, v)
	}
	b.levels[0] = values[0]
	b.smallestLevel = int(largest+256) >> 8
}

// quantizeHigh calculates the levels for high resolution.
//
// Parameters:
//   - step: the number of the quantizer in the table levelSteps.
//   - codes: the codes for the coefficients.
//
// It returns the number of bits.
func (b *codedBlock) quantizeHigh(step int, codes *levelCodes) int {
	const scale, round = 16, 1<<10 + 1<<15 // The first part of the number for rounding corrects the errors of the factors.
	if b.quantizer == step {
		return b.sizes[0]
	}
	s := levelSteps[step]
	b.quantizer, b.class = step, int(s.class)
	size, divisor := highSteps[s.quantizer], uint(scale+s.class)
	factor := (1<<scale + size/2) / size
	bits, previous := endSize, 0
	for i := 1; i < len(b.weighted); i++ {
		level := (uint32(b.weighted[i])*factor + round) >> divisor
		if level == 0 {
			continue
		}
		b.levels[i] = int16(min(level, largestLevel))
		bits += codes.size(previous, i, b.levels[i])
		b.next[previous&63], previous = uint8(i), i
	}
	b.next[previous&63] = uint8(len(b.levels))
	b.sizes[0] = bits
	return bits
}

// quantizeHigh selects the quantizers for high resolution.
func (w *segmentWriter) quantizeHigh() {
	const (
		budget  = (68*6 + 52*2) * segmentSize // The number of bits for the coefficients.
		stride  = 4                           // The change of the number of a step. A smaller value has a better quality, but it is slow.
		largest = len(levelSteps) - 1
	)
	var (
		smallest, steps, sizes [segmentSize]int
		known                  [segmentSize][len(levelSteps)]int // The sizes for the steps that the function already tried.
	)
	// try sets the step of a macroblock.
	try := func(m, step int) {
		steps[m] = step
		if known[m][step] == 0 {
			group := w.list(m)
			for i := range group {
				known[m][step] += group[i].quantizeHigh(step, w.codes)
			}
		}
		sizes[m] = known[m][step]
	}
	total := func() int { return sizes[0] + sizes[1] + sizes[2] + sizes[3] + sizes[4] }
	for m := range segmentSize {
		smallest[m] = 1
		group := w.list(m)
		for i := range group {
			smallest[m] = max(smallest[m], group[i].smallestLevel)
		}
		try(m, smallest[m])
	}

	at := sizes[0] % segmentSize // The first macroblock is approximately random.
	for complete := 0; total() > budget && complete < segmentSize; {
		// Increase the step of the macroblock with the smallest one.
		for m := range steps {
			if steps[m] < steps[at] {
				at = m
			}
		}
		step := steps[at] + stride
		if step > largest {
			step = largest
			complete++
		}
		try(at, step)
		at = (at + 1) % segmentSize
	}

	for m := range segmentSize {
		w.quantizers[m] = int(levelSteps[steps[m]].quantizer)
		group := w.list(m)
		for i := range group {
			group[i].quantizeHigh(steps[m], w.codes)
		}
	}
}

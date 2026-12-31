// The coefficients of Snow
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snowdec.c and libavcodec/snow.c in FFmpeg 9.1.

package snow

import (
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

const (
	scaleSteps    = 32   // The number of steps that make a factor two times larger.
	scaleShift    = 11   // The number of bits after the point in a factor.
	largestScale  = 16   // The number of times that a factor can become two times larger.
	losslessScale = -128 // The coefficients are not divided.
)

// coefficient is a coefficient that is not zero.
type coefficient struct {
	x int // The column, or a number that is larger than each column at the end of a row.
	v int // The lowest bit is the sign, and the other bits are the size.
}

// band has the coefficients of one level and one direction.
type band struct {
	width, height int
	start, stride int // The positions in the plane.
	scale         int
	list          []coefficient
	parent        *band // The band of the previous level with the same direction, or nil.
	states        bandStates
}

// bandStates has the states of the range decoder for a band.
type bandStates struct {
	flags   [32]uint8 // For decisions that a coefficient is zero, and for the signs.
	runs    rangecoder.States
	lengths rangecoder.States     // For the number of runs.
	sizes   [32]rangecoder.States // One group for each context.
}

// reset gives all states their initial values.
func (s *bandStates) reset() {
	(*rangecoder.States)(&s.flags).Reset()
	s.runs.Reset()
	s.lengths.Reset()
	for i := range s.sizes {
		s.sizes[i].Reset()
	}
}

// bitOf reads a decision as a number.
//
// Parameters:
//   - r: the range decoder.
//   - state: the state.
func bitOf(r *rangecoder.Decoder, state *uint8) int {
	if r.Bit(state) {
		return 1
	}
	return 0
}

// readSize reads a number that is usually small.
//
// Parameters:
//   - r: the range decoder.
//   - s: the states.
//   - length: the number of bits in the smallest group of numbers, from -4.
func readSize(r *rangecoder.Decoder, s *rangecoder.States, length int) int {
	v, group := 0, 1<<max(length, 0)
	for length < 28 && r.Bit(&s[4+length]) {
		v += group
		if length++; length > 0 {
			group *= 2
		}
	}
	for i := length - 1; i >= 0; i-- {
		v += bitOf(r, &s[31-i]) << i
	}
	return v
}

// signContext returns 0 for zero, 1 for a positive coefficient, and -1 for a negative one.
//
// Parameters:
//   - v: refer to the type coefficient.
func signContext(v int) int {
	switch {
	case v&0xFF <= 1:
		return 0
	case v&1 == 0:
		return 1
	}
	return -1
}

// read reads the coefficients of a band. The contexts are the neighbors to the left and above, and the coefficient of the parent. If all
// of these are zero, the stream has the number of zeros before the next coefficient.
//
// Parameters:
//   - r: the range decoder.
func (b *band) read(r *rangecoder.Decoder) {
	s := &b.states
	b.list = b.list[:0]
	runs := readSize(r, &s.lengths, 0)
	nextRun := func() int {
		if runs--; runs >= 0 {
			return readSize(r, &s.runs, 3)
		}
		return math.MaxInt
	}
	// value reads the size and the sign.
	value := func(context, signs int) int {
		v := 2 * (readSize(r, &s.sizes[context], context-4) + 1)
		if v += bitOf(r, &s.flags[20+signs]); v > math.MaxUint16 {
			return 1 // The data is damaged.
		}
		return v
	}
	run := nextRun()
	above := 0 // The index of the next coefficient in the row above.
	var parents []coefficient
	parent, parentStart := 0, 0
	if b.parent != nil {
		parents = b.parent.list
	}
	for y := range b.height {
		start := len(b.list)
		left, aboveLeft, up, aboveRight := 0, 0, 0, 0
		if y > 0 && b.list[above].x == 0 {
			aboveRight = b.list[above].v
		}
		for x := 0; x < b.width; x++ {
			aboveLeft, up, aboveRight = up, aboveRight, 0
			if y > 0 {
				if b.list[above].x <= x {
					above++
				}
				if b.list[above].x == x+1 {
					aboveRight = b.list[above].v
				}
			}
			under := 0 // The coefficient of the parent.
			if parents != nil {
				if x>>1 > parents[parent].x {
					parent++
				}
				if x>>1 == parents[parent].x {
					under = parents[parent].v
				}
			}
			if left|aboveLeft|up|aboveRight|under != 0 {
				context := bits.Len(uint(3*(left>>1)+aboveLeft>>1+up&^1+aboveRight>>1+under>>1)|1) - 1
				if !r.Bit(&s.flags[context]) {
					left = 0
					continue
				}
				left = value(context, signContext(left)+3*signContext(up))
				b.list = append(b.list, coefficient{x, left})
				continue
			}
			if run == 0 {
				run = nextRun()
				left = value(0, 0)
				b.list = append(b.list, coefficient{x, left})
				continue
			}
			run--
			// The contexts of some subsequent coefficients are also zero.
			count := b.width - x - 1
			if y > 0 {
				count = b.list[above].x - x - 2
			}
			if parents != nil {
				count = min(count, 2*parents[parent].x-x-1)
			}
			count = min(count, run)
			x += count
			run -= count
		}
		b.list = append(b.list, coefficient{x: b.width + 1})
		above = start
		if parents != nil {
			if y&1 != 0 {
				for parents[parent].x != b.parent.width+1 {
					parent++
				}
				parent++
				parentStart = parent
			} else {
				parent = parentStart
			}
		}
	}
	b.list = append(b.list, coefficient{x: b.width + 1})
}

// write puts the coefficients at their positions in the plane.
//
// Parameters:
//   - out: the plane. All coefficients of the band are zero.
//   - scale: the scale of the picture.
//   - offset: the part of the factor that the function adds to the size of each coefficient, in units of 1/8.
//   - isLowest: the band has the lowest frequencies.
func (b *band) write(out []int16, scale, offset int32, isLowest bool) {
	factor, add := b.factor(scale, offset)
	isLossless := scale == losslessScale
	list, at := b.list, 0
	for y := range b.height {
		row := out[b.start+y*b.stride:][:b.width]
		for ; list[at].x < b.width; at++ {
			c := &list[at]
			size := int32(c.v >> 1)
			if !isLowest && !isLossless {
				size = int32(uint32(size)*uint32(factor)+uint32(add)) >> scaleShift
			}
			if c.v&1 != 0 {
				size = -size
			}
			row[c.x] = int16(size)
		}
		at++
	}
	if isLowest {
		b.restoreLowest(out, scale, offset)
	}
}

// factor returns the factor for the coefficients and the number to add to the product. Both have [scaleShift] bits after the point.
//
// Parameters: refer to [band.write].
func (b *band) factor(scale, offset int32) (factor, add int32) {
	step := min(max(int(scale)+b.scale, 0), scaleSteps*largestScale)
	factor = scales[step%scaleSteps] << (step / scaleSteps)
	return factor, offset * factor >> 3
}

// restoreLowest calculates the coefficients of the lowest band.
//
// Parameters: refer to [band.write].
func (b *band) restoreLowest(out []int16, scale, offset int32) {
	// The coefficients are differences from a prediction.
	var above []int16
	for y := range b.height {
		row := out[b.start+y*b.stride:][:b.width]
		if y == 0 {
			for x := 1; x < len(row); x++ {
				row[x] += row[x-1]
			}
		} else {
			row[0] += above[0]
			for x := 1; x < len(row); x++ {
				left, up := int(row[x-1]), int(above[x])
				row[x] += int16(blocks.Median(left, up, left+up-int(above[x-1])))
			}
		}
		above = row
	}
	if scale == losslessScale {
		return
	}
	factor, add := b.factor(scale, offset)
	for y := range b.height {
		row := out[b.start+y*b.stride:][:b.width]
		for x, v := range row {
			if v > 0 {
				row[x] = int16((uint32(v)*uint32(factor) + uint32(add)) >> scaleShift)
			} else if v < 0 {
				row[x] = -int16((uint32(-int32(v))*uint32(factor) + uint32(add)) >> scaleShift)
			}
		}
	}
}

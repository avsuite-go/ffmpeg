// Coefficients of the Snow encoder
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

// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.

package snow

import (
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/kernels/base/kernel"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// quantizer divides the coefficients of a band.
type quantizer struct {
	divisor uint32
	bias    uint32 // Added before the division.
	limit   int32  // The result of smaller coefficients is zero.
	factor  uint64 // The division is a multiplication with this factor. It has 32 or fewer bits.
	shift   uint
}

// newQuantizer returns the quantizer for a band.
//
// Parameters:
//   - step: the scale of the picture and of the band.
//   - isRounded: true to round some coefficients up. Then the errors are smaller, but the packets are larger.
func newQuantizer(step int, isRounded bool) quantizer {
	step = min(max(step, 0), scaleSteps*largestScale)
	q := quantizer{divisor: uint32(scales[step%scaleSteps]) << (step/scaleSteps + extraBits)}
	if isRounded {
		q.bias = 3 * q.divisor >> 3
	}
	q.limit = int32((q.divisor - q.bias) >> scaleShift)
	q.shift = uint(31 + bits.Len32(q.divisor))
	q.factor = (1<<q.shift + uint64(q.divisor) - 1) / uint64(q.divisor)
	if q.factor > math.MaxUint32 { // The divisor is a power of two.
		q.factor, q.shift = q.factor/2, q.shift-1
	}
	return q
}

// extraBits is the number of bits that the coefficients of the encoder have after those of the decoder.
const extraBits = 4

// quantize divides a row of coefficients.
var quantize = kernel.New(quantizePlain)

// quantizePlain is the portable version of [quantize].
//
// Parameters:
//   - dst: gets the quotients.
//   - src: the coefficients.
//   - q: the quantizer.
func quantizePlain(dst []int16, src []int32, q *quantizer) {
	src = src[:len(dst)]
	for x, v := range src {
		size := max(v, -v)
		if size < q.limit {
			dst[x] = 0
			continue
		}
		result := int32(uint64(uint32(size)<<scaleShift+q.bias) * q.factor >> (q.shift & 63))
		if v < 0 {
			result = -result
		}
		dst[x] = int16(result)
	}
}

// markNonzero finds the coefficients that are not zero.
var markNonzero = kernel.New(markNonzeroPlain)

// markNonzeroPlain is the portable version of [markNonzero].
//
// Parameters:
//   - marks: gets a bit for each coefficient. The first one is the lowest bit.
//   - row: the coefficients.
func markNonzeroPlain(marks []uint64, row []int16) {
	for i := range marks {
		word := uint64(0)
		for x, v := range row[i*wordBits : min((i+1)*wordBits, len(row))] {
			if v != 0 {
				word |= 1 << x
			}
		}
		marks[i] = word
	}
}

// wordBits is the number of coefficients for one number in [bandMarks].
const wordBits = 64

// bandMarks tells which coefficients of a band are not zero. Thus the encoder can skip the other ones, which are the most.
type bandMarks struct {
	words   int      // The number of words in a row.
	nonzero []uint64 // The coefficients that are not zero.
	near    []uint64 // The coefficients that have a neighbor or a parent that is not zero.
	last    uint64   // Has a bit for each used position in the last word of a row.
}

// set finds the marks of a band.
//
// Parameters:
//   - b: the band.
//   - plane: the coefficients of the plane.
//   - parent: the marks of the parent of the band, or nil.
func (m *bandMarks) set(b *band, plane []int16, parent *bandMarks) {
	m.words, m.last = (b.width+wordBits-1)/wordBits, math.MaxUint64>>(-b.width&(wordBits-1))
	if n := m.words * b.height; cap(m.nonzero) < n {
		m.nonzero, m.near = make([]uint64, n), make([]uint64, n)
	}
	m.nonzero, m.near = m.nonzero[:m.words*b.height], m.near[:m.words*b.height]
	for y := range b.height {
		row := m.nonzero[y*m.words:][:m.words]
		markNonzero.Best(row, plane[b.start+y*b.stride:][:b.width])
		near := m.near[y*m.words:][:m.words]
		for i, left := 0, uint64(0); i < len(near); i++ {
			near[i] = row[i]<<1 | left
			left = row[i] >> (wordBits - 1)
		}
		if y > 0 {
			above := m.nonzero[(y-1)*m.words:][:m.words]
			for i, v := range above {
				around := v<<1 | v | v>>1
				if i > 0 {
					around |= above[i-1] >> (wordBits - 1)
				}
				if i+1 < len(above) {
					around |= above[i+1] << (wordBits - 1)
				}
				near[i] |= around
			}
		}
		if parent != nil && y/2 < b.parent.height {
			for i := range near {
				if at := i / 2; at < parent.words {
					near[i] |= double(uint32(parent.nonzero[y/2*parent.words+at] >> (i % 2 * 32)))
				}
			}
		}
		near[len(near)-1] &= m.last
	}
}

// double writes each bit of a number two times.
//
// Parameters:
//   - v: the number.
func double(v uint32) uint64 {
	w := uint64(v)
	w = (w | w<<16) & 0x0000FFFF0000FFFF
	w = (w | w<<8) & 0x00FF00FF00FF00FF
	w = (w | w<<4) & 0x0F0F0F0F0F0F0F0F
	w = (w | w<<2) & 0x3333333333333333
	w = (w | w<<1) & 0x5555555555555555
	return w | w<<1
}

// writeSize writes a number that is usually small. Refer to [readSize].
//
// Parameters:
//   - r: the range encoder.
//   - s: the states.
//   - v: the number.
//   - length: the number of bits in the smallest group of numbers, from -4.
func writeSize(r *rangecoder.Encoder, s *rangecoder.States, v, length int) {
	group := 1 << max(length, 0)
	for v >= group {
		r.Bit(&s[4+length], true)
		v -= group
		if length++; length > 0 {
			group *= 2
		}
	}
	r.Bit(&s[4+length], false)
	for i := length - 1; i >= 0; i-- {
		r.Bit(&s[31-i], v>>i&1 != 0)
	}
}

// coderBand is the part of a band that only the encoder has.
type coderBand struct {
	marks bandMarks
	runs  []int // The numbers of zeros before each coefficient that has only zeros around it.
}

// findRuns finds the number of zeros before each coefficient that has only zeros around it.
func (b *coderBand) findRuns() {
	b.runs = b.runs[:0]
	run := 0
	for i, word := range b.marks.nonzero {
		far := ^b.marks.near[i]
		if i%b.marks.words == b.marks.words-1 {
			far &= b.marks.last
		}
		for found := word & far; found != 0; found &= found - 1 {
			before := found&-found - 1 // The positions before the coefficient.
			b.runs = append(b.runs, run+bits.OnesCount64(far&before))
			run, far = 0, far&^(before<<1|1)
		}
		run += bits.OnesCount64(far)
	}
}

// absolute returns the size of a coefficient.
//
// Parameters:
//   - v: the coefficient.
func absolute(v int16) int { return max(int(v), -int(v)) }

// signGroup returns the group of a neighbor for the state of a sign. Refer to [signContext].
//
// Parameters:
//   - v: the coefficient.
func signGroup(v int16) int {
	unused := 0
	if v < 0 {
		unused = 1
	}
	return signContext(2*absolute(v) + unused)
}

// write writes the coefficients of a band. Refer to [band.read].
//
// Parameters:
//   - r: the range encoder.
//   - b: the band.
//   - plane: the coefficients of the plane.
func (c *coderBand) write(r *rangecoder.Encoder, b *band, plane []int16) {
	s, m := &b.states, &c.marks
	c.findRuns()
	writeSize(r, &s.lengths, len(c.runs), 0)
	runs := c.runs
	nextRun := func() {
		if len(runs) > 0 {
			writeSize(r, &s.runs, runs[0], 3)
			runs = runs[1:]
		}
	}
	nextRun()
	for y := range b.height {
		var above, parents []int16
		row := plane[b.start+y*b.stride:][:b.width]
		if y > 0 {
			above = plane[b.start+(y-1)*b.stride:][:b.width]
		}
		if b.parent != nil && y/2 < b.parent.height {
			parents = plane[b.parent.start+y/2*b.parent.stride:][:b.parent.width]
		}
		for i := range m.words {
			near := m.near[y*m.words+i]
			for word := m.nonzero[y*m.words+i] | near; word != 0; word &= word - 1 {
				x := bits.TrailingZeros64(word)
				isNear := near>>x&1 != 0
				x += i * wordBits
				v := row[x]
				context, signs := 0, 0
				if isNear {
					sum := 0
					if x > 0 {
						left := row[x-1]
						sum, signs = 3*absolute(left), signGroup(left)
					}
					if above != nil {
						if x > 0 {
							sum += absolute(above[x-1])
						}
						sum += 2 * absolute(above[x])
						signs += 3 * signGroup(above[x])
						if x+1 < len(above) {
							sum += absolute(above[x+1])
						}
					}
					if x/2 < len(parents) {
						sum += absolute(parents[x/2])
					}
					context = logarithm(sum)
					if r.Bit(&s.flags[context], v != 0); v == 0 {
						continue
					}
				} else {
					nextRun()
				}
				writeSize(r, &s.sizes[context], absolute(v)-1, context-4)
				r.Bit(&s.flags[20+signs], v < 0)
			}
		}
	}
}

// predictLowest replaces the coefficients of the lowest band with the differences from a prediction.
//
// Parameters:
//   - b: the band.
//   - plane: the coefficients of the plane.
func predictLowest(b *band, plane []int16) {
	for y := b.height - 1; y >= 0; y-- {
		row := plane[b.start+y*b.stride:][:b.width]
		if y == 0 {
			for x := len(row) - 1; x > 0; x-- {
				row[x] -= row[x-1]
			}
			continue
		}
		above := plane[b.start+(y-1)*b.stride:][:b.width]
		for x := len(row) - 1; x > 0; x-- {
			left, up := int(row[x-1]), int(above[x])
			row[x] -= int16(blocks.Median(left, up, left+up-int(above[x-1])))
		}
		row[0] -= above[0]
	}
}

// restore multiplies the coefficients of a band as the decoder does. Refer to [band.write].
//
// Parameters:
//   - b: the band.
//   - plane: the coefficients of the plane.
//   - factor, add: refer to [band.factor].
func (c *coderBand) restore(b *band, plane []int16, factor, add int32) {
	m := &c.marks
	for y := range b.height {
		row := plane[b.start+y*b.stride:][:b.width]
		for i, word := range m.nonzero[y*m.words:][:m.words] {
			for ; word != 0; word &= word - 1 {
				v := &row[i*wordBits+bits.TrailingZeros64(word)]
				size := int32(uint32(absolute(*v))*uint32(factor)+uint32(add)) >> scaleShift
				if *v < 0 {
					size = -size
				}
				*v = int16(size)
			}
		}
	}
}

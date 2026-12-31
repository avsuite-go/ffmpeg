// The coding passes of the JPEG 2000 encoder
// Copyright (c) 2007 Kamil Nowosad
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

// Ported to Go from libavcodec/j2kenc.c in FFmpeg 9.1.

package jpeg2000

import "math/bits"

// The magnitudes in the encoder have bits after the point. They are necessary for the estimates of the error.
const fractionBits = 6

// errorTable has the decrease of the squared error after a pass. The index has the bit of the pass and the fractionBits bits after
// it.
type errorTable [2 << fractionBits]int32

// These are the tables for the first bit of a coefficient, and for the next bits. The first entry is for the last bit before the
// point. The other bits use the second entry.
var firstErrors, nextErrors = makeErrorTables()

// makeErrorTables makes the tables of errors.
func makeErrorTables() (first, next [2]errorTable) {
	const half, one = 1 << (fractionBits - 1), 1 << fractionBits
	round := func(v int) int32 { return int32(max(0, v&^(one-1)<<1)) }
	for i := range len(first[0]) {
		first[0][i] = round(i*i + half)
		first[1][i] = int32(max(0, 3*i<<7-9<<11))
		next[0][i] = round(i*i - 2*one*i + one*one + half)
		n := i>>fractionBits<<1 + 1
		next[1][i] = int32(max(0, (n-2)*(i<<7)+1<<13-n*n<<11))
	}
	return first, next
}

// A codingPass is the result of a pass.
type codingPass struct {
	size  int   // The number of bytes before the tail.
	error int64 // The decrease of the squared error since the start of the block.
	tail  arithmeticTail
}

// A blockEncoder encodes code blocks. Bit 31 of a coefficient is the sign, and the other bits are the magnitude.
type blockEncoder struct {
	arithmeticEncoder
	blockFlags
	coefficients [blockSize]uint32
	decrease     int64 // The decrease of the error in the current pass.
	first, next  *errorTable
}

// load copies the coefficients of a block.
//
// Parameters:
//   - b: the position and the size.
//   - src: the coefficients of the component.
//   - multiplier: the inverse of the quantization step with 15 bits after the point.
//
// The result is the number of magnitude bits.
func (e *blockEncoder) load(b *codeBlock, src plane[int32], multiplier int64) (planes int) {
	e.width, e.height = b.width, b.height
	all := uint32(0)
	for y := range b.height {
		dst := e.coefficients[y*b.width:][:b.width]
		row := src.data[(b.y+y)*src.stride+b.x:][:b.width]
		for x, v := range row {
			scaled := int32(int64(v) * multiplier >> (15 - fractionBits))
			sign := scaled >> 31
			magnitude := uint32(scaled ^ sign - sign)
			all |= magnitude
			dst[x] = magnitude | uint32(sign)&signBit
		}
	}
	return max(0, bits.Len32(all)-fractionBits)
}

// encode encodes the coefficients after load.
//
// Parameters:
//   - data: the function appends the output to this slice.
//   - passes: the function appends the passes to this slice.
//   - position: the position of the band. Refer to [band].
//   - planes: the number of magnitude bits.
//
// The first byte that the function appends to data is not a part of the output.
func (e *blockEncoder) encode(data []byte, passes []codingPass, position uint8, planes int) ([]byte, []codingPass) {
	e.clear()
	e.start(data)
	sum := int64(0)
	contexts := &firstContexts[position]
	for bit := planes - 1; bit >= 0; bit-- {
		e.first, e.next = &firstErrors[min(bit, 1)], &nextErrors[min(bit, 1)]
		for kind := range 3 {
			e.decrease = 0
			switch {
			case kind == 2:
				e.cleanUp(bit, contexts)
			case bit == planes-1: // All coefficients are zero. Thus the other passes are not necessary.
				continue
			case kind == 0:
				e.findSignificant(bit, contexts)
			default:
				e.refine(bit)
			}
			sum += e.decrease << (2 * bit)
			passes = append(passes, codingPass{size: max(0, e.complete()), error: sum, tail: e.tail()})
		}
	}
	return e.arithmeticEncoder.data, passes
}

// encodeSign writes the sign of a coefficient that is now not zero, and changes the flags around it.
//
// Parameters:
//   - at: the index of the flags.
//   - row: the row in the stripe.
//   - v: the coefficient.
//   - bit: the number of the bit.
func (e *blockEncoder) encodeSign(at, row int, v uint32, bit int) {
	s, sign := e.signContext(at, row), v>>31
	e.arithmeticEncoder.encode(s.context, sign^uint32(s.flip))
	e.decrease += int64(e.first[v>>bit&(2<<fractionBits-1)])
	e.setUsed(at, row, sign)
}

// findSignificant does a significance pass. Refer to [blockDecoder.findSignificant].
//
// Parameters:
//   - bit: the number of the bit.
//   - contexts: the contexts for the band.
func (e *blockEncoder) findSignificant(bit int, contexts *[512]uint8) {
	for top := 0; top < e.height; top += stripeRows {
		rows := min(stripeRows, e.height-top)
		at := (top/stripeRows+1)*(e.width+2) + 1
		for x := range e.width {
			if e.flags[at+x] == 0 {
				continue
			}
			for row := range rows {
				shift := 3 * uint(row)
				f := e.flags[at+x] >> shift
				if f&flagUsed != 0 || f&aroundMask == 0 {
					continue
				}
				v := e.coefficients[(top+row)*e.width+x]
				isUsed := v >> (bit + fractionBits) & 1
				e.arithmeticEncoder.encode(contexts[f&aroundMask], isUsed)
				if isUsed != 0 {
					e.encodeSign(at+x, row, v, bit)
				}
				e.flags[at+x] |= flagVisited << shift
			}
		}
	}
}

// refine does a refinement pass. Refer to [blockDecoder.refine].
//
// Parameters:
//   - bit: the number of the bit.
func (e *blockEncoder) refine(bit int) {
	for top := 0; top < e.height; top += stripeRows {
		at := (top/stripeRows+1)*(e.width+2) + 1
		for x := range e.width {
			f := e.flags[at+x]
			if f&usedMask&^(f>>visitedShift) == 0 {
				continue
			}
			for row := range stripeRows {
				g := f >> (3 * uint(row))
				if g&(flagUsed|flagVisited) != flagUsed {
					continue
				}
				v := e.coefficients[(top+row)*e.width+x]
				e.decrease += int64(e.next[v>>bit&(2<<fractionBits-1)])
				e.arithmeticEncoder.encode(refinementContext(g), v>>(bit+fractionBits)&1)
			}
			e.flags[at+x] = f | (f&usedMask&^(f>>visitedShift))<<16
		}
	}
}

// cleanUp does a cleanup pass. Refer to [blockDecoder.cleanUp].
//
// Parameters:
//   - bit: the number of the bit.
//   - contexts: the contexts for the band.
func (e *blockEncoder) cleanUp(bit int, contexts *[512]uint8) {
	for top := 0; top < e.height; top += stripeRows {
		rows := min(stripeRows, e.height-top)
		at := (top/stripeRows+1)*(e.width+2) + 1
		for x := range e.width {
			row, isKnown := 0, false
			if e.flags[at+x] == 0 && rows == stripeRows {
				// One bit tells if all four coefficients stay zero.
				for row < rows && e.coefficients[(top+row)*e.width+x]>>(bit+fractionBits)&1 == 0 {
					row++
				}
				if row == rows {
					e.arithmeticEncoder.encode(contextRun, 0)
					continue
				}
				e.arithmeticEncoder.encode(contextRun, 1)
				e.arithmeticEncoder.encode(contextUniform, uint32(row>>1))
				e.arithmeticEncoder.encode(contextUniform, uint32(row&1))
				isKnown = true
			}
			for ; row < rows; row++ {
				f := e.flags[at+x] >> (3 * uint(row))
				if f&(flagUsed|flagVisited) != 0 {
					continue
				}
				v := e.coefficients[(top+row)*e.width+x]
				isUsed := v >> (bit + fractionBits) & 1
				if !isKnown {
					e.arithmeticEncoder.encode(contexts[f&aroundMask], isUsed)
				}
				isKnown = false
				if isUsed != 0 {
					e.encodeSign(at+x, row, v, bit)
				}
			}
			e.flags[at+x] &^= visitedMask
		}
	}
}

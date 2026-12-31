// The arithmetic encoder of JPEG 2000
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

// Ported to Go from libavcodec/mqcenc.c in FFmpeg 9.1.

package jpeg2000

import "math/bits"

// An arithmeticEncoder is the MQ encoder. It is the opposite of [arithmeticDecoder].
type arithmeticEncoder struct {
	data   []byte // The last byte is not complete.
	first  int    // The index of the byte before the output.
	size   uint32
	code   uint32
	left   int // The number of bits until the next byte is complete.
	states [contexts]uint8
}

// tailBytes is the largest size of a [arithmeticTail].
const tailBytes = 4

// An arithmeticTail has the bytes that complete the output at one position.
type arithmeticTail struct {
	bytes [tailBytes]byte
	size  int
}

// start starts a new output.
//
// Parameters:
//   - data: the encoder appends the output to this slice. The first byte that it appends is not a part of the output.
func (a *arithmeticEncoder) start(data []byte) {
	a.data, a.first, a.size, a.code, a.left = append(data, 0), len(data), 0x8000, 0, 12
	a.states = initialStates
}

// encode writes a bit.
//
// Parameters:
//   - context: the context.
//   - bit: the bit.
func (a *arithmeticEncoder) encode(context uint8, bit uint32) {
	state := &a.states[context]
	s := &codingStates[*state]
	a.size -= s.interval
	if bit == s.usual && a.size&0x8000 != 0 {
		a.code += s.interval
		return
	}
	a.adapt(state, s, bit)
}

// adapt completes encode if the interval becomes too small.
//
// Parameters:
//   - state: the state to change.
//   - s: the values of this state.
//   - bit: the bit.
func (a *arithmeticEncoder) adapt(state *uint8, s *codingState, bit uint32) {
	// The larger part of the interval is for the usual value.
	isSmall, isUsual := a.size < s.interval, bit == s.usual
	if isSmall == isUsual {
		a.size = s.interval
	} else {
		a.code += s.interval
	}
	if isUsual {
		*state = s.next
	} else {
		*state = s.nextUnlike
	}
	for shift := bits.LeadingZeros16(uint16(a.size)); shift > 0; {
		n := min(shift, a.left)
		a.size, a.code = a.size<<n, a.code<<n
		shift -= n
		if a.left -= n; a.left == 0 {
			a.writeByte()
		}
	}
}

// writeByte completes a byte. After a byte with the value 0xFF, the next byte has only seven bits. Its highest bit can then receive a
// carry.
func (a *arithmeticEncoder) writeByte() {
	const carry = 1 << 27
	last := &a.data[len(a.data)-1]
	if *last != 0xFF && a.code&carry != 0 {
		*last++
		a.code -= carry
	}
	a.left = 8
	if *last == 0xFF {
		a.left = 7
	}
	shift := 27 - a.left
	a.data = append(a.data, byte(a.code>>shift))
	a.code &= 1<<shift - 1
}

// complete returns the number of complete bytes in the output. It is -1 if the current byte is the one before the output.
func (a *arithmeticEncoder) complete() int { return len(a.data) - a.first - 2 }

// tail returns the bytes that complete the output at the current position. The encoder does not change.
func (a *arithmeticEncoder) tail() (t arithmeticTail) {
	var memory [tailBytes]byte
	end := arithmeticEncoder{data: append(memory[:0], a.data[len(a.data)-1]), size: a.size, code: a.code, left: a.left}
	// Select the value in the interval that has the most ones at the end.
	limit := end.code + end.size
	if end.code |= 0xFFFF; end.code >= limit {
		end.code -= 0x8000
	}
	for range 2 {
		end.code <<= end.left
		end.writeByte()
	}
	if last := len(end.data) - 1; end.data[last] == 0xFF {
		end.data = end.data[:last]
	}
	if a.complete() < 0 {
		end.data = end.data[1:] // The current byte is not a part of the output.
	}
	t.size = copy(t.bytes[:], end.data)
	return t
}

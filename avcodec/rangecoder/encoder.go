// Range coder
// Copyright (c) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/rangecoder.h, libavcodec/rangecoder.c and libavcodec/ffv1enc.c in FFmpeg 9.1.

package rangecoder

import (
	"iter"
	"math/bits"
)

// These are the first states for each part of a number. Large numbers use the last state of a part for many bits.
const (
	lengths, mostLengths = 1, 9
	signs, mostSigns     = 11, 10
	digits, mostDigits   = 22, 9
)

// Encoder writes decisions. A copy of an encoder can write different decisions after the same start. But the two use the same memory,
// and thus the bytes of only one of them are correct.
type Encoder struct {
	low, size int32 // The start and the size of the range.
	held      int32 // The last byte, which can change because of a carry, or -1.
	count     int   // The number of bytes after the held byte that a carry also changes.
	data      []byte
	next      [2]Transitions // The next states after a zero and after a one.
}

// Reset starts a new stream with the default transitions.
//
// Parameters:
//   - buffer: the memory for the bytes. The encoder makes it larger if necessary.
func (e *Encoder) Reset(buffer []byte) {
	e.low, e.size, e.held, e.count, e.data = 0, 0xFF00, -1, 0, buffer[:0]
	e.SetTransitions(&Default)
}

// Fork makes this encoder a copy of a different one, but without its bytes. The two encoders have different memory.
//
// Parameters:
//   - from: the encoder to copy.
func (e *Encoder) Fork(from *Encoder) {
	data := e.data[:0]
	*e = *from
	e.data = data
}

// Join replaces the decisions after a position with those of a fork.
//
// Parameters:
//   - position: the result of [Encoder.Len] when the program made the fork.
//   - fork: the result of [Encoder.Fork].
func (e *Encoder) Join(position int, fork *Encoder) {
	data := append(e.data[:position], fork.data...)
	*e = *fork
	e.data = data
}

// SetTransitions changes the table for the next states. Refer to [Decoder.SetTransitions].
//
// Parameters:
//   - t: the table.
func (e *Encoder) SetTransitions(t *Transitions) {
	e.next[1] = *t
	for i := 1; i < len(t); i++ {
		e.next[0][len(t)-i] = -t[i]
	}
}

// Len returns the number of bytes that cannot change.
func (e *Encoder) Len() int { return len(e.data) }

// Bits returns the approximate number of bits in the stream.
func (e *Encoder) Bits() int {
	count := len(e.data) + e.count
	if e.held >= 0 {
		count++
	}
	return 8*count - bits.Len32(uint32(e.size)) + 1
}

// shift moves the highest byte out of the range.
func (e *Encoder) shift() {
	if e.low <= 0xFF00 || e.low >= 0x10000 {
		carry := e.low >> 16
		if e.held >= 0 {
			e.data = append(e.data, byte(e.held+carry))
		}
		for ; e.count > 0; e.count-- {
			e.data = append(e.data, byte(0xFF+carry))
		}
		e.held = e.low >> 8 & 0xFF
	} else {
		e.count++
	}
	e.low = e.low & 0xFF << 8
	e.size <<= 8
}

// Bit writes a decision.
//
// Parameters:
//   - state: the state, which the function changes.
//   - isOne: the decision.
func (e *Encoder) Bit(state *uint8, isOne bool) {
	s := *state
	one := e.size * int32(s) >> 8
	if isOne {
		e.low += e.size - one
		e.size = one
		*state = e.next[1][s]
	} else {
		e.size -= one
		*state = e.next[0][s]
	}
	if e.size < 0x100 {
		e.shift()
	}
}

// Decisions returns the decisions for a number, with the index of the state for each of them.
//
// Parameters:
//   - v: the number.
//   - signed: true if the number has a sign.
func Decisions(v int32, signed bool) iter.Seq2[int, bool] {
	return func(yield func(int, bool) bool) {
		if !yield(0, v == 0) || v == 0 {
			return
		}
		size := uint32(v)
		if signed {
			size = uint32(max(v, -v))
		}
		length := bits.Len32(size) - 1
		for i := range length + 1 {
			if !yield(lengths+min(i, mostLengths), i < length) {
				return
			}
		}
		for i := length - 1; i >= 0; i-- {
			if !yield(digits+min(i, mostDigits), size>>i&1 != 0) {
				return
			}
		}
		if signed {
			yield(signs+min(length, mostSigns), v < 0)
		}
	}
}

// Number writes a number. Refer to [Decoder.Number].
//
// Parameters:
//   - s: the states.
//   - v: the number.
//   - signed: true if the number has a sign.
func (e *Encoder) Number(s *States, v int32, signed bool) {
	// This function writes the same decisions as [Decisions], but it is faster.
	if e.Bit(&s[0], v == 0); v == 0 {
		return
	}
	size := uint32(v)
	if signed {
		size = uint32(max(v, -v))
	}
	length := bits.Len32(size) - 1
	for i := range length {
		e.Bit(&s[lengths+min(i, mostLengths)], true)
	}
	e.Bit(&s[lengths+min(length, mostLengths)], false)
	for i := length - 1; i >= 0; i-- {
		e.Bit(&s[digits+min(i, mostDigits)], size>>(i&31)&1 != 0)
	}
	if signed {
		e.Bit(&s[signs+min(length, mostSigns)], v < 0)
	}
}

// Finish writes the last bytes and returns the stream.
//
// Parameters:
//   - hasMark: true for a last decision that shows the end of the data. Thus a decoder does not need the number of bytes.
func (e *Encoder) Finish(hasMark bool) []byte {
	if hasMark {
		e.Bit(&[]uint8{Middle + 1}[0], false)
	}
	e.size = 0xFF
	e.low += 0xFF
	e.shift()
	e.size = 0xFF
	e.shift()
	return e.data
}

// Fast reader for the coefficients of VC-2
// Copyright (c) 2003 Michael Niedermayer <michaelni@gmx.at>
// Copyright (c) 2004 Alex Beregszaszi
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

// Ported to Go from libavcodec/dirac_vlc.c and libavcodec/golomb.h in FFmpeg 9.1.

package dirac

import (
	"sync"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// readSigned reads an interleaved Exp-Golomb code and its sign.
//
// Parameters:
//   - r: the bits.
//   - end: the position of the end of the data. There can be other data after it.
func readSigned(r *bitio.Reader, end int) int32 {
	limit := end + 8 // The reader of FFmpeg stops there.
	v := int32(r.InterleavedUntil(limit))
	if v != 0 && r.Flag() {
		v = -v
	}
	if r.Position() > limit {
		r.SetPosition(limit)
	}
	return v
}

// These are the possible positions in a code at the start of a byte. Each one selects a group of [golombStep].
const (
	atStart  = iota << 8 // The start of a number.
	atFollow             // The bit that tells if the number has more bits.
	atData               // A bit of the number.
	atSign
)

// golombStep has the numbers in one byte. The first number can start in an earlier byte.
type golombStep struct {
	bits  uint8 // The number of bits in the byte for the first number.
	first uint8
	sign  int8 // The sign of the first number.
	count uint8
	more  [4]int8 // The numbers after the first one. The others are zero.
	rest  uint8   // The bits of the last number, which is not complete.
	next  uint16  // The position in the code at the end of the byte.
}

// golombSteps returns the steps for each position and byte.
var golombSteps = sync.OnceValue(func() *[4 << 8]golombStep {
	t := new([4 << 8]golombStep)
	for i := range t {
		t[i] = newGolombStep(i&^255, i&255)
	}
	return t
})

// newGolombStep examines one byte.
//
// Parameters:
//   - state: the position in the code.
//   - b: the byte.
func newGolombStep(state, b int) golombStep {
	s := golombStep{sign: 1}
	value, size := 0, 0 // The bits of the current number.
	if state == atStart {
		value, size = 1, 1
	}
	end := func(sign int) {
		if s.count == 0 {
			s.first, s.bits, s.sign = uint8(value), uint8(size), int8(sign)
		} else if value > 1 {
			s.more[s.count-1] = int8((value - 1) * sign)
		}
		s.count++
		state, value, size = atStart, 1, 1
	}
	for i := 7; i >= 0; i-- {
		bit := b >> i & 1
		switch {
		case state == atSign:
			end(1 - 2*bit)
		case state == atData:
			value, size, state = value<<1|bit, size+1, atFollow
		case bit == 0:
			state = atData
		case state == atStart:
			end(1) // The number is zero.
		default:
			state = atSign
		}
	}
	if s.next = uint16(state); s.count == 0 {
		s.first, s.bits = uint8(value), uint8(size)
	} else if state != atStart {
		s.rest = uint8(value)
	}
	return s
}

// readGolombs reads the numbers of one part of a slice. It can also give some numbers from the byte after the data, as in FFmpeg.
//
// Parameters:
//   - data: the bytes. It can continue after the end of the part.
//   - size: the number of bytes in the part.
//   - dst: gets the numbers. There must be space for 8 more numbers. The last ones are zero if there is not sufficient data.
func readGolombs[T coefficient](data []byte, size int, dst []T) {
	steps := golombSteps()
	at := func(i int) int {
		if i < len(data) {
			return int(data[i])
		}
		return 0
	}
	mask := uint32(1)<<(coefficientBits[T]()) - 1
	step := &steps[at(0)]
	value := uint32(0)
	n, last := 0, len(dst)-8
	for i := 1; ; i++ {
		value = (value<<step.bits | uint32(step.first)) & mask
		out := dst[n:][:8]
		out[0] = T((int32(value) - 1) * int32(step.sign))
		for j, v := range step.more {
			out[j+1] = T(v)
		}
		clear(out[5:])
		if step.count != 0 {
			value = uint32(step.rest)
		}
		if n += int(step.count); n >= last {
			return
		}
		step = &steps[int(step.next)+at(i)]
		if i >= size {
			break
		}
	}
	// As in FFmpeg, the last number that is not complete gets a value. It is negative.
	if step.next != atStart {
		if step.next != atSign {
			value = value<<1 | 1
		}
		dst[n] = T(-int32(value - 1))
		n++
	}
	clear(dst[n:last])
}

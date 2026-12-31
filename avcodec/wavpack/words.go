// WavPack lossless audio encoder: codes
// Copyright (c) 2020 David Bryant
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

// Ported to Go from libavcodec/wavpackenc.c in FFmpeg 9.1.

package wavpack

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// wordWriter writes the differences between the samples and the prediction. It is the opposite of [residualReader].
type wordWriter struct {
	bitio.LittleWriter
	channels [2]entropy

	// The writer keeps the last code, because its end depends on the next sample.
	zeros  uint32 // The number of samples with the value zero in a group.
	ones   uint32 // The number of ones at the start of the next code.
	isZero bool   // A zero follows these ones.
	tail   uint32 // The last bits of the code.
	size   int    // The number of these bits.
}

// long writes a number of any size. It is the opposite of [residualReader.longNumber].
//
// Parameters:
//   - v: the number.
func (w *wordWriter) long(v uint32) {
	size := bits.Len32(v)
	w.Bits(size, 1<<size-1)
	w.Bits(1, 0)
	if size > 1 {
		w.Bits(size-1, v)
	}
}

// flush writes the code that the writer keeps.
func (w *wordWriter) flush() {
	const longest = 16
	if w.zeros > 0 {
		w.long(w.zeros)
		w.zeros = 0
	}
	if w.ones >= longest {
		w.Bits(longest, 1<<longest-1)
		w.Bits(1, 0)
		w.long(w.ones - longest)
		w.isZero = false
	} else {
		w.Bits(int(w.ones), 1<<w.ones-1)
	}
	if w.isZero {
		w.Bits(1, 0)
	}
	w.Bits(w.size, w.tail)
	w.ones, w.isZero, w.tail, w.size = 0, false, 0, 0
}

// select finds the part of the code for a number, and adapts the limits between the parts.
//
// Parameters:
//   - v: the number.
//
// The results are the index of the part, its smallest number, and the difference between its largest and its smallest number.
func (e *entropy) selectPart(v uint32) (part, base, size uint32) {
	base = e.median(0)
	if v < base {
		e.decrease(0)
		return 0, 0, base - 1
	}
	e.increase(0)
	if size = e.median(1); v-base < size {
		e.decrease(1)
		return 1, base, size - 1
	}
	base += size
	e.increase(1)
	size = e.median(2)
	if v-base < size {
		e.decrease(2)
		return 2, base, size - 1
	}
	part = (v - base) / size
	e.increase(2)
	return 2 + part, base + part*size, size - 1
}

// sample writes one sample.
//
// Parameters:
//   - channel: the index of the channel.
//   - v: the sample.
func (w *wordWriter) sample(channel int, v int32) {
	if !w.isZero && uint32(w.channels[0].medians[0]) < 2 && uint32(w.channels[1].medians[0]) < 2 {
		switch {
		case v == 0:
			if w.zeros++; w.zeros == 1 {
				w.channels[0].medians, w.channels[1].medians = [3]int32{}, [3]int32{}
			}
			return
		case w.zeros > 0:
			w.flush()
		default:
			w.Bits(1, 0)
		}
	}
	sign := v >> 31
	number := uint32(v ^ sign)
	part, base, size := w.channels[channel].selectPart(number)

	// Two codes share one bit: the lowest bit of the number of ones tells if the next part is zero.
	if w.isZero {
		if part > 0 {
			w.ones++
		}
		w.flush()
		if part > 0 {
			w.isZero = true
			part--
		}
	} else {
		w.isZero = true
	}
	w.ones = part * 2

	if size > 0 {
		count := bits.Len32(size)
		short := 1<<count - size - 1 // The numbers below this one have the smaller size.
		if number -= base; number < short {
			w.tail |= number << w.size
			w.size += count - 1
		} else {
			number += short
			w.tail |= (number>>1 | number&1<<(count-1)) << w.size
			w.size += count
		}
	}
	w.tail |= uint32(sign) & 1 << w.size
	w.size++
	if !w.isZero {
		w.flush()
	}
}

// learn sets the first limits of the codes from the samples.
//
// Parameters:
//   - samples: the samples of each channel.
func (w *wordWriter) learn(samples pair) {
	w.channels = [2]entropy{}
	for ch, s := range samples {
		e := &w.channels[ch]
		for i := len(s) - 1; i >= 0; i-- {
			e.selectPart(uint32(max(s[i], -s[i])))
		}
	}
}

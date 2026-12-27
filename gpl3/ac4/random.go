// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

// random is the generator of random numbers of the standard. Its state is the positions in a table of random numbers.
type random struct {
	first, second uint8 // The positions.
	step, turn    uint8
}

// newRandom returns a generator that has the state after a number of turns. A turn has 255 numbers.
//
// Parameters:
//   - turns: the number of turns.
func newRandom(turns int) random {
	n := turns % 256
	return random{first: uint8(n * 32386), second: uint8(1 + n + 255*n*(255+n)/2 + turns%512/256*128), turn: uint8(n)}
}

// advance goes to the next number.
func (r *random) advance() {
	r.second++
	if r.step++; r.step == 255 {
		r.first++
		r.turn++
		r.step = 0
	}
	r.first += r.step
	r.second += r.turn + r.step
}

// noise returns a number for noise.
func (r *random) noise() float32 {
	v := randomSamples[r.first] + randomSamples[r.second]
	r.advance()
	return v
}

// dither returns a number that the encoder added before the quantization.
func (r *random) dither() int32 {
	v := ditherSamples[r.first]
	r.advance()
	return v
}

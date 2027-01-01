// The output of bits in the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from common/bitstream.cpp and common/bitstream.h in x265 4.2, commit e444744c.

package x265

// bitstream collects the bits of a unit of the stream.
type bitstream struct {
	bytes []byte
	held  uint8 // The bits of the last byte, which is not complete.
	count int   // The number of bits in held.
}

// reset removes all bits.
func (b *bitstream) reset() { b.bytes, b.held, b.count = b.bytes[:0], 0, 0 }

// size returns the number of bits.
func (b *bitstream) size() int { return len(b.bytes)*8 + b.count }

// write adds a number with a constant number of bits.
//
// Parameters:
//   - v: The number.
//   - n: The number of bits, which is not more than 32.
func (b *bitstream) write(v uint32, n int) {
	bits := uint64(b.held)>>(8-b.count)<<n | uint64(v)
	n += b.count
	for n >= 8 {
		n -= 8
		b.bytes = append(b.bytes, byte(bits>>n))
	}
	b.held, b.count = uint8(bits<<(8-n)), n
}

// flag adds one bit.
//
// Parameters:
//   - v: The bit.
func (b *bitstream) flag(v bool) { b.write(uint32(toInt(v)), 1) }

// unsigned adds a number of 0 or more with an exp-Golomb code.
//
// Parameters:
//   - v: The number.
func (b *bitstream) unsigned(v int) {
	code := uint32(v) + 1
	length := bitLength(code)
	b.write(0, length)
	b.write(code, length+1)
}

// signed adds a number with an exp-Golomb code.
//
// Parameters:
//   - v: The number.
func (b *bitstream) signed(v int) {
	if v <= 0 {
		b.unsigned(-v * 2)
	} else {
		b.unsigned(v*2 - 1)
	}
}

// alignZero adds bits with the value 0 until the last byte is complete.
func (b *bitstream) alignZero() {
	if b.count != 0 {
		b.write(0, 8-b.count)
	}
}

// alignOne adds bits with the value 1 until the last byte is complete.
func (b *bitstream) alignOne() {
	if b.count != 0 {
		b.write(1<<(8-b.count)-1, 8-b.count)
	}
}

// align adds one bit with the value 1, and then bits with the value 0 until the last byte is complete.
func (b *bitstream) align() {
	b.write(1, 1)
	b.alignZero()
}

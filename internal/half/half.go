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

// Ported to Go from libavutil/half2float.h, libavutil/float2half.h and libavutil/float2half.c in FFmpeg 9.1.

// Package half converts numbers with 16 bits in the format IEEE 754 binary16.
package half

import "math"

// Float32 converts a number. The result is always exact, but all undefined numbers become quiet ones.
//
// Parameters:
//   - h: the bits of the number.
func Float32(h uint16) float32 {
	const (
		infinity  = 0x7C00
		bias      = (127 - 15) << 23 // The difference between the exponents of the two formats.
		denormal  = 1.0 / (1 << 24)  // The smallest number.
		implicit  = 0x0400           // The smallest number with a normal exponent.
		magnitude = 0x7FFF
	)
	value := uint32(h & magnitude)
	var bits uint32
	switch {
	case value > infinity:
		bits = value<<13 | 0xFF<<23 | 1<<22
	case value == infinity:
		bits = value<<13 | 0xFF<<23
	case value >= implicit:
		bits = value<<13 + bias
	default:
		bits = math.Float32bits(float32(value) * denormal)
	}
	return math.Float32frombits(bits | uint32(h&^magnitude)<<16)
}

// Truncate converts a number to 16 bits. The result is the nearest number in the direction of zero, but a number that is too large
// becomes infinite.
//
// Parameters:
//   - v: the number.
func Truncate(v float32) uint16 {
	const (
		infinity = 0x7C00
		implicit = 1 << 23 // The highest bit of a fraction, which the format does not contain.
	)
	bits := math.Float32bits(v)
	sign := uint16(bits >> 16 & 0x8000)
	fraction := bits & (implicit - 1)
	switch exponent := int(bits>>23&0xFF) - 127; {
	case exponent < -24:
		return sign
	case exponent < -14:
		return sign | uint16((implicit|fraction)>>(-exponent-1))
	case exponent <= 15:
		return sign | uint16(exponent+15)<<10 | uint16(fraction>>13)
	case exponent < 128:
		return sign | infinity
	default:
		return sign | infinity | uint16(fraction>>13)
	}
}

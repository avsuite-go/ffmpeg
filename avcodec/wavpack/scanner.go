// WavPack lossless audio encoder: sample formats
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

// scanner prepares the samples of a block for the prediction. It is the opposite of [integerFormat] and [floatFormat].
type scanner struct {
	bitCount int    // The number of bits in the largest sample.
	check    uint32 // The check of the samples before the change.

	// These are the fields of the part for integers.
	extraBits             int // The number of low bits that go to a different part of the block.
	zeros, ones, repeated int // The number of low bits that are zero, that are one, or that are the same as the bit above them.

	float floatFormat
}

// shiftRight removes low bits.
//
// Parameters:
//   - samples: the samples.
//   - shift: the number of bits.
func shiftRight(samples pair, shift int) {
	for _, s := range samples {
		for i := range s {
			s[i] >>= shift
		}
	}
}

// same returns the number of low bits that are the same in all samples.
func (s *scanner) same() int { return s.zeros + s.ones + s.repeated }

// integers finds low bits without information and removes them. The result is true if the block needs the part for the extra bits.
//
// Parameters:
//   - samples: the samples. The function changes them.
//   - bitCount: the number of bits in the largest possible sample.
func (s *scanner) integers(samples pair, bitCount int) (hasExtra bool) {
	const largestCount = 23 // The prediction operates with samples of this size.
	isLarge := bitCount > largestCount
	*s = scanner{bitCount: bitCount}
	var size, anyOne, different uint32
	allOnes := ^uint32(0)
	for i := range samples[0] {
		for _, channel := range samples {
			v := channel[i]
			size |= uint32(v ^ v>>31)
			different |= uint32(v ^ -(v & 1))
			allOnes &= uint32(v)
			anyOne |= uint32(v)
		}
		if !isLarge && anyOne&1 != 0 && allOnes&1 == 0 && different&2 != 0 {
			return false // All bits have information.
		}
	}
	if isLarge {
		s.check = checkIntegers(samples)
	}
	if s.bitCount = bits.Len32(size); s.bitCount == 0 {
		return false
	}
	switch {
	case anyOne&1 == 0:
		s.zeros = bits.TrailingZeros32(anyOne)
	case allOnes&1 != 0:
		s.ones = bits.TrailingZeros32(^allOnes)
	case different&2 == 0:
		s.repeated = bits.TrailingZeros32(different) - 1
	}
	s.bitCount -= s.same()
	if isLarge && s.bitCount > largestCount {
		s.extraBits = s.bitCount - largestCount
		s.bitCount = largestCount
	}
	if shift := s.same() + s.extraBits; shift > 0 {
		shiftRight(samples, shift)
	}
	return s.extraBits > 0
}

// checkIntegers calculates the check of samples with 32 bits.
//
// Parameters:
//   - samples: the samples.
func checkIntegers(samples pair) uint32 {
	check := ^uint32(0)
	for i := range samples[0] {
		for _, channel := range samples {
			v := uint32(channel[i])
			check = check*9 + v&0xFFFF*3 + v>>16
		}
	}
	return check
}

// writeExtra writes the low bits of integers.
//
// Parameters:
//   - w: the writer.
//   - samples: the samples before the change.
func (s *scanner) writeExtra(w *bitio.LittleWriter, samples pair) {
	shift := s.same()
	for i := range samples[0] {
		for _, channel := range samples {
			w.Bits(s.extraBits, uint32(channel[i]>>shift))
		}
	}
}

// floatParts has the parts of a floating-point number.
type floatParts struct {
	fraction uint32
	exponent int32
	sign     uint32
}

const (
	fractionBits = 23
	infinity     = 255 // This exponent is for numbers that are not finite.

	floatExceptions = 0x20 // A flag of floatFormat: some numbers are not finite.
)

// newFloatParts separates a number.
//
// Parameters:
//   - v: the bits of the number.
func newFloatParts(v int32) floatParts {
	return floatParts{uint32(v) & (1<<fractionBits - 1), v >> fractionBits & 0xFF, uint32(v) >> 31}
}

// integer converts a number to an integer. The result lost has the number of low bits that are not in the integer.
//
// Parameters:
//   - largestExponent: the largest exponent of the block.
func (p floatParts) integer(largestExponent int32) (v uint32, lost int32) {
	switch p.exponent {
	case infinity:
		return 1 << (fractionBits + 1), 0
	case 0:
		v, lost = p.fraction, max(largestExponent-1, 0)
	default:
		v, lost = 1<<fractionBits|p.fraction, largestExponent-p.exponent
	}
	return v >> lost, lost // The result of a large shift is zero.
}

// floats converts floating-point samples to integers. The result is true if the block needs the part for the extra bits.
//
// Parameters:
//   - samples: the bits of the samples. The function changes them to integers.
func (s *scanner) floats(samples pair) (hasExtra bool) {
	*s = scanner{check: ^uint32(0)}
	largest := int32(0)
	for i := range samples[0] {
		for _, channel := range samples {
			p := newFloatParts(channel[i])
			s.check = s.check*27 + p.fraction*9 + uint32(p.exponent)*3 + p.sign
			if p.exponent < infinity {
				largest = max(largest, p.exponent)
			}
		}
	}

	var hasOnes, hasZeros, hasOther, hasSmall, hasNegativeZero bool // These tell which bits the integers do not have.
	all := uint32(0)
	for _, channel := range samples {
		for i, bitsOfSample := range channel {
			p := newFloatParts(bitsOfSample)
			v, lost := p.integer(largest)
			if p.exponent == infinity {
				s.float.flags |= floatExceptions
			}
			if v == 0 {
				hasSmall = hasSmall || p.exponent != 0 || p.fraction != 0
				hasNegativeZero = hasNegativeZero || p.exponent == 0 && p.fraction == 0 && p.sign != 0
			} else if lost > 0 {
				mask := uint32(1)<<lost - 1
				switch p.fraction & mask {
				case 0:
					hasZeros = true
				case mask:
					hasOnes = true
				default:
					hasOther = true
				}
			}
			all |= v
			if channel[i] = int32(v); p.sign != 0 {
				channel[i] = -int32(v)
			}
		}
	}

	switch {
	case hasOther:
		s.float.flags |= floatShiftSent
	case hasOnes && !hasZeros:
		s.float.flags |= floatShiftOnes
	case hasOnes:
		s.float.flags |= floatShiftSame
	case all != 0 && all&1 == 0:
		shift := bits.TrailingZeros32(all)
		s.float.shift = uint8(shift)
		all >>= shift
		shiftRight(samples, shift)
	}
	if hasSmall || hasNegativeZero {
		s.float.flags |= floatZeroSent
	}
	if hasNegativeZero {
		s.float.flags |= floatZeroSign
	}
	s.bitCount, s.float.largestExponent = bits.Len32(all), largest
	return s.float.flags&(floatExceptions|floatZeroSent|floatShiftSent|floatShiftSame) != 0
}

// writeExtra writes the bits of floating-point samples that the integers do not have. Refer to [floatFormat.convert].
//
// Parameters:
//   - w: the writer.
//   - samples: the bits of the samples before the change.
func (f *floatFormat) writeExtra(w *bitio.LittleWriter, samples pair) {
	flag := func(v bool) bool {
		if v {
			w.Bits(1, 1)
		} else {
			w.Bits(1, 0)
		}
		return v
	}
	for i := range samples[0] {
		for _, channel := range samples {
			p := newFloatParts(channel[i])
			v, lost := p.integer(f.largestExponent)
			if p.exponent == infinity && flag(p.fraction != 0) {
				w.Bits(fractionBits, p.fraction)
			}
			switch {
			case v == 0 && f.flags&floatZeroSent != 0:
				if flag(p.exponent != 0 || p.fraction != 0) {
					w.Bits(fractionBits, p.fraction)
					if f.largestExponent >= 25 {
						w.Bits(8, uint32(p.exponent))
					}
					w.Bits(1, p.sign)
				} else if f.flags&floatZeroSign != 0 {
					w.Bits(1, p.sign)
				}
			case v == 0 || lost == 0:
			case f.flags&floatShiftSent != 0:
				w.Bits(int(lost), p.fraction)
			case f.flags&floatShiftSame != 0:
				w.Bits(1, p.fraction)
			}
		}
	}
}

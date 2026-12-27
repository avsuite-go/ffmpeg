// The arithmetic decoder of Dirac
// Copyright (C) 2007 Marco Gerards <marco@gnu.org>
// Copyright (C) 2009 David Conrad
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

// Ported to Go from libavcodec/dirac_arith.c and libavcodec/dirac_arith.h in FFmpeg 9.1.

package dirac

import (
	"encoding/binary"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the contexts of the arithmetic decoder. A follow context tells if the number has one more bit. The first four contexts
// for the coefficients tell also if the parent is not zero (2) and if the neighbors are zero (1).
const (
	contextFollowFirst = 0 // For the first bit of a coefficient.
	contextFollowZero  = 4 // For the subsequent bits, if the parent is zero.
	contextFollowOther = 9
	contextData        = 14
	contextSign        = 16 // For a neighbor that is zero. The contexts before and after it are for other neighbors.
	contextZeroBlock   = 18
	contextQuantizer   = 19 // The follow context. The contexts for the data and the sign are after it.
)

// Each type of motion data has its own decoder. Thus they use the same contexts for different purposes.
const (
	contextSplit      = contextFollowZero + 3
	contextReference  = 0 // One for each reference.
	contextGlobal     = 2
	contextMotion     = contextFollowZero
	contextLevel      = contextFollowZero + 3
	contextMotionData = 0
)

// nextFollow is the follow context for the subsequent bit.
var nextFollow = [32]uint8{4, 4, 9, 9, 5, 6, 7, 8, 8, 10, 11, 12, 13, 13, contextQuantizer: contextQuantizer}

// adaptation is the change of a probability for each value of its high byte.
var adaptation = [256]uint16{
	0, 2, 5, 8, 11, 15, 20, 24, 29, 35, 41, 47, 53, 60, 67, 74, 82, 89, 97, 106, 114, 123, 132, 141, 150, 160, 170, 180,
	190, 201, 211, 222, 233, 244, 256, 267, 279, 291, 303, 315, 327, 340, 353, 366, 379, 392, 405, 419, 433, 447, 461, 475,
	489, 504, 518, 533, 548, 563, 578, 593, 609, 624, 640, 656, 672, 688, 705, 721, 738, 754, 771, 788, 805, 822, 840, 857,
	875, 892, 910, 928, 946, 964, 983, 1001, 1020, 1038, 1057, 1076, 1095, 1114, 1133, 1153, 1172, 1192, 1211, 1231, 1251,
	1271, 1291, 1311, 1332, 1352, 1373, 1393, 1414, 1435, 1456, 1477, 1498, 1520, 1541, 1562, 1584, 1606, 1628, 1649, 1671,
	1694, 1716, 1738, 1760, 1783, 1806, 1828, 1851, 1874, 1897, 1920, 1935, 1942, 1949, 1955, 1961, 1968, 1974, 1980, 1985,
	1991, 1996, 2001, 2006, 2011, 2016, 2021, 2025, 2029, 2033, 2037, 2040, 2044, 2047, 2050, 2053, 2056, 2058, 2061, 2063,
	2065, 2066, 2068, 2069, 2070, 2071, 2072, 2072, 2072, 2072, 2072, 2072, 2071, 2070, 2069, 2068, 2066, 2065, 2063, 2060,
	2058, 2055, 2052, 2049, 2045, 2042, 2038, 2033, 2029, 2024, 2019, 2013, 2008, 2002, 1996, 1989, 1982, 1975, 1968, 1960,
	1952, 1943, 1934, 1925, 1916, 1906, 1896, 1885, 1874, 1863, 1851, 1839, 1827, 1814, 1800, 1786, 1772, 1757, 1742, 1727,
	1710, 1694, 1676, 1659, 1640, 1622, 1602, 1582, 1561, 1540, 1518, 1495, 1471, 1447, 1422, 1396, 1369, 1341, 1312, 1282,
	1251, 1219, 1186, 1151, 1114, 1077, 1037, 995, 952, 906, 857, 805, 750, 690, 625, 553, 471, 376, 255,
}

// arithmetic is an adaptive binary arithmetic decoder.
type arithmetic struct {
	low, size uint32
	missing   int // The number of bits that must come into low, minus 16.
	data      []byte
	contexts  [32]uint16 // The probability of zero in each context.
	overreads int
	isDamaged bool
}

// start starts the decoder.
//
// Parameters:
//   - r: goes to the end of the data.
//   - size: the number of bytes.
func (a *arithmetic) start(r *bitio.Reader, size uint32) {
	r.Align()
	n := int(min(int64(int32(size)), int64(r.Left()/8)))
	*a = arithmetic{size: 0xffff, missing: -16}
	if n > 0 {
		a.data = r.Rest()[:n]
	}
	r.Skip(n * 8)
	for range 4 {
		next := uint32(0xff)
		if len(a.data) > 0 {
			next, a.data = uint32(a.data[0]), a.data[1:]
		}
		a.low = a.low<<8 | next
	}
	for i := range a.contexts {
		a.contexts[i] = 0x8000
	}
}

// fill puts 16 bits into low. After the end of the data, all bits are one.
func (a *arithmetic) fill() {
	next := uint32(0xffff)
	if len(a.data) >= 2 {
		next, a.data = uint32(binary.BigEndian.Uint16(a.data)), a.data[2:]
	} else {
		if len(a.data) == 1 {
			next = uint32(a.data[0])<<8 | 0xff
		}
		a.data = nil
		a.overreads++
		a.isDamaged = a.isDamaged || a.overreads > 4
	}
	a.low += next << a.missing
	a.missing -= 16
}

// bit reads one bit.
//
// Parameters:
//   - context: the context.
func (a *arithmetic) bit(context int) (bit uint32) {
	chance := &a.contexts[context&31]
	zero := a.size * uint32(*chance) >> 16
	if a.low>>16 >= zero {
		a.low -= zero << 16
		a.size -= zero
		*chance -= adaptation[*chance>>8]
		bit = 1
	} else {
		a.size = zero
		*chance += adaptation[255-*chance>>8]
	}
	if a.size <= 0x4000 {
		shift := bits.LeadingZeros16(uint16(a.size-1)) - 1
		a.low <<= shift
		a.size <<= shift
		if a.missing += shift; a.missing >= 0 {
			a.fill()
		}
	}
	return bit
}

// unsigned reads a number that is not negative.
//
// Parameters:
//   - follow: the follow context for the first bit.
//   - data: the context for the bits of the number.
func (a *arithmetic) unsigned(follow, data int) uint32 {
	v := uint32(1)
	for a.bit(follow) == 0 {
		if v >= 1<<30 {
			a.isDamaged = true
			return 1<<32 - 1
		}
		v = v<<1 | a.bit(data)
		follow = int(nextFollow[follow&31])
	}
	return v - 1
}

// signed reads a number with a sign.
//
// Parameters:
//   - follow: the follow context for the first bit.
//   - data: the context for the bits of the number. The context for the sign is after it.
func (a *arithmetic) signed(follow, data int) int32 {
	v := int32(a.unsigned(follow, data))
	if v != 0 && a.bit(data+1) != 0 {
		return -v
	}
	return v
}

// err returns an error if the data was too short or not correct.
func (a *arithmetic) err() error {
	if a.isDamaged {
		return picture.Invalid("arithmetic code")
	}
	return nil
}

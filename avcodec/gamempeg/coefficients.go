// Coefficients of the game videos that use a part of MPEG-1
// Copyright (c) 2007-2008 Peter Ross <pross@xvid.org>
// Copyright (c) 2000, 2001 Fabrice Bellard
// Copyright (c) 2002-2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/eaidct.c and libavcodec/aandcttab.c and libavcodec/mpeg12.c in FFmpeg 9.1.

// Package gamempeg has the decoders for the videos of computer games that use a part of MPEG-1: the block structure, and usually the
// codes of the coefficients.
package gamempeg

import (
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// inverseScales has the inverse of the factors that the AAN cosine transform has in its result. The factors have 14 more bits.
var inverseScales = [64]int32{
	4096, 2953, 3135, 3483, 4096, 5213, 7568, 14846,
	2953, 2129, 2260, 2511, 2953, 3759, 5457, 10703,
	3135, 2260, 2399, 2666, 3135, 3990, 5793, 11363,
	3483, 2511, 2666, 2962, 3483, 4433, 6436, 12625,
	4096, 2953, 3135, 3483, 4096, 5213, 7568, 14846,
	5213, 3759, 3990, 4433, 5213, 6635, 9633, 18895,
	7568, 5457, 5793, 6436, 7568, 9633, 13985, 27432,
	14846, 10703, 11363, 12625, 14846, 18895, 27432, 53809,
}

// Two symbols of the codes for the coefficients. The other symbols have the distance to the last coefficient in the high bits, and the
// value in the low 8 bits.
const (
	endOfBlock = iota
	escape
)

// codes has the codes of MPEG-1.
type codes struct {
	coefficients *bitio.VLC
	means        [2]*bitio.VLC // The number of bits in the difference of a mean value, for the brightness and for the colors.
}

// mpegCodes returns the codes of MPEG-1.
var mpegCodes = sync.OnceValue(func() *codes {
	var list []bitio.Code
	for i, c := range mpegtables.CoefficientCodes {
		symbol := int32(endOfBlock)
		switch {
		case i < mpegtables.CoefficientCount:
			symbol = (int32(mpegtables.CoefficientRuns[i])+1)<<8 | int32(mpegtables.CoefficientLevels[i])
		case i == mpegtables.CoefficientCount:
			symbol = escape
		}
		list = append(list, bitio.Code{Bits: uint32(c.Bits), Length: int(c.Length), Symbol: symbol})
	}
	return &codes{coefficients: bitio.MustVLC(9, list), means: [2]*bitio.VLC{
		bitio.MustVLC(9, mpegtables.List(mpegtables.LumaSizeCodes[:])), bitio.MustVLC(9, mpegtables.List(mpegtables.ChromaSizeCodes[:])),
	}}
})

// blockReader reads the coefficients of blocks.
type blockReader struct {
	bitio.Reader
	*codes
	factors [64]int64
	shift   uint // The number of bits that a product has too many.
	// readEscape reads the distance and the value of a coefficient that has no code.
	readEscape func(r *bitio.Reader) (run, level int32)
	// isExact shows that a coefficient with a code can be even after the multiplication.
	isExact   bool
	lastMeans [3]int32
}

// signed reads a number. If the first bit is 0, the number is negative.
//
// Parameters:
//   - size: the number of bits.
func (r *blockReader) signed(size int32) int32 {
	if size <= 0 {
		return 0
	}
	v := int32(r.Bits(int(size)))
	if v>>(size-1) == 0 {
		v -= 1<<size - 1
	}
	return v
}

// readMean reads the difference of a mean value, and returns the mean value.
//
// Parameters:
//   - number: the number of the block in the macroblock.
func (r *blockReader) readMean(number int) int32 {
	component := max(number-3, 0)
	r.lastMeans[component] += r.signed(r.VLC(r.means[min(component, 1)]))
	return r.lastMeans[component]
}

// readCoefficients reads the coefficients after the first one. It returns false if the data is not correct.
//
// Parameters:
//   - block: the block.
func (r *blockReader) readCoefficients(block *blocks.Block) bool {
	for i := int32(0); ; {
		symbol := r.VLC(r.coefficients)
		if symbol == endOfBlock {
			return true
		}
		if symbol < 0 {
			return false
		}
		run, level, isNegative := symbol>>8, symbol&0xFF, false
		if symbol == escape {
			run, level = r.readEscape(&r.Reader)
			isNegative, level = level < 0, max(level, -level)
		}
		if i += run; i > 63 {
			return false
		}
		position := mpegtables.ZigzagOrder[i]
		v := int64(level) * r.factors[position] >> r.shift
		if symbol == escape || !r.isExact {
			v = (v - 1) | 1
		}
		if symbol != escape {
			isNegative = r.Flag()
		}
		if isNegative {
			v = -v
		}
		block[position] = int16(v)
	}
}

// pixels returns the memory for a block of a macroblock.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the macroblock.
//   - number: the number of the block. The blocks 4 and 5 are in the planes 1 and 2.
func pixels(f *avutil.Frame, x, y, number int) (dst []byte, stride int) {
	plane, scale := max(number-3, 0), 8
	column, row := 0, 0
	if plane == 0 {
		scale, column, row = 16, number&1*8, number>>1*8
	}
	stride = f.Linesize[plane]
	return f.Data[plane][(y*scale+row)*stride+x*scale+column:], stride
}

// writeArts writes the inverse transform that Electronic Arts uses.
//
// Parameters:
//   - dst, stride: the pixels, and the distance between two rows.
//   - block: the coefficients. The function changes them.
func writeArts(dst []byte, stride int, block *blocks.Block) {
	const (
		round = 4
		shift = 4
	)
	block[0] += round
	for i := range 8 {
		b := (*[57]int16)(block[i:])
		if b[8]|b[16]|b[24]|b[32]|b[40]|b[48]|b[56] == 0 {
			v := b[0]
			b[8], b[16], b[24], b[32], b[40], b[48], b[56] = v, v, v, v, v, v, v
			continue
		}
		d0, d1, d2, d3, d4, d5, d6, d7 := transformArts(int32(b[0]), int32(b[8]), int32(b[16]), int32(b[24]), int32(b[32]), int32(b[40]),
			int32(b[48]), int32(b[56]))
		b[0], b[8], b[16], b[24] = int16(d0), int16(d1), int16(d2), int16(d3)
		b[32], b[40], b[48], b[56] = int16(d4), int16(d5), int16(d6), int16(d7)
	}
	for y := range 8 {
		b, row := (*[8]int16)(block[8*y:]), (*[8]byte)(dst[y*stride:])
		d0, d1, d2, d3, d4, d5, d6, d7 := transformArts(int32(b[0]), int32(b[1]), int32(b[2]), int32(b[3]), int32(b[4]), int32(b[5]),
			int32(b[6]), int32(b[7]))
		row[0], row[1], row[2], row[3] = clip(d0>>shift), clip(d1>>shift), clip(d2>>shift), clip(d3>>shift)
		row[4], row[5], row[6], row[7] = clip(d4>>shift), clip(d5>>shift), clip(d6>>shift), clip(d7>>shift)
	}
}

// clip returns the nearest value of a pixel.
//
// Parameters:
//   - v: the value.
func clip(v int32) byte { return byte(min(max(v, 0), 255)) }

// transformArts does the transform for one row or column.
//
// Parameters:
//   - s0 to s7: the coefficients.
func transformArts(s0, s1, s2, s3, s4, s5, s6, s7 int32) (d0, d1, d2, d3, d4, d5, d6, d7 int32) {
	const (
		half = 181 // The square root of 1/2, with 8 more bits.
		c4   = 669 // cos(pi/8) * sqrt(2), with 9 more bits.
		c2   = 277 // sin(pi/8) * sqrt(2)
		c5   = 196 // sin(pi/8)
	)
	a1, a7 := s1+s7, s1-s7
	a5, a3 := s5+s3, s5-s3
	a2, a6 := s2+s6, half*(s2-s6)>>8
	a0, a4 := s0+s4, s0-s4
	first, second := ((c4-c5)*a7-c5*a3)>>9, ((c2+c5)*a3+c5*a7)>>9
	middle := half * (a1 - a5) >> 8
	b0, b1, b2, b3 := first+a1+a5, first+middle, second+middle, second
	e0, e1, e2, e3 := a0+a2+a6, a4+a6, a4-a6, a0-a2-a6
	return e0 + b0, e1 + b1, e2 + b2, e3 + b3, e3 - b3, e2 - b2, e1 - b1, e0 - b0
}

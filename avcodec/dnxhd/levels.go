// Quantizer and codes of the VC-3 (DNxHD and DNxHR) encoder
// Copyright (c) 2007 Baptiste Coudurier <baptiste dot coudurier at smartjog dot com>
// Copyright (c) 2011 MirriAd Ltd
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

// Ported to Go from libavcodec/dnxhdenc.c in FFmpeg 9.1.

package dnxhd

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/base/kernel"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// factors has the numbers that replace the divisions for one quantizer, in the order of the scan.
type factors [64]uint32

// setFactors calculates the factors for all quantizers.
//
// Parameters:
//   - depth: the number of bits of a sample.
//   - isPrecise: whether the levels are four times as large. This is correct for the profiles HQX and 444.
func (s *encoderSettings) setFactors(depth int, isPrecise bool) {
	// The quantizer moves the product of a coefficient and a factor to the right. The number of bits is 21, 18 or 16.
	shift, numerator, extra := 18, uint32(1<<19), 0
	if depth == 8 {
		shift, numerator, extra = 21, 1<<21, 2
	} else if isPrecise {
		shift = 16
	}
	s.scale = uint16(1 << (32 - shift)) // Zero if the shift is 16.
	s.factors = make([][2]factors, s.mostQuantizer)
	for q := 1; q < s.mostQuantizer; q++ {
		for i := 1; i < 64; i++ {
			s.factors[q][0][i] = numerator / (uint32(q) * uint32(s.luma[i])) << extra
			s.factors[q][1][i] = numerator / (uint32(q) * uint32(s.chroma[i])) << extra
		}
	}
}

// quantized has the quantized coefficients of a block, except for the first one.
type quantized struct {
	sizes  [64]uint16 // The absolute values.
	others uint64     // The bit n is 1 if the value n is not zero.
}

// quantizeLevels is the function that quantizes a block. Refer to [quantizeAll].
var quantizeLevels = kernel.New(quantizeAll)

// quantizeAll quantizes the coefficients of a block, except for the first one.
//
// Parameters:
//   - dst: gets the absolute values.
//   - b: the coefficients.
//   - f: the factors. The first one is zero.
//   - scale: a second factor, with a scale of 1<<16. If it is zero, there is no second factor.
func quantizeAll(dst *quantized, b *blocks.Block, f *factors, scale uint16) {
	dst.others = 0
	for i, v := range b {
		size := uint32(max(int32(v), -int32(v))) * f[i] >> 16
		if scale != 0 {
			size = size * uint32(scale) >> 16
		}
		if dst.sizes[i] = uint16(size); size != 0 {
			dst.others |= 1 << i
		}
	}
}

// sumSquares is the function that compares two blocks. Refer to [sumAllSquares].
var sumSquares = kernel.New(sumAllSquares)

// sumAllSquares returns the sum of the squared differences between two blocks. The differences must have 16 bits or less.
//
// Parameters:
//   - a, b: the blocks.
func sumAllSquares(a, b *blocks.Block) (total uint32) {
	for i, v := range a {
		difference := int32(v) - int32(b[i])
		total += uint32(difference * difference)
	}
	return total
}

// levelCode is the code of a coefficient.
type levelCode struct {
	bits uint32 // The code for a positive number.
	size uint8
	sign uint8 // The position of the bit for the sign.
}

// encoderCodes has the codes of a format in the sequence that the encoder needs.
type encoderCodes struct {
	means     [14]bitio.Code // For each number of bits in a difference.
	runs      [64]bitio.Code // For each number of zeros.
	levels    []levelCode    // The index is two times the absolute value, plus one if there are zeros before the coefficient.
	sizes     []uint8        // The sizes of the levels.
	end       bitio.Code     // The end of a block.
	indexBits int
}

// newEncoderCodes makes the codes.
//
// Parameters:
//   - f: the format.
//   - depth: the number of bits of a sample.
func newEncoderCodes(f *format, depth int) *encoderCodes {
	const lowest = 64 // Larger numbers have additional bits, which contain (number-1)/64.
	c := &encoderCodes{levels: make([]levelCode, 32<<depth), sizes: make([]uint8, 32<<depth), indexBits: f.indexBits}
	for _, code := range f.means.list {
		c.means[code.Symbol] = code
	}
	for _, code := range f.runs.list {
		c.runs[code.Symbol] = code
	}
	var list [lowest + 1][1 << flagBits]bitio.Code // For each level and its flags.
	for _, code := range f.levels.list {
		list[code.Symbol>>(flagBits+1)][code.Symbol&(1<<flagBits-1)] = code
	}
	c.end = list[0][0]
	for i := 2; i < len(c.levels); i++ {
		level, flags, more := i>>1, i&1*hasRun, 0
		if level > lowest {
			more = (level - 1) / lowest
			level -= more * lowest
			flags |= hasMoreBits
		}
		code := list[level][flags]
		l := levelCode{code.Bits << 1, uint8(code.Length + 1), 0}
		if more != 0 {
			l = levelCode{l.bits<<f.indexBits | uint32(more), l.size + uint8(f.indexBits), uint8(f.indexBits)}
		}
		c.levels[i], c.sizes[i] = l, l.size
	}
	return c
}

// meanSize returns the number of bits for a first coefficient.
//
// Parameters:
//   - difference: the difference from the last one of the same plane.
func (c *encoderCodes) meanSize(difference int) int {
	n := bits.Len(uint(max(difference, -difference)))
	return c.means[n].Length + n
}

// writeMean writes a first coefficient.
//
// Parameters:
//   - w: gets the bits.
//   - difference: refer to [encoderCodes.meanSize].
func (c *encoderCodes) writeMean(w *bitio.Writer, difference int) {
	n := bits.Len(uint(max(difference, -difference)))
	code := c.means[n]
	if difference < 0 {
		difference--
	}
	w.Bits(code.Length+n, code.Bits<<n|uint32(difference)&(1<<n-1))
}

// size returns the number of bits for the other coefficients of a block, without the end of the block.
//
// Parameters:
//   - q: the quantized coefficients.
func (c *encoderCodes) size(q *quantized) (total int) {
	last := 0
	for others := q.others; others != 0; others &= others - 1 {
		i := bits.TrailingZeros64(others)
		zeros := i - last - 1
		last = i
		hasZeros := 0
		if zeros > 0 {
			hasZeros = 1
		}
		total += int(c.sizes[int(q.sizes[i&63])*2+hasZeros]) + c.runs[zeros&63].Length
	}
	return total
}

// write writes the other coefficients of a block and the end of the block.
//
// Parameters:
//   - w: gets the bits.
//   - b: the coefficients. The function uses only their signs.
//   - q: the quantized coefficients.
func (c *encoderCodes) write(w *bitio.Writer, b *blocks.Block, q *quantized) {
	last := 0
	for others := q.others; others != 0; others &= others - 1 {
		i := bits.TrailingZeros64(others)
		zeros := i - last - 1
		last = i
		hasZeros := 0
		if zeros > 0 {
			hasZeros = 1
		}
		code := c.levels[int(q.sizes[i&63])*2+hasZeros]
		w.Bits(int(code.size), code.bits|uint32(uint16(b[i&63])>>15)<<code.sign)
		if zeros > 0 {
			w.Bits(c.runs[zeros].Length, c.runs[zeros].Bits)
		}
	}
	w.Bits(c.end.Length, c.end.Bits)
}

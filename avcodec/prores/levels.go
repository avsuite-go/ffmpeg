// Quantizer and codes of the Apple ProRes encoders
// Copyright (c) 2011 Anatoliy Wasserman
// Copyright (c) 2012 Konstantin Shishkov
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

// Ported to Go from libavcodec/proresenc_kostya.c in FFmpeg 9.1.

package prores

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/base/kernel"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

const (
	largestQuantizer = 128
	meanOffset       = 0x4000 // The coded value of a first coefficient is smaller by this number.
)

// coefficients has the coefficients of one plane of a slice.
//
// The bitstream has the coefficients with the same position together. Thus the first index is the position in the scan, and the
// second index is the number of the block. All values in a row have the same divisor.
type coefficients struct {
	rows  [64][mostBlocks]int16
	count int // The number of blocks.
}

// add transforms the pixels of a block and adds the coefficients.
//
// Parameters:
//   - b: the pixels. The function changes them.
//   - order: the order of the coefficients.
func (c *coefficients) add(b *blocks.Block, order *[64]uint8) {
	blocks.ForwardDeep.Best(b)
	column := c.count % mostBlocks
	for i, at := range order {
		c.rows[i][column] = b[at&63]
	}
	c.count++
}

// addPixels adds a block with pixels of a plane. If a part of the block is outside of the picture, it repeats the last pixels.
//
// Parameters:
//   - f: the field.
//   - plane: the number of the plane.
//   - width: the width of the plane.
//   - x, y: the position of the block.
//   - order: the order of the coefficients.
func (c *coefficients) addPixels(f *field, plane, width, x, y int, order *[64]uint8) {
	var b blocks.Block
	pixels, stride := avutil.View[int16](avutil.Bytes(f.planes[plane])), f.strides[plane]
	if x+8 <= width && y+8 <= f.height {
		for row := range 8 {
			*(*[8]int16)(b[row*8:]) = [8]int16(pixels[(y+row)*stride+x:])
		}
	} else {
		for row := range 8 {
			line := pixels[min(y+row, f.height-1)*stride:][:width]
			for column := range 8 {
				b[row*8+column] = line[min(x+column, width-1)]
			}
		}
	}
	c.add(&b, order)
}

// load reads macroblocks with four blocks.
//
// Parameters:
//   - f, plane, width, order: refer to [coefficients.addPixels].
//   - x, y: the position of the first macroblock.
//   - count: the number of macroblocks.
//   - rowsFirst: whether the second block is to the right of the first one. If not, it is below.
func (c *coefficients) load(f *field, plane, width, x, y, count int, rowsFirst bool, order *[64]uint8) {
	c.count = 0
	right, down := 8, 0
	if !rowsFirst {
		right, down = 0, 8
	}
	for ; count > 0; count-- {
		c.addPixels(f, plane, width, x, y, order)
		c.addPixels(f, plane, width, x+right, y+down, order)
		c.addPixels(f, plane, width, x+down, y+right, order)
		c.addPixels(f, plane, width, x+8, y+8, order)
		x += 16
	}
}

// loadNarrow reads macroblocks with two blocks. The coefficients are zero if a macroblock is fully outside of the picture.
//
// Parameters: refer to [coefficients.load].
func (c *coefficients) loadNarrow(f *field, plane, width, x, y, count int, order *[64]uint8) {
	c.count = 0
	for ; count > 0; count-- {
		if x >= width {
			c.add(new(blocks.Block), order)
			c.add(new(blocks.Block), order)
			continue
		}
		c.addPixels(f, plane, width, x, y, order)
		c.addPixels(f, plane, width, x, y+8, order)
		x += 8
	}
}

// divisor contains a divisor and the numbers that replace the division by a multiplication. The quotient is
// (2*v*factor >> 16) * scale >> 16. It is correct for all values with 15 bits. The scale is a power of two: a shift by a number that
// is not a constant is slow in the vector code.
type divisor struct{ value, factor, scale uint16 }

// divisors has the divisor for each position in the scan.
type divisors [64]divisor

// newDivisors makes the divisors for a quantizer.
//
// Parameters:
//   - matrix: the matrix, in the order of the rows.
//   - order: the order of the coefficients.
//   - q: the quantizer.
func newDivisors(matrix, order *[64]uint8, q int) (d divisors) {
	for i, at := range order {
		value := int(matrix[at]) * q
		shift := bits.Len(uint(value - 1))
		d[i] = divisor{uint16(value), uint16((1<<(15+shift) + value - 1) / value), 1 << (16 - shift)}
	}
	return d
}

// first returns the divisor for the first coefficients.
func (d *divisors) first() int32 { return int32(d[0].value) }

// quantized has the quantized coefficients, except for the first ones.
type quantized struct {
	sizes  [64][mostBlocks]uint16 // The absolute values. A row is not valid if all values are zero.
	others [64]uint32             // The bit n of a number is 1 if the value n in the row is not zero.
}

// quantizeLevels is the function that quantizes the coefficients. Refer to [quantizeAll].
var quantizeLevels = kernel.New(quantizeAll)

// quantizeAll quantizes the coefficients, except for the first ones. It returns the sum of the absolute remainders.
//
// Parameters:
//   - dst: gets the absolute values.
//   - c: the coefficients.
//   - d: the divisors.
func quantizeAll(dst *quantized, c *coefficients, d *divisors) (remainders int) {
	for i := 1; i < len(c.rows); i++ {
		others := uint32(0)
		for n, v := range c.rows[i][:c.count] {
			size := uint16(max(int32(v), -int32(v)))
			level := uint16(uint32(size<<1) * uint32(d[i].factor) >> 16 * uint32(d[i].scale) >> 16)
			dst.sizes[i][n] = level
			remainders += int(size - level*d[i].value)
			if level != 0 {
				others |= 1 << n
			}
		}
		dst.others[i] = others
	}
	return remainders
}

// code returns the bits and the size of the code for a number. It is the inverse of [codebook.read].
//
// Parameters:
//   - v: the number.
func (c *codebook) code(v uint32) (code uint32, size int) {
	switchBits, rice, golomb := int(c.switchBits)+1, uint(c.rice), uint(c.golomb)
	if limit := uint32(switchBits) << rice; v >= limit {
		v += 1<<golomb - limit
		return v, 2*bits.Len32(v) - 1 - int(golomb) + switchBits
	}
	return 1<<rice | v&(1<<rice-1), int(v>>rice) + 1 + int(rice)
}

// codeSizes has the sizes of the codes for the smallest numbers. The search for the best quantizer needs only the sizes.
type codeSizes [64]uint8

// These are the sizes for [runBooks] and [levelBooks].
var runSizes, levelSizes = newSizes(runBooks[:]), newSizes(levelBooks[:])

// newSizes calculates the sizes.
//
// Parameters:
//   - books: the codes.
func newSizes(books []codebook) []codeSizes {
	sizes := make([]codeSizes, len(books))
	for i := range books {
		for v := range sizes[i] {
			_, size := books[i].code(uint32(v))
			sizes[i][v] = uint8(size)
		}
	}
	return sizes
}

// size returns the size of the code for a number.
//
// Parameters:
//   - v: the number.
//   - book: the code.
func (s *codeSizes) size(v uint32, book *codebook) int {
	if v < uint32(len(s)) {
		return int(s[v])
	}
	_, size := book.code(v)
	return size
}

// eachMean calculates the numbers for the first coefficients of the blocks.
//
// Parameters:
//   - c: the coefficients.
//   - scale: the divisor.
//   - use: gets each number and its code.
func (c *coefficients) eachMean(scale int32, use func(code uint32, size int)) {
	previous := (int32(c.rows[0][0]) - meanOffset) / scale
	use(firstMean.code(bitio.Zigzag(previous)))
	last, sign := uint32(5), int32(0)
	for _, v := range c.rows[0][1:c.count] {
		mean := (int32(v) - meanOffset) / scale
		difference := mean - previous
		n := bitio.Zigzag((difference ^ sign) - sign)
		use(meanBooks[last].code(n))
		last, sign, previous = min(n, uint32(len(meanBooks)-1)), difference>>31, mean
	}
}

// writePlane writes the coefficients of a plane.
//
// Parameters:
//   - w: gets the bits.
//   - c: the coefficients.
//   - q: the quantized coefficients.
//   - scale: the divisor for the first coefficients.
func writePlane(w *bitio.Writer, c *coefficients, q *quantized, scale int32) {
	c.eachMean(scale, func(code uint32, size int) { w.Bits(size, code) })
	run, level, last := 4, 2, c.count-1
	for i := 1; i < len(q.others); i++ {
		for others := q.others[i]; others != 0; others &= others - 1 {
			n := bits.TrailingZeros32(others)
			zeros, size := i*c.count+n-last-1, uint32(q.sizes[i][n])
			last += zeros + 1
			first, firstSize := runBooks[run].code(uint32(zeros))
			second, secondSize := levelBooks[level].code(size - 1)
			w.Bits(firstSize, first)
			w.Bits(secondSize+1, second<<1|uint32(uint16(c.rows[i][n])>>15))
			run, level = min(zeros, len(runBooks)-1), min(int(size), len(levelBooks)-1)
		}
	}
}

// measurePlane returns the number of bits that [writePlane] writes.
//
// Parameters:
//   - c, q, scale: refer to writePlane.
//   - most: the largest useful size. The function stops if the size is larger, and then the result is too small.
func measurePlane(c *coefficients, q *quantized, scale int32, most int) (total int) {
	c.eachMean(scale, func(_ uint32, size int) { total += size })
	run, level, last := 4, 2, c.count-1
	for i := 1; i < len(q.others) && total <= most; i++ {
		for others := q.others[i]; others != 0; others &= others - 1 {
			n := bits.TrailingZeros32(others)
			zeros, size := i*c.count+n-last-1, uint32(q.sizes[i][n])
			last += zeros + 1
			total += runSizes[run].size(uint32(zeros), &runBooks[run]) + levelSizes[level].size(size-1, &levelBooks[level]) + 1
			run, level = min(zeros, len(runBooks)-1), min(int(size), len(levelBooks)-1)
		}
	}
	return total
}

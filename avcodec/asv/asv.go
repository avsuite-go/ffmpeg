// ASUS V1 and V2 codec
// Copyright (c) 2003 Michael Niedermayer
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

// Ported to Go from libavcodec/asv.c in FFmpeg 9.1.

// Package asv decodes and encodes the two video formats of the ASUS cameras and video cards. All pictures are independent. A
// macroblock has six blocks of 8x8 coefficients, and the coefficients are in groups of four.
package asv

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// size is the number of rows and columns in a macroblock.
const size = 16

// groups1 is the largest number of groups in a block of version 1. The other coefficients are zero.
const groups1 = 10

// blockCount is the number of blocks in a macroblock.
const blockCount = 6

// Some symbols of the codes.
const (
	endOfBlock = 16 // This is a pattern that ends a block in version 1.
	escape1    = 3  // The complete level comes after this symbol in version 1.
	escape2    = 31 // The complete level comes after this symbol in version 2.
)

// order has the positions of the coefficients. Four coefficients that come together are in one group.
var order = [64]uint8{
	0x00, 0x08, 0x01, 0x09, 0x10, 0x18, 0x11, 0x19, 0x02, 0x0A, 0x03, 0x0B, 0x12, 0x1A, 0x13, 0x1B,
	0x04, 0x0C, 0x05, 0x0D, 0x20, 0x28, 0x21, 0x29, 0x06, 0x0E, 0x07, 0x0F, 0x14, 0x1C, 0x15, 0x1D,
	0x22, 0x2A, 0x23, 0x2B, 0x30, 0x38, 0x31, 0x39, 0x16, 0x1E, 0x17, 0x1F, 0x24, 0x2C, 0x25, 0x2D,
	0x32, 0x3A, 0x33, 0x3B, 0x26, 0x2E, 0x27, 0x2F, 0x34, 0x3C, 0x35, 0x3D, 0x36, 0x3E, 0x37, 0x3F,
}

// The codes for the patterns. A pattern has one bit for each coefficient of a group. The bit is one if the coefficient is not zero, and
// the first coefficient has the highest bit.
var (
	patterns1 = bitio.Codes(
		[]uint8{2, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 2, 5},
		[]uint8{0x2, 0x7, 0xB, 0x3, 0xD, 0x5, 0x9, 0x1, 0xE, 0x6, 0xA, 0x2, 0xC, 0x4, 0x8, 0x3, 0xF})
	firstPatterns2 = bitio.Codes( // These are for the first group, which has the mean.
		[]uint8{2, 4, 4, 4, 3, 4, 3, 2},
		[]uint8{0x2, 0xB, 0xF, 0x3, 0x5, 0x7, 0x1, 0x0})
	patterns2 = bitio.Codes(
		[]uint8{2, 6, 4, 6, 3, 6, 6, 6, 3, 6, 4, 5, 4, 4, 4, 4},
		[]uint8{0x00, 0x37, 0x05, 0x17, 0x02, 0x27, 0x0F, 0x07, 0x06, 0x2F, 0x01, 0x1F, 0x09, 0x0D, 0x0B, 0x03})
)

// levels1 has the codes for the levels from -3 to 3.
var levels1 = bitio.Codes([]uint8{4, 3, 2, 3, 2, 3, 4}, []uint8{3, 3, 3, 0, 2, 2, 2})

// levels2 has the codes for the levels from -31 to 31.
var levels2 = makeLevels2()

// makeLevels2 returns the codes for the levels in version 2. A code starts with its lowest bit. The number of zeros at its start shows its
// length. Then there is a one, a number that shows the size of the level, and the sign, which is one for a negative level.
func makeLevels2() []bitio.Code {
	codes := make([]bitio.Code, 2*escape2+1)
	codes[escape2] = bitio.Code{Length: 5, Symbol: escape2}
	for zeros, first := 0, 1; first <= escape2; zeros, first = zeros+1, 2*first {
		for i := range first {
			value := uint32(i<<1|1) << zeros
			length, level := 2+2*zeros, first+i
			codes[escape2+level] = bitio.Code{Bits: value, Length: length, Symbol: int32(escape2 + level)}
			codes[escape2-level] = bitio.Code{Bits: value | 1<<(length-1), Length: length, Symbol: int32(escape2 - level)}
		}
	}
	return codes
}

// macroblock is one macroblock of a picture.
type macroblock struct {
	x, y          int // The position in pixels.
	width, height int // The size of the visible part.
}

// macroblocks calls a function for each macroblock, in the order of the stream. The macroblocks that are only partially visible at the
// right side come after all complete ones. Those at the bottom are the last ones.
//
// Parameters:
//   - width, height: the size of the picture.
//   - visit: the function. If it returns false, there are no more calls.
func macroblocks(width, height int, visit func(m macroblock) bool) bool {
	whole, wholeRows := width/size*size, height/size*size
	area := func(left, top, right, bottom int) bool {
		for y := top; y < bottom; y += size {
			for x := left; x < right; x += size {
				if !visit(macroblock{x, y, min(right-x, size), min(bottom-y, size)}) {
					return false
				}
			}
		}
		return true
	}
	return area(0, 0, whole, wholeRows) && area(whole, 0, width, wholeRows) && area(0, wholeRows, width, height)
}

// block returns the memory of a block, and the size of its visible part. This size is not positive if the block is not visible.
//
// Parameters:
//   - f: the picture.
//   - i: the number of the block. The blocks 4 and 5 are in the planes 1 and 2.
func (m macroblock) block(f *avutil.Frame, i int) (pixels []byte, stride, width, height int) {
	const half = size / 2
	plane, x, y := 0, m.x+i&1*half, m.y+i>>1*half
	width, height = m.width-i&1*half, m.height-i>>1*half
	if i >= 4 {
		plane, x, y = i-3, m.x/2, m.y/2
		width, height = (m.width+1)/2, (m.height+1)/2
	}
	stride = f.Linesize[plane]
	if width > 0 && height > 0 || len(f.Data[plane]) >= (y+half)*stride {
		pixels = f.Data[plane][y*stride+x:]
	}
	return pixels, stride, min(width, half), min(height, half)
}

// format has the properties of one of the two versions.
type format struct {
	id       avcodec.ID
	longName string
	scale    int // The factors of the coefficients have this precision.
	usual    int // The decoder uses this quality if the stream has none.
}

// formats has the two versions.
var formats = [2]format{
	{"asv1", "ASUS V1", 1, 6},
	{"asv2", "ASUS V2", 2, 10},
}

// weight returns the weight of a coefficient. The factor of a coefficient is its weight divided by the quality.
//
// Parameters:
//   - position: the position in the block.
func (f *format) weight(position uint8) int32 {
	return int32(32 * f.scale * int(mpegtables.IntraMatrix[position]))
}

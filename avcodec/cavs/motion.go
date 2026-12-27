// Motion compensation of Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavsdsp.c and libavcodec/cavs.c in FFmpeg 9.1.

package cavs

import (
	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

// quarterTaps has the filters for one, two and three quarters of a pixel.
var quarterTaps = [4]blocks.Taps{{}, {-1, -2, 96, 42, -7, 0}, {0, -16, 80, 80, -16, 0}, {0, -7, 42, 96, -2, -1}}

// crossFilter calculates pixels that are between the pixels in the two directions. The rows are first. The results of the rows have
// 16 bits, and can overflow in the same way as in FFmpeg.
type crossFilter struct {
	rows, columns [6]int16
	whole         int32 // The factor of the nearest pixel.
	shift         uint8
}

// round returns the number to add before the shift.
func (f *crossFilter) round() int32 { return 1 << (f.shift - 1) }

// These are the factors of the filters without the scale of [blocks.Taps].
var (
	tapsOne   = [6]int16{-1, -2, 96, 42, -7, 0}
	tapsHalf  = [6]int16{0, -1, 5, 5, -1, 0}
	tapsThree = [6]int16{0, -7, 42, 96, -2, -1}
)

// crossFilters gives the filter for the quarters of a pixel. The index is horizontal and vertical, and the two are 1 or more.
var crossFilters = [4][4]crossFilter{
	1: {1: {tapsHalf, tapsHalf, 64, 7}, 2: {tapsOne, tapsHalf, 0, 10}, 3: {tapsHalf, tapsHalf, 64, 7}},
	2: {1: {tapsHalf, tapsOne, 0, 10}, 2: {tapsHalf, tapsHalf, 0, 6}, 3: {tapsHalf, tapsThree, 0, 10}},
	3: {1: {tapsHalf, tapsHalf, 64, 7}, 2: {tapsThree, tapsHalf, 0, 10}, 3: {tapsHalf, tapsHalf, 64, 7}},
}

// moveCross is the table of the versions of [moveCrossPlain].
var moveCross = kernel.New(moveCrossPlain)

// moveCrossPlain predicts a block that moves in the two directions by a part of a pixel.
//
// Parameters:
//   - dst, dstStride: gets the block.
//   - src, srcStride: the pixels, from the pixel that is two columns and two rows before the block.
//   - whole: the position in src of the pixel that is the nearest one to the first result.
//   - size: the number of columns and rows, 8 or 16.
//   - f: the filter.
func moveCrossPlain(dst, src []byte, dstStride, srcStride, whole, size int, f *crossFilter) {
	var middle [macroblockSize * (macroblockSize + 5)]int16
	for y := range size + 5 {
		in, out := src[y*srcStride:][:size+5], middle[y*macroblockSize:][:size]
		for x := range out {
			var sum int32
			for i, factor := range f.rows {
				sum += int32(factor) * int32(in[x+i])
			}
			out[x] = int16(sum)
		}
	}
	round := f.round()
	for y := range size {
		out, nearest := dst[y*dstStride:][:size], src[whole+y*srcStride:][:size]
		for x := range out {
			sum := round + f.whole*int32(nearest[x])
			for i, factor := range f.columns {
				sum += int32(factor) * int32(middle[(y+i)*macroblockSize+x])
			}
			out[x] = clipByte(sum >> f.shift)
		}
	}
}

// predict predicts the pixels of a macroblock from the references.
//
// Parameters:
//   - k: the type of the macroblock.
func (d *decoder) predict(k kind) {
	if k.divisions() == (divisions{}) {
		d.predictPart(0, 0, macroblockSize)
		return
	}
	for i := range 4 {
		d.predictPart(i&1, i>>1, macroblockSize/2)
	}
}

// predictPart predicts a square part of a macroblock from one reference or from two.
//
// Parameters:
//   - column, row: the position of the first quarter.
//   - size: the number of columns.
func (d *decoder) predictPart(column, row, size int) {
	at := first + column + row*columns
	average := 0
	if v := &d.vectors[at]; v.reference >= 0 {
		d.predictSquare(d.references[v.reference], v, column, row, size, average)
		average = 1
	}
	if v := &d.vectors[at+backward]; v.reference >= 0 {
		d.predictSquare(d.references[0], v, column, row, size, average)
	}
}

// predictSquare predicts a square from one reference.
//
// Parameters:
//   - from: the reference.
//   - v: the vector.
//   - column, row, size: refer to [decoder.predictPart].
//   - average: 1 to calculate the average with the prediction that is already there, and 0 to replace it.
func (d *decoder) predictSquare(from *reference, v *vector, column, row, size, average int) {
	if from.Frame == nil {
		return // As in FFmpeg, a damaged stream can use a reference that does not exist.
	}
	half := macroblockSize / 2
	// The unit is a quarter of a pixel for the luma, and an eighth of a pixel for the chroma.
	x, y := int(v.x)+(d.x*macroblockSize+column*half)*4, int(v.y)+(d.y*macroblockSize+row*half)*4

	dst, stride := d.target(0)
	dst = dst[column*half+row*half*stride:]
	src, srcStride := from.planes[0].Block(x>>2-2, y>>2-2, size+5, size+5, d.spare, macroblockSize+5)
	center := src[2*srcStride+2:]
	out, outStride := dst, stride
	if average != 0 && (x|y)&3 != 0 {
		out, outStride = d.second, macroblockSize
	}
	switch partX, partY := x&3, y&3; {
	case partX|partY == 0:
		if average != 0 {
			blocks.AverageRoundUp(dst, stride, center, srcStride, size)
			break
		}
		blocks.CopyBlock(dst, center, stride, srcStride, size, size)
	case partY == 0:
		blocks.Interpolator.Best(out, src[2*srcStride:], outStride, srcStride, 1, size, size, &quarterTaps[partX])
	case partX == 0:
		blocks.Interpolator.Best(out, src[2:], outStride, srcStride, srcStride, size, size, &quarterTaps[partY])
	default:
		whole := (2+partY>>1)*srcStride + 2 + partX>>1
		moveCross.Best(out, src, outStride, srcStride, whole, size, &crossFilters[partX][partY])
	}
	if average != 0 && (x|y)&3 != 0 {
		blocks.AverageRoundUp(dst, stride, out, outStride, size)
	}

	size /= 2
	half /= 2
	table := 0
	if size == 4 {
		table = 1
	}
	for i := 1; i <= 2; i++ {
		dst, stride := d.target(i)
		// The functions use the same stride for the two blocks.
		src, _ := from.planes[i].Block(x>>3, y>>3, size+1, size+1, d.spare, stride)
		blocks.EighthPels[average][table].Best(dst[column*half+row*half*stride:], src, stride, x&7, y&7, 32)
	}
}

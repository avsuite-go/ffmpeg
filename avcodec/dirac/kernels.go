// The functions of Dirac for many pixels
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

// Ported to Go from libavcodec/diracdsp.c in FFmpeg 9.1.

package dirac

import (
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

// halfTaps is the number of pixels before a position between two pixels that the filter uses. It uses the same number after it.
const halfTaps = 4

// These are the tables of the functions that have versions with vectors.
var (
	filterHalf = kernel.New[func(dst []byte, rows *[2 * halfTaps][]byte)](filterHalfPlain)
	mixSamples = kernel.New[func(dst []byte, samples *[4]sample, count, width, height int)](mixSamplesPlain)
	accumulate = kernel.New[func(sums []uint16, stride int, pix []byte, pixStride int, overlap []uint8, width, height int)](
		accumulatePlain)
	addRow   = kernel.New[func(dst []byte, sums []uint16, residual []int16)](addRowPlain)
	putWords = kernel.New[func(dst []byte, src []int16)](putWordsPlain)
)

// filterHalfPlain calculates the pixels between two rows or two columns.
//
// Parameters:
//   - dst: gets the pixels.
//   - rows: the pixels around the position. For columns, each row starts one pixel after the row before it.
func filterHalfPlain(dst []byte, rows *[2 * halfTaps][]byte) {
	var r [2 * halfTaps][]byte
	for i := range r {
		r[i] = rows[i][:len(dst)]
	}
	for x := range dst {
		pair := func(i int) int32 { return int32(r[halfTaps-1-i][x]) + int32(r[halfTaps+i][x]) }
		dst[x] = clamp((21*pair(0) - 7*pair(1) + 3*pair(2) - pair(3) + 16) >> 5)
	}
}

// mixSamplesPlain calculates the weighted average of blocks.
//
// Parameters:
//   - dst: gets the block. The distance between two rows is [maxBlock].
//   - samples: the blocks. The sum of their factors is 16.
//   - count: the number of blocks, 2 or 4.
//   - width, height: the size of the block.
func mixSamplesPlain(dst []byte, samples *[4]sample, count, width, height int) {
	for y := range height {
		out := dst[y*maxBlock:][:width]
		var rows [4][]byte
		for i, s := range samples[:count] {
			rows[i] = s.pix[y*s.stride:][:width]
		}
		for x := range out {
			sum := int32(8)
			for i := range count {
				sum += int32(rows[i][x]) * samples[i].factor
			}
			out[x] = uint8(sum >> 4)
		}
	}
}

// accumulatePlain adds a block to the sums.
//
// Parameters:
//   - sums, stride: the sums.
//   - pix, pixStride: the block.
//   - overlap: the weight of each pixel. The distance between two rows is [maxBlock].
//   - width, height: the size of the block.
func accumulatePlain(sums []uint16, stride int, pix []byte, pixStride int, overlap []uint8, width, height int) {
	for y := range height {
		out, in, factors := sums[y*stride:][:width], pix[y*pixStride:][:width], overlap[y*maxBlock:][:width]
		for x, v := range in {
			out[x] += uint16(v) * uint16(factors[x])
		}
	}
}

// addRowPlain writes a row of pixels of a predicted picture.
//
// Parameters:
//   - dst: gets the pixels.
//   - sums: the weighted sums of the predicted pixels.
//   - residual: the differences from the prediction.
func addRowPlain(dst []byte, sums []uint16, residual []int16) {
	sums, residual = sums[:len(dst)], residual[:len(dst)]
	for x := range dst {
		dst[x] = clamp((int32(sums[x])+1<<(weightShift-1))>>weightShift + int32(residual[x]))
	}
}

// putWordsPlain writes a row of pixels of a picture without references.
//
// Parameters:
//   - dst: gets the pixels.
//   - src: the pixels, relative to the middle of the range.
func putWordsPlain(dst []byte, src []int16) {
	src = src[:len(dst)]
	for x, v := range src {
		dst[x] = clamp(int32(v) + 128)
	}
}

// put implements [store].
//
// Parameters:
//   - dst, dstStride: the plane of the picture.
//   - width, height: the size of the plane.
//   - stride: the distance between two rows of coefficients.
//   - depth: the number of bits in a pixel.
func (c *coefficients[T]) put(dst []byte, dstStride, width, height, stride, depth int) {
	for y := range height {
		switch src := any(c.data[y*stride:][:width]).(type) {
		case []int16:
			putWords.Best(dst[y*dstStride:][:width], src)
		case []int32:
			out := avutil.View[uint16](dst[y*dstStride:])[:width]
			for x, v := range src {
				out[x] = uint16(min(max(v+1<<(depth-1), 0), 1<<depth-1))
			}
		}
	}
}

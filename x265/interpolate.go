// The interpolation filters of the x265 encoder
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

// Ported to Go from common/ipfilter.cpp in x265 4.2, commit e444744c.

package x265

import "github.com/avsuite-go/kernels/ffmpeg/h26x"

// The package h26x has the functions for the interpolation, because the decoder for HEVC makes the same predictions. Its precise
// values are 8192 larger than the values in the original encoder, but the predictions are the same.

// interpolationFilter has the coefficients of a filter. The coefficient with the index 3 is for the pixel at the position of the output.
type interpolationFilter = [8]int8

// preciseStride is the distance between two rows of a precise prediction.
const preciseStride = maxCUSize

// preciseValues is a prediction that has more bits than a pixel.
type preciseValues [maxCUSize * preciseStride]int16

// interpolationMemory has the temporary values of an interpolation.
type interpolationMemory struct {
	predictions [2]preciseValues
	rows        [(maxCUSize + h26x.MarginBefore + h26x.MarginAfter) * preciseStride]int16 // The output of the horizontal filter.
}

// predictPrecise makes a precise prediction.
//
// Parameters:
//   - list: The number of the prediction, 0 or 1.
//   - src, at, strideS: The picture, the position of the block and the distance between the rows.
//   - across, down: The horizontal and the vertical filter, or nil.
//   - width, height: The size of the block.
//   - depth: The number of bits of a pixel.
//   - memory: The output and the temporary values.
func predictPrecise[P sample](list int, src []P, at, strideS int, across, down *interpolationFilter, width, height, depth int, memory *interpolationMemory) {
	first := at - h26x.MarginBefore*strideS - h26x.MarginBefore
	h26x.Best[P]().Interpolate(memory.block(list), h26x.Block[P]{Pix: src[first:], Stride: strideS}, width, height, across, down, uint(depth), memory.rows[:])
}

// block returns a prediction as a block for the package h26x.
//
// Parameters:
//   - list: The number of the prediction.
func (m *interpolationMemory) block(list int) h26x.Block[int16] {
	return h26x.Block[int16]{Pix: m.predictions[list][:], Stride: preciseStride}
}

// interpolate makes a block at a position between the pixels.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, at, strideS, across, down, width, height, depth, memory: Refer to predictPrecise.
func interpolate[P sample](dst []P, strideD int, src []P, at, strideS int, across, down *interpolationFilter, width, height, depth int, memory *interpolationMemory) {
	if across == nil && down == nil {
		copyBlock(dst, strideD, src[at:], strideS, width, height)
		return
	}
	predictPrecise(0, src, at, strideS, across, down, width, height, depth, memory)
	h26x.Best[P]().Round(h26x.Block[P]{Pix: dst, Stride: strideD}, memory.block(0), width, height, uint(interpolationPrecision-depth), 1<<depth-1)
}

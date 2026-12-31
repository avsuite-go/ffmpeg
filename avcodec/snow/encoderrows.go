// Fast functions of the Snow encoder
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.
// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.

package snow

import "github.com/avsuite-go/kernels/base/kernel"

// These are the tables of the functions that have versions with vectors.
var (
	mixBlocks = kernel.New[func(dst []int16, stride int, parts *[4]part, size, width, height int)](mixBlocksPlain)
	blend     = kernel.New[func(dst, src []uint8, weights []uint16, base []int16)](blendPlain)
	subtract  = kernel.New[func(dst []int32, src []uint8, prediction []int16, shift int)](subtractPlain)
	addRow    = kernel.New[func(dst []uint8, residual, prediction []int16)](addRowPlain)
	narrow    = kernel.New[func(dst []int16, src []int32)](narrowPlain)
	sumScaled = kernel.New[func(row []int16, factor int32) uint32](sumScaledPlain)
)

// mixBlocksPlain calculates the average of blocks that overlap. Refer to [joinBlocks].
//
// Parameters:
//   - dst, stride: get the predictions with [fractionBits] bits after the point.
//   - parts: the blocks.
//   - size: the distance between two rows of the weights.
//   - width, height: the size of the block.
func mixBlocksPlain(dst []int16, stride int, parts *[4]part, size, width, height int) {
	for y := range height {
		out := dst[y*stride:][:width]
		for x := range out {
			total := int32(0)
			for i := range parts {
				p := &parts[i]
				total += int32(p.pix[y*p.stride+x]) * int32(p.weights[y*size+x])
			}
			out[x] = int16(total >> 2)
		}
	}
}

// blendPlain adds a row of a block to the sum of the other blocks at the same position.
//
// Parameters:
//   - dst: gets the pixels.
//   - src: the row.
//   - weights: the weights. A weight of 256 is 1.
//   - base: the sum of the other blocks with [fractionBits] bits after the point.
func blendPlain(dst, src []uint8, weights []uint16, base []int16) {
	src, weights, base = src[:len(dst)], weights[:len(dst)], base[:len(dst)]
	for x, v := range src {
		own := (int32(v)*int32(weights[x]) + 1<<(fractionBits-1)) >> fractionBits
		dst[x] = clip((own + int32(base[x])) >> fractionBits)
	}
}

// subtractPlain calculates the difference between the pixels and the prediction.
//
// Parameters:
//   - dst: gets the differences with [fractionBits] bits after the point.
//   - src: the pixels.
//   - prediction: refer to [mixBlocks].
//   - shift: the number of bits to add after the point. If it is negative, the results are the nearest integers.
func subtractPlain(dst []int32, src []uint8, prediction []int16, shift int) {
	src, prediction = src[:len(dst)], prediction[:len(dst)]
	for x, v := range src {
		difference := int32(v)<<fractionBits - int32(prediction[x])
		if shift < 0 {
			dst[x] = (difference + 1<<(fractionBits-1) - 1) >> fractionBits
		} else {
			dst[x] = difference << (shift & 31)
		}
	}
}

// addRowPlain adds the prediction to a row of a plane.
//
// Parameters:
//   - dst: gets the pixels.
//   - residual: the results of the transform.
//   - prediction: refer to [mixBlocks].
func addRowPlain(dst []uint8, residual, prediction []int16) {
	residual, prediction = residual[:len(dst)], prediction[:len(dst)]
	for x, v := range residual {
		dst[x] = clip((int32(v) + int32(prediction[x]) + 1<<(fractionBits-1)) >> fractionBits)
	}
}

// narrowPlain copies the lowest 16 bits of numbers.
//
// Parameters:
//   - dst: gets the numbers.
//   - src: the numbers.
func narrowPlain(dst []int16, src []int32) {
	src = src[:len(dst)]
	for x, v := range src {
		dst[x] = int16(v)
	}
}

// sumScaledPlain returns the sum of the sizes of numbers. The function first multiplies each size and removes the fraction.
//
// Parameters:
//   - row: the numbers.
//   - factor: the factor with 16 bits after the point.
func sumScaledPlain(row []int16, factor int32) (sum uint32) {
	for _, v := range row {
		sum += uint32(max(int32(v), -int32(v)) * factor >> 16)
	}
	return sum
}

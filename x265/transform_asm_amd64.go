// The use of the assembly code in the x265 encoder: transforms and coefficients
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

//go:build !purego

package x265

import (
	"math/bits"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/internal/hevcdct"
)

// forwardFourAsm makes the coefficients of a block of 4x4 differences.
//
// Parameters:
//   - dst: The output, without a space between the rows.
//   - src, stride: The differences and the distance between their rows.
//   - factors: One of the tables in [fourFactors].
//   - first, second: The number of bits to remove after each pass.
//
//go:noescape
func forwardFourAsm(dst, src *int16, stride int, factors *[4][16]int16, first, second uint)

// forwardEightAsm makes the coefficients of a block of 8x8 differences.
//
// Parameters: Refer to [forwardFourAsm]. The factors are [eightFactors].
//
//go:noescape
func forwardEightAsm(dst, src *int16, stride int, factors *[8][4][16]int16, first, second uint)

// forwardColumnsAsm makes the transform of 16 columns.
//
// Parameters:
//   - dst, src: The output and the input, without a space between the rows.
//   - size: The size of the block, 16 or 32.
//   - shift: The number of bits to remove from the result.
//   - memory: The temporary values, which are 1024 bytes.
//   - near, opposite: [neighborFactors] and [oppositeFactors].
//
//go:noescape
func forwardColumnsAsm(dst, src *int16, size int, shift uint, memory *int16, near, opposite *int32)

// quantizeAsm is [quantize]. The count is the number of coefficients, and it is a multiple of 16.
//
//go:noescape
func quantizeAsm(levels *int16, deltas *int32, coefficients *int16, factors *int32, count int, bits uint, add int32) int

// quantizeSizesAsm is [quantizeSizes]. The count is the number of coefficients, and it is a multiple of 16.
//
//go:noescape
func quantizeSizesAsm(levels, coefficients *int16, factors *int32, count int, bits uint, add int32) int

// dequantizeAsm is [dequantize]. The count is the number of levels, and it is a multiple of 16.
//
//go:noescape
func dequantizeAsm(coefficients, levels *int16, count int, scale int32, shift uint)

// countAsm returns the number of values that are not zero. The number of values is a multiple of 16.
//
//go:noescape
func countAsm(values *int16, count int) int

// findLevelsAsm reads the coefficients for a [levelMap]. It returns the number of the last group.
//
// Parameters:
//   - signs, flags, counts: The fields of the map.
//   - scan: The order of the coefficients.
//   - levels, size: The coefficients and the distance between their rows.
//   - order: The element of [groupOrders] for the order.
//   - count: The number of coefficients that are not zero.
//
//go:noescape
func findLevelsAsm(signs, flags *uint16, counts *uint8, scan *uint16, levels *int16, size int, order *[32]uint8, count int) int

// fourFactors has the factors of the transforms with 4x4 values: the cosine transform and the sine transform. Each group of 16 numbers has
// the factors of two values four times for each of two rows. The groups are for the values 0 and 1 and the rows 0 and 2, for the values 2
// and 3 and the same rows, and then the same for the rows 1 and 3.
var fourFactors = func() (factors [2][4][16]int16) {
	for group := range 4 {
		for i := range 16 {
			row, column := group/2+i/8*2, group%2*2+i%2
			factors[0][group][i] = int16(transform32[row*maxTUSize/4][column])
			factors[1][group][i] = int16(sineMatrix[row][column])
		}
	}
	return factors
}()

// groupOrders has the positions of the coefficients in a group of 4x4 coefficients, for each order of the coefficients. The first half
// starts with the first coefficient of the stream, and the second half starts with the last one.
var groupOrders [scanTypes][32]uint8

func init() {
	for kind := range groupOrders {
		for i, position := range scanOrders[kind][0] {
			groupOrders[kind][i], groupOrders[kind][31-i] = uint8(position), uint8(position)
		}
	}
}

// forwardAsm is [forwardTransform] with assembly.
//
// Parameters: Refer to forwardTransform.
func forwardAsm(dst, src []int16, stride, size, depth int, memory *transformMemory) {
	_, _ = dst[size*size-1], src[(size-1)*(stride+1)]
	logarithm := log2(size)
	first, second := uint(logarithm-1+depth-8), uint(logarithm+6)
	switch size {
	case 4:
		forwardFourAsm(&dst[0], &src[0], stride, &fourFactors[0], first, second)
		return
	case 8:
		forwardEightAsm(&dst[0], &src[0], stride, &eightFactors, first, second)
		return
	}
	block, turned := &memory.first, &memory.second
	copyBlock(block[:], size, src, stride, size, size)
	hevcdct.Flip.Best(turned, block, size, size)
	forwardColumns16(&block[0], turned, size, first, memory)
	hevcdct.Flip.Best(turned, block, size, size)
	forwardColumns16(&dst[0], turned, size, second, memory)
}

// forwardColumns16 makes the transform of all columns of a block with at least 16 columns.
//
// Parameters:
//   - dst, src: The output and the input, without a space between the rows.
//   - size: The size of the block, 16 or 32.
//   - shift: The number of bits to remove from the result.
//   - memory: The temporary values.
func forwardColumns16(dst *int16, src *[maxTUSize * maxTUSize]int16, size int, shift uint, memory *transformMemory) {
	for x := 0; x < size; x += 16 {
		out := (*int16)(unsafe.Add(unsafe.Pointer(dst), 2*x))
		forwardColumnsAsm(out, &src[x], size, shift, &memory.pairs[0][0], &neighborFactors[0][0], &oppositeFactors[0][0][0])
	}
}

// forwardSineAsm is [forwardSine] with assembly.
//
// Parameters: Refer to forwardSine.
func forwardSineAsm(dst, src []int16, stride, depth int) {
	_, _ = dst[15], src[3*stride+3]
	forwardFourAsm(&dst[0], &src[0], stride, &fourFactors[1], uint(1+depth-8), 8)
}

// quantizeBlock is [quantize] with assembly.
//
// Parameters: Refer to quantize. The value to add must be less than the value of the lowest bit that remains.
func quantizeBlock(levels []int16, deltas []int32, coefficients []int16, factors []int32, bits uint, add int32) int {
	n := checkCount(len(coefficients))
	_, _, _ = levels[n-1], deltas[n-1], factors[n-1]
	return quantizeAsm(&levels[0], &deltas[0], &coefficients[0], &factors[0], n, bits, add)
}

// quantizeSizesBlock is [quantizeSizes] with assembly.
//
// Parameters: Refer to quantizeSizes.
func quantizeSizesBlock(levels, coefficients []int16, factors []int32, bits uint, add int32) int {
	n := checkCount(len(coefficients))
	_, _ = levels[n-1], factors[n-1]
	return quantizeSizesAsm(&levels[0], &coefficients[0], &factors[0], n, bits, add)
}

// dequantizeBlock is [dequantize] with assembly.
//
// Parameters: Refer to dequantize.
func dequantizeBlock(coefficients, levels []int16, scale int32, shift uint) {
	n := checkCount(len(levels))
	_ = coefficients[n-1]
	dequantizeAsm(&coefficients[0], &levels[0], n, scale, shift)
}

// checkCount panics if the assembly code cannot process a number of coefficients. All transforms have a multiple of 16 coefficients.
//
// Parameters:
//   - n: The number of coefficients. The function returns the same number.
func checkCount(n int) int {
	if n <= 0 || n&15 != 0 {
		panic("x265: the number of coefficients is not a multiple of 16")
	}
	return n
}

// countLevels is [countNonZero] with assembly. The second result is false if the assembly code cannot count the values.
//
// Parameters: Refer to countNonZero.
func countLevels(values []int16) (count int, ok bool) {
	if !hasAssembly || len(values) == 0 || len(values)&15 != 0 {
		return 0, false
	}
	return countAsm(&values[0], len(values)), true
}

// findLevels is the method find of [levelMap] with assembly. It returns false if it cannot do this.
//
// Parameters:
//   - m: The map, which must be empty.
//   - order, levels, count: Refer to the method.
func findLevels(m *levelMap, order *coefficientOrder, levels []int16, count int) bool {
	if !hasAssembly || count <= 0 {
		return false
	}
	_ = levels[len(order.scan)-1]
	size := 1 << (bits.Len(uint(len(order.scan))) / 2)
	group := findLevelsAsm(&m.signs[0], &m.flags[0], &m.counts[0], &order.scan[0], &levels[0], size, &groupOrders[order.kind], count)
	after := bits.TrailingZeros16(m.flags[group])
	m.last, m.flags[group] = group<<log2CoefficientGroup+coefficientGroup-1-after, m.flags[group]>>after
	return true
}

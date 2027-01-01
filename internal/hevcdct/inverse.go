// The inverse transforms of HEVC
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

// Ported to Go from libavcodec/hevc/dsp_template.c in FFmpeg 9.1.

// Package hevcdct has the inverse transforms of HEVC. The decoder uses them, and also the encoder that is a port of x265.
package hevcdct

import "github.com/avsuite-go/kernels/base/kernel"

// Matrix has the base functions of the largest transform. The smaller transforms use a part of it.
var Matrix = [32][32]int8{
	{
		64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
		64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
	},
	{
		90, 90, 88, 85, 82, 78, 73, 67, 61, 54, 46, 38, 31, 22, 13, 4,
		-4, -13, -22, -31, -38, -46, -54, -61, -67, -73, -78, -82, -85, -88, -90, -90,
	},
	{
		90, 87, 80, 70, 57, 43, 25, 9, -9, -25, -43, -57, -70, -80, -87, -90,
		-90, -87, -80, -70, -57, -43, -25, -9, 9, 25, 43, 57, 70, 80, 87, 90,
	},
	{
		90, 82, 67, 46, 22, -4, -31, -54, -73, -85, -90, -88, -78, -61, -38, -13,
		13, 38, 61, 78, 88, 90, 85, 73, 54, 31, 4, -22, -46, -67, -82, -90,
	},
	{
		89, 75, 50, 18, -18, -50, -75, -89, -89, -75, -50, -18, 18, 50, 75, 89,
		89, 75, 50, 18, -18, -50, -75, -89, -89, -75, -50, -18, 18, 50, 75, 89,
	},
	{
		88, 67, 31, -13, -54, -82, -90, -78, -46, -4, 38, 73, 90, 85, 61, 22,
		-22, -61, -85, -90, -73, -38, 4, 46, 78, 90, 82, 54, 13, -31, -67, -88,
	},
	{
		87, 57, 9, -43, -80, -90, -70, -25, 25, 70, 90, 80, 43, -9, -57, -87,
		-87, -57, -9, 43, 80, 90, 70, 25, -25, -70, -90, -80, -43, 9, 57, 87,
	},
	{
		85, 46, -13, -67, -90, -73, -22, 38, 82, 88, 54, -4, -61, -90, -78, -31,
		31, 78, 90, 61, 4, -54, -88, -82, -38, 22, 73, 90, 67, 13, -46, -85,
	},
	{
		83, 36, -36, -83, -83, -36, 36, 83, 83, 36, -36, -83, -83, -36, 36, 83,
		83, 36, -36, -83, -83, -36, 36, 83, 83, 36, -36, -83, -83, -36, 36, 83,
	},
	{
		82, 22, -54, -90, -61, 13, 78, 85, 31, -46, -90, -67, 4, 73, 88, 38,
		-38, -88, -73, -4, 67, 90, 46, -31, -85, -78, -13, 61, 90, 54, -22, -82,
	},
	{
		80, 9, -70, -87, -25, 57, 90, 43, -43, -90, -57, 25, 87, 70, -9, -80,
		-80, -9, 70, 87, 25, -57, -90, -43, 43, 90, 57, -25, -87, -70, 9, 80,
	},
	{
		78, -4, -82, -73, 13, 85, 67, -22, -88, -61, 31, 90, 54, -38, -90, -46,
		46, 90, 38, -54, -90, -31, 61, 88, 22, -67, -85, -13, 73, 82, 4, -78,
	},
	{
		75, -18, -89, -50, 50, 89, 18, -75, -75, 18, 89, 50, -50, -89, -18, 75,
		75, -18, -89, -50, 50, 89, 18, -75, -75, 18, 89, 50, -50, -89, -18, 75,
	},
	{
		73, -31, -90, -22, 78, 67, -38, -90, -13, 82, 61, -46, -88, -4, 85, 54,
		-54, -85, 4, 88, 46, -61, -82, 13, 90, 38, -67, -78, 22, 90, 31, -73,
	},
	{
		70, -43, -87, 9, 90, 25, -80, -57, 57, 80, -25, -90, -9, 87, 43, -70,
		-70, 43, 87, -9, -90, -25, 80, 57, -57, -80, 25, 90, 9, -87, -43, 70,
	},
	{
		67, -54, -78, 38, 85, -22, -90, 4, 90, 13, -88, -31, 82, 46, -73, -61,
		61, 73, -46, -82, 31, 88, -13, -90, -4, 90, 22, -85, -38, 78, 54, -67,
	},
	{
		64, -64, -64, 64, 64, -64, -64, 64, 64, -64, -64, 64, 64, -64, -64, 64,
		64, -64, -64, 64, 64, -64, -64, 64, 64, -64, -64, 64, 64, -64, -64, 64,
	},
	{
		61, -73, -46, 82, 31, -88, -13, 90, -4, -90, 22, 85, -38, -78, 54, 67,
		-67, -54, 78, 38, -85, -22, 90, 4, -90, 13, 88, -31, -82, 46, 73, -61,
	},
	{
		57, -80, -25, 90, -9, -87, 43, 70, -70, -43, 87, 9, -90, 25, 80, -57,
		-57, 80, 25, -90, 9, 87, -43, -70, 70, 43, -87, -9, 90, -25, -80, 57,
	},
	{
		54, -85, -4, 88, -46, -61, 82, 13, -90, 38, 67, -78, -22, 90, -31, -73,
		73, 31, -90, 22, 78, -67, -38, 90, -13, -82, 61, 46, -88, 4, 85, -54,
	},
	{
		50, -89, 18, 75, -75, -18, 89, -50, -50, 89, -18, -75, 75, 18, -89, 50,
		50, -89, 18, 75, -75, -18, 89, -50, -50, 89, -18, -75, 75, 18, -89, 50,
	},
	{
		46, -90, 38, 54, -90, 31, 61, -88, 22, 67, -85, 13, 73, -82, 4, 78,
		-78, -4, 82, -73, -13, 85, -67, -22, 88, -61, -31, 90, -54, -38, 90, -46,
	},
	{
		43, -90, 57, 25, -87, 70, 9, -80, 80, -9, -70, 87, -25, -57, 90, -43,
		-43, 90, -57, -25, 87, -70, -9, 80, -80, 9, 70, -87, 25, 57, -90, 43,
	},
	{
		38, -88, 73, -4, -67, 90, -46, -31, 85, -78, 13, 61, -90, 54, 22, -82,
		82, -22, -54, 90, -61, -13, 78, -85, 31, 46, -90, 67, 4, -73, 88, -38,
	},
	{
		36, -83, 83, -36, -36, 83, -83, 36, 36, -83, 83, -36, -36, 83, -83, 36,
		36, -83, 83, -36, -36, 83, -83, 36, 36, -83, 83, -36, -36, 83, -83, 36,
	},
	{
		31, -78, 90, -61, 4, 54, -88, 82, -38, -22, 73, -90, 67, -13, -46, 85,
		-85, 46, 13, -67, 90, -73, 22, 38, -82, 88, -54, -4, 61, -90, 78, -31,
	},
	{
		25, -70, 90, -80, 43, 9, -57, 87, -87, 57, -9, -43, 80, -90, 70, -25,
		-25, 70, -90, 80, -43, -9, 57, -87, 87, -57, 9, 43, -80, 90, -70, 25,
	},
	{
		22, -61, 85, -90, 73, -38, -4, 46, -78, 90, -82, 54, -13, -31, 67, -88,
		88, -67, 31, 13, -54, 82, -90, 78, -46, 4, 38, -73, 90, -85, 61, -22,
	},
	{
		18, -50, 75, -89, 89, -75, 50, -18, -18, 50, -75, 89, -89, 75, -50, 18,
		18, -50, 75, -89, 89, -75, 50, -18, -18, 50, -75, 89, -89, 75, -50, 18,
	},
	{
		13, -38, 61, -78, 88, -90, 85, -73, 54, -31, 4, 22, -46, 67, -82, 90,
		-90, 82, -67, 46, -22, -4, 31, -54, 73, -85, 90, -88, 78, -61, 38, -13,
	},
	{
		9, -25, 43, -57, 70, -80, 87, -90, 90, -87, 80, -70, 57, -43, 25, -9,
		-9, 25, -43, 57, -70, 80, -87, 90, -90, 87, -80, 70, -57, 43, -25, 9,
	},
	{
		4, -13, 22, -31, 38, -46, 54, -61, 67, -73, 78, -82, 85, -88, 90, -90,
		90, -90, 88, -85, 82, -78, 73, -67, 61, -54, 46, -38, 31, -22, 13, -4,
	},
}

// Func does the inverse transform of a block in its memory.
//
// Parameters:
//   - block: the coefficients, and then the residual. There is no space between the rows.
//   - bits: the logarithm of the size.
//   - reach: a multiple of 4. The rows of a column can have coefficients up to reach less the first column of its group of four.
//   - shift: the number of low bits that the second pass removes.
//   - memory: temporary memory.
type Func func(block *[32 * 32]int16, bits uint, reach int, shift uint, memory *Memory)

// Memory is the temporary memory of a transform with vectors.
type Memory struct {
	turned [32 * 32]int16 // The block with its rows as columns.
	pairs  [16 * 16]int16 // The coefficients of the rows of a pair, in turn.
	sums   [32 * 16]int32 // The sums for the rows.
}

// Inverse has the inverse transforms.
var Inverse = kernel.New[Func](invertTransform)

// FlipFunc makes the columns of a block the rows of the output.
//
// Parameters:
//   - dst: the output.
//   - src: the block. There is no space between the rows.
//   - size: the size of the block. It is 8, 16 or 32.
//   - columns: the number of columns that are necessary. It is a multiple of 8.
type FlipFunc func(dst, src *[32 * 32]int16, size, columns int)

// Flip has the functions that exchange rows and columns.
var Flip = kernel.New[FlipFunc](flipPlain)

// flipPlain is a [FlipFunc].
//
// Parameters: refer to FlipFunc.
func flipPlain(dst, src *[32 * 32]int16, size, columns int) {
	for x := range columns {
		for y := range size {
			dst[x*size+y] = src[y*size+x]
		}
	}
}

// clip16 changes a number to the nearest value of 16 bits.
//
// Parameters:
//   - v: the number.
func clip16(v int32) int16 { return int16(min(max(v, -32768), 32767)) }

// InvertSine does the inverse transform for the smallest blocks of luma without motion.
//
// Parameters:
//   - block: the coefficients, and then the residual.
//   - shift: the number of low bits that the second pass removes.
func InvertSine(block []int16, shift uint) {
	pass := func(start, step int, shift uint) {
		a, b := int32(block[start]), int32(block[start+step])
		c, d := int32(block[start+2*step]), int32(block[start+3*step])
		half := int32(1) << (shift - 1)
		block[start] = clip16((29*(a+c) + 55*(c+d) + 74*b + half) >> shift)
		block[start+step] = clip16((55*(a-d) - 29*(c+d) + 74*b + half) >> shift)
		block[start+2*step] = clip16((74*(a-c+d) + half) >> shift)
		block[start+3*step] = clip16((55*(a+c) + 29*(a-d) - 74*b + half) >> shift)
	}
	block = block[:16]
	for i := range 4 {
		pass(i, 4, 7)
	}
	for i := range 4 {
		pass(4*i, 1, shift)
	}
}

// invertTransform is a [Func].
//
// Parameters:
//   - block, bits, reach, shift: refer to [Func].
func invertTransform(block *[32 * 32]int16, bits uint, reach int, shift uint, _ *Memory) {
	size := 1 << bits
	for x := range min(reach, size) {
		invertLine(block[x:], size, bits, reach-x&^3, 7)
	}
	for y := range size {
		invertLine(block[y<<bits:], 1, bits, reach, shift)
	}
}

// invertLine does the inverse transform of a row or a column.
//
// Parameters:
//   - line: the coefficients, and then the output.
//   - step: the distance between two elements.
//   - bits: the logarithm of the number of elements.
//   - count: the number of elements that can have a value.
//   - shift: the number of low bits that are not necessary.
func invertLine(line []int16, step int, bits uint, count int, shift uint) {
	size := 1 << bits
	var sums [32]int32
	invertPart(line, step, size, min(count, size), &sums)
	half := int32(1) << (shift - 1)
	for i := range size {
		line[i*step] = clip16((sums[i] + half) >> shift)
	}
}

// invertPart calculates the sums for the elements of a line. It calls itself for the elements with an even number.
//
// Parameters:
//   - line: the coefficients.
//   - step: the distance between two elements.
//   - size: the number of elements.
//   - count: the number of elements that can have a value.
//   - sums: the output.
func invertPart(line []int16, step, size, count int, sums *[32]int32) {
	if size == 1 {
		sums[0] = 64 * int32(line[0])
		return
	}
	half := size / 2
	invertPart(line, 2*step, half, (count+1)/2, sums)
	var odd [16]int32
	for j := 1; j < count; j += 2 {
		v := int32(line[j*step])
		if v == 0 {
			continue
		}
		factors := &Matrix[j*(32/size)]
		for i := range half {
			odd[i&15] += int32(factors[i&31]) * v
		}
	}
	for i := range half {
		sums[size-1-i] = sums[i] - odd[i]
		sums[i] += odd[i]
	}
}

// The selection of the fastest functions in the x265 encoder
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

// Ported to Go from common/primitives.h in x265 4.2, commit e444744c.

package x265

import (
	"unsafe"

	"github.com/avsuite-go/kernels/base/kernel"
)

// compareFunc compares two blocks.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - width, height: The size of the blocks.
type compareFunc[P sample] func(a []P, strideA int, b []P, strideB, width, height int) int

// kernels has the functions for pixels that use most of the time. Some processors have faster versions of them. The plain versions have
// the descriptions of the parameters.
type kernels[P sample] struct {
	sad        compareFunc[P] // The sum of the absolute differences.
	satd       compareFunc[P] // The same after a transform of 4x4 differences.
	sa8d       compareFunc[P] // The same after a transform of 8x8 differences.
	sse        func(a []P, strideA int, b []P, strideB, width, height int) uint64
	psychoCost func(a []P, strideA int, b []P, strideB, size int) int
	sadMany    compareManyFunc[P] // The same as sad, for more than one position.

	mean        func(dst []P, strideD int, a []P, strideA int, b []P, strideB, width, height int)
	subtract    func(dst []int16, strideD int, a []P, strideA int, b []P, strideB, width, height int)
	addResidual func(dst []P, strideD int, prediction []P, strideP int, residual []int16, strideR, width, height, limit int)
	weigh       func(dst, src []P, stride, width, height int, w weighting, depth int)
	countEdges  func(source []P, strideS int, recon []P, at, strideR, d, width, height int, counts, sums *[saoClasses]int32)

	planar func(dst []P, stride int, edge []P, size int)
	slant  func(dst []P, stride int, line []P, at, size, angle int)
	turn   func(dst []P, strideD int, src []P, strideS, size int)

	// These functions make the predictions from other pictures: as pixels, and as precise values.
	interpolate func(dst []P, strideD int, src []P, at, strideS int, across, down *interpolationFilter, width, height, depth int, memory *interpolationMemory)
	precise     func(list int, src []P, at, strideS int, across, down *interpolationFilter, width, height, depth int, memory *interpolationMemory)
}

// coefficientKernels has the functions for coefficients that use most of the time. Refer to kernels.
type coefficientKernels struct {
	transform     func(dst, src []int16, stride, size, depth int, memory *transformMemory)
	sine          func(dst, src []int16, stride, depth int)
	quantize      func(levels []int16, deltas []int32, coefficients []int16, factors []int32, bits uint, add int32) int
	quantizeSizes func(levels, coefficients []int16, factors []int32, bits uint, add int32) int
	dequantize    func(coefficients, levels []int16, scale int32, shift uint)
}

// plainKernels returns the functions for all processors.
func plainKernels[P sample]() kernels[P] {
	return kernels[P]{
		sad: sad[P], satd: satd[P], sa8d: sa8d[P], sse: sse[P], psychoCost: psychoCost[P], sadMany: compareMany(sad[P]),
		mean: mean[P], subtract: subtract[P], addResidual: addResidual[P], weigh: weighPixels[P], countEdges: countEdges[P],
		planar: predictPlanar[P], slant: slant[P], turn: turnSquare[P], interpolate: interpolate[P], precise: predictPrecise[P],
	}
}

// plainCoefficientKernels returns the functions for all processors.
func plainCoefficientKernels() coefficientKernels {
	return coefficientKernels{
		transform: forwardTransform, sine: forwardSine,
		quantize: quantize, quantizeSizes: quantizeSizes, dequantize: dequantize,
	}
}

// These are the versions of the functions: for pixels with 8 bits, for pixels with more bits, and for coefficients.
var (
	byteKernels  = kernel.New(plainKernels[uint8]())
	wordKernels  = kernel.New(plainKernels[uint16]())
	levelKernels = kernel.New(plainCoefficientKernels())
)

// fastest returns the fastest functions for a type of pixels.
func fastest[P sample]() *kernels[P] {
	if unsafe.Sizeof(P(0)) == 1 {
		return (*kernels[P])(unsafe.Pointer(&byteKernels.Best))
	}
	return (*kernels[P])(unsafe.Pointer(&wordKernels.Best))
}

// partWidth returns the number of columns in the next step of a row. Blocks have a multiple of four columns.
//
// Parameters:
//   - left: The number of columns that remain.
func partWidth(left int) int {
	switch {
	case left >= 16:
		return 16
	case left >= 8:
		return 8
	}
	return 4
}

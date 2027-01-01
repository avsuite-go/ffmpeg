// HEVC inverse transforms: assembly code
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

//go:build !purego && goexperiment.simd

package hevcdct

import (
	"github.com/avsuite-go/kernels/base/cpu"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	Inverse.AddAssembly(invertTransformAsm, cpu.HasAssembly())
	Flip.AddAssembly(flipLargeAsm, cpu.HasAssembly())
}

// flipLargeAsm is a [FlipFunc] with assembly for the large blocks.
//
// Parameters: refer to FlipFunc.
func flipLargeAsm(dst, src *[32 * 32]int16, size, columns int) {
	if size < 16 {
		flipAVX2(dst, src, size, columns)
		return
	}
	flipAsm(&dst[0], &src[0], size, columns)
}

// eightFactors has the factors of the transform with 8 rows. Each element has one pair of factors eight times. The first four elements
// are for the even rows. The others are for the odd rows: two elements for each of the first four rows of the output.
var eightFactors = func() (factors [12][8]int32) {
	matrix := func(row, i int) int16 { return int16(Matrix[4*row][i]) }
	pairs := [12]int32{
		pixelvec.JoinFactors(64, 64), pixelvec.JoinFactors(64, -64),
		pixelvec.JoinFactors(matrix(2, 0), matrix(6, 0)), pixelvec.JoinFactors(matrix(2, 1), matrix(6, 1)),
	}
	for i := range 4 {
		pairs[4+2*i] = pixelvec.JoinFactors(matrix(1, i), matrix(5, i))
		pairs[5+2*i] = pixelvec.JoinFactors(matrix(3, i), matrix(7, i))
	}
	for i := range factors {
		for j := range factors[i] {
			factors[i][j] = pairs[i]
		}
	}
	return factors
}()

// invertEightAsm does the inverse transform of a block with 8 rows.
//
// Parameters:
//   - block: the coefficients, and then the residual.
//   - factors: [eightFactors].
//   - shift: the number of low bits that the second pass removes.
//
//go:noescape
func invertEightAsm(block *int16, factors *[8]int32, shift uint)

// invertColumnsAsm does the inverse transform of 16 columns. The size of the block is 16 or 32.
//
// Parameters:
//   - block: the first of the coefficients, and then the output.
//   - pairs, sums: the fields of [Memory].
//   - factors: [pairFactors].
//   - bits: the logarithm of the size.
//   - count: the number of rows that can have a coefficient.
//   - shift: the number of low bits that are not necessary.
//
//go:noescape
func invertColumnsAsm(block, pairs *int16, sums *int32, factors *[8][16]int32, bits uint, count int, shift uint)

// flipAsm makes the columns of a block the rows of the output.
//
// Parameters:
//   - dst, src, size, columns: refer to [FlipFunc]. The size is 16 or 32.
//
//go:noescape
func flipAsm(dst, src *int16, size, columns int)

// invertTransformAsm is a [Func] with assembly.
//
// Parameters:
//   - block, bits, reach, shift, memory: refer to [Func].
func invertTransformAsm(block *[32 * 32]int16, bits uint, reach int, shift uint, memory *Memory) {
	switch bits {
	case 2:
		invertSmall(block, shift)
		return
	case 3:
		invertEightAsm(&block[0], &eightFactors[0], shift)
		return
	}
	size := 1 << bits
	reach = min(reach, size)
	pass := func(block *[32 * 32]int16, columns, rows int, shift uint) {
		for x := 0; x < columns; x += 16 {
			invertColumnsAsm(&block[x], &memory.pairs[0], &memory.sums[0], &pairFactors[0], bits, rows, shift)
		}
	}
	pass(block, reach, reach, 7)
	flipAsm(&memory.turned[0], &block[0], size, reach)
	pass(&memory.turned, size, reach, shift)
	flipAsm(&block[0], &memory.turned[0], size, size)
}

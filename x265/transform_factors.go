// The factors for the fast transforms of the x265 encoder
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

// Ported to Go from common/dct.cpp in x265 4.2, commit e444744c.

//go:build (amd64 && !purego) || (goexperiment.simd && (amd64 || arm64 || wasm))

package x265

// These are the factors for instructions that multiply pairs of values and add the two products. An element with 32 bits has the two
// factors of a pair. The index before the last one is the row of the largest matrix.
var (
	neighborFactors [maxTUSize][maxTUSize / 4]int32 // The factors of the values 2i and 2i+1, for the differences between opposite rows.

	// oppositeFactors has the factors of the value i and of the opposite value. The first index is 1 for the rows with an odd number
	// in the matrix for the size of the block. For these, the two factors have different signs.
	oppositeFactors [2][maxTUSize][maxTUSize / 2]int32

	// eightFactors has the factors of the values 2i and 2i+1 for each row of the matrix for 8x8 values. They fill full vectors, because
	// the code is much slower if it makes the vectors from single numbers.
	eightFactors [8][4][16]int16
)

func init() {
	for row := range eightFactors {
		for i := range eightFactors[row] {
			for j := range eightFactors[row][i] {
				eightFactors[row][i][j] = int16(transform32[row*maxTUSize/8][2*i+j&1])
			}
		}
	}
	for row, factors := range transform32 {
		for i := range neighborFactors[row] {
			neighborFactors[row][i] = joinFactors(int32(factors[2*i]), int32(factors[2*i+1]))
		}
		for i, v := range factors {
			oppositeFactors[0][row][i] = joinFactors(int32(v), int32(v))
			oppositeFactors[1][row][i] = joinFactors(int32(v), int32(-v))
		}
	}
}

// joinFactors puts two factors with 16 bits into one element.
//
// Parameters:
//   - a, b: The factors.
func joinFactors(a, b int32) int32 { return a&0xFFFF | b<<16 }

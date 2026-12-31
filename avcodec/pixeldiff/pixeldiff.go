// Comparison of pixels
// Copyright (c) 2000, 2001 Fabrice Bellard
// Copyright (c) 2002-2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/me_cmp.c in FFmpeg 9.1.

// Package pixeldiff compares pixels. Encoders use the results to select a prediction or a transform.
package pixeldiff

// Absolute returns the absolute value.
func Absolute(v int) int { return max(v, -v) }

// Square returns the square.
func Square(v int) int { return v * v }

// Rows compares each row of a block with the next row. The result is the sum for all pixels.
//
// Parameters:
//   - f: changes a difference before the sum, such as [Absolute].
//   - block: the pixels.
//   - stride: the distance between two rows.
//   - width, height: the size of the block.
func Rows(f func(int) int, block []byte, stride, width, height int) (sum int) {
	for y := range height - 1 {
		row, next := block[y*stride:][:width], block[(y+1)*stride:][:width]
		for x := range row {
			sum += f(int(row[x]) - int(next[x]))
		}
	}
	return sum
}

// HadamardSingle adds the absolute coefficients of a square, but not the mean value.
//
// Parameters:
//   - a: the square.
//   - stride: the distance between two rows.
func HadamardSingle(a []byte, stride int) int {
	var v [64]int32
	for y := range 8 {
		row, p := v[y*8:][:8], a[y*stride:][:8]
		for x := range row {
			row[x] = int32(p[x])
		}
	}
	sum, mean := SumHadamard(&v)
	return sum - Absolute(mean)
}

// SumHadamard does a Hadamard transform.
//
// Parameters:
//   - v: the values. The function changes them.
//
// It returns the sum of the absolute coefficients, and the first coefficient.
func SumHadamard(v *[64]int32) (sum, first int) {
	for y := range 8 {
		butterflies(v[y*8:][:8], 1)
	}
	total := int32(0)
	for x := range 8 {
		butterflies(v[x:], 8)
		for y := range 8 {
			total += max(v[y*8+x], -v[y*8+x])
		}
	}
	return int(total), int(v[0])
}

// butterflies does a Hadamard transform for one row or column. The order of the results is not important.
//
// Parameters:
//   - v: the values.
//   - step: the distance between two values.
func butterflies(v []int32, step int) {
	_ = v[7*step]
	a0, a1 := v[0]+v[step], v[0]-v[step]
	a2, a3 := v[2*step]+v[3*step], v[2*step]-v[3*step]
	a4, a5 := v[4*step]+v[5*step], v[4*step]-v[5*step]
	a6, a7 := v[6*step]+v[7*step], v[6*step]-v[7*step]
	b0, b2, b1, b3 := a0+a2, a0-a2, a1+a3, a1-a3
	b4, b6, b5, b7 := a4+a6, a4-a6, a5+a7, a5-a7
	v[0], v[4*step], v[step], v[5*step] = b0+b4, b0-b4, b1+b5, b1-b5
	v[2*step], v[6*step], v[3*step], v[7*step] = b2+b6, b2-b6, b3+b7, b3-b7
}

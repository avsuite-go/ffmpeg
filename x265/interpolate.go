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

// convolve applies a filter to one row of values.
//
// Parameters:
//   - sums: The output. It has one element for each value of the row.
//   - src, at: The input and the position of the first value that the first coefficient uses.
//   - step: The distance between two values that the filter uses.
//   - filter: The coefficients.
//   - offset: The value to add to each sum.
func convolve[T sample | ~int16](sums []int32, src []T, at, step int, filter []int16, offset int32) {
	fill(sums, offset)
	for tap, c := range filter {
		if c == 0 {
			continue
		}
		row := src[at+tap*step:][:len(sums)]
		for x, v := range row {
			sums[x] += int32(c) * int32(v)
		}
	}
}

// filterPixels makes a prediction between two pixels.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, at, strideS: The picture, the position of the block and the distance between the rows.
//   - step: The distance between two pixels that the filter uses. It is 1 for a horizontal filter.
//   - filter: The coefficients.
//   - width, height: The size of the block.
//   - depth: The number of bits of a pixel.
func filterPixels[P sample](dst []P, strideD int, src []P, at, strideS, step int, filter []int16, width, height, depth int) {
	var buffer [maxCUSize]int32
	sums := buffer[:width]
	limit := int32(1)<<depth - 1
	at -= (len(filter)/2 - 1) * step
	for y := range height {
		convolve(sums, src, at+y*strideS, step, filter, 1<<(filterPrecision-1))
		row := dst[y*strideD:][:width]
		for x := range row {
			row[x] = P(clip3(0, limit, sums[x]>>filterPrecision))
		}
	}
}

// filterToPrecise makes a prediction between two pixels, with more bits than a pixel.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, at, strideS: The picture, the position of the block and the distance between the rows.
//   - step: The distance between two pixels that the filter uses. It is 1 for a horizontal filter.
//   - filter: The coefficients.
//   - width, height: The size of the block.
//   - depth: The number of bits of a pixel.
func filterToPrecise[P sample](dst []int16, strideD int, src []P, at, strideS, step int, filter []int16, width, height, depth int) {
	var buffer [maxCUSize]int32
	sums := buffer[:width]
	shift := uint(filterPrecision - (interpolationPrecision - depth))
	at -= (len(filter)/2 - 1) * step
	for y := range height {
		convolve(sums, src, at+y*strideS, step, filter, -interpolationOffset<<shift)
		row := dst[y*strideD:][:width]
		for x := range row {
			row[x] = int16(sums[x] >> shift)
		}
	}
}

// filterFromPrecise makes pixels with a vertical filter from the output of filterToPrecise.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, at, strideS: The input, the position of the block and the distance between the rows.
//   - filter: The coefficients.
//   - width, height: The size of the block.
//   - depth: The number of bits of a pixel.
func filterFromPrecise[P sample](dst []P, strideD int, src []int16, at, strideS int, filter []int16, width, height, depth int) {
	var buffer [maxCUSize]int32
	sums := buffer[:width]
	shift := uint(filterPrecision + interpolationPrecision - depth)
	limit := int32(1)<<depth - 1
	at -= (len(filter)/2 - 1) * strideS
	for y := range height {
		convolve(sums, src, at+y*strideS, strideS, filter, 1<<(shift-1)+interpolationOffset<<filterPrecision)
		row := dst[y*strideD:][:width]
		for x := range row {
			row[x] = P(clip3(0, limit, sums[x]>>shift))
		}
	}
}

// filterPrecise applies a vertical filter to the output of filterToPrecise and keeps the precision.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, at, strideS: The input, the position of the block and the distance between the rows.
//   - filter: The coefficients.
//   - width, height: The size of the block.
func filterPrecise(dst []int16, strideD int, src []int16, at, strideS int, filter []int16, width, height int) {
	var buffer [maxCUSize]int32
	sums := buffer[:width]
	at -= (len(filter)/2 - 1) * strideS
	for y := range height {
		convolve(sums, src, at+y*strideS, strideS, filter, 0)
		row := dst[y*strideD:][:width]
		for x := range row {
			row[x] = int16(sums[x] >> filterPrecision)
		}
	}
}

// toPrecise copies pixels and gives them the precision of the output of filterToPrecise.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The block and the distance between its rows.
//   - width, height: The size of the block.
//   - depth: The number of bits of a pixel.
func toPrecise[P sample](dst []int16, strideD int, src []P, strideS, width, height, depth int) {
	shift := uint(interpolationPrecision - depth)
	for y := range height {
		rowD, rowS := dst[y*strideD:][:width], src[y*strideS:][:width]
		for x := range rowD {
			rowD[x] = int16(int32(rowS[x])<<shift - interpolationOffset)
		}
	}
}

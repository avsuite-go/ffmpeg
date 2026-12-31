// The transforms and the quantizer of the x265 encoder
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

// Ported to Go from common/dct.cpp and common/lowpassdct.cpp in x265 4.2, commit e444744c.

package x265

// sineMatrix is the transform for the smallest predictions from the same picture.
var sineMatrix = [4][4]int32{{29, 55, 74, 84}, {74, 74, 0, -74}, {84, -29, -74, 55}, {55, -84, 74, -29}}

// toInt16 limits a value to 16 bits.
//
// Parameters:
//   - v: The value.
func toInt16(v int32) int16 { return int16(clip3(-32768, 32767, v)) }

// forwardPass makes the transform of each row and writes the result into the columns.
//
// Parameters:
//   - dst, src: The output and the input, without a space between the rows.
//   - size: The size of the block, from 4 to 32.
//   - shift: The number of bits to remove from the result.
func forwardPass(dst, src []int16, size int, shift uint) {
	round := int32(1) << (shift - 1)
	var values, odd [maxTUSize]int32
	for line := range size {
		for i, v := range src[line*size:][:size] {
			values[i] = int32(v)
		}
		// Each step splits the values into an even part and an odd part. The odd part is complete after one multiplication with a
		// matrix, and the even part is a smaller transform.
		for n, step := size, 1; n > 1; n, step = n/2, step*2 {
			half := n / 2
			for i := range half {
				a, b := values[i], values[n-1-i]
				values[i], odd[i] = a+b, a-b
			}
			for k := 1; k < n; k += 2 {
				row := &transform32[k*maxTUSize/n]
				sum := round
				for i, v := range odd[:half] {
					sum += int32(row[i&15]) * v
				}
				dst[k*step*size+line] = int16(sum >> shift)
			}
		}
		dst[line] = int16((64*values[0] + round) >> shift)
	}
}

// inversePass makes the inverse transform of each column and writes the result into the rows.
//
// Parameters:
//   - dst, src: The output and the input, without a space between the rows.
//   - size: The size of the block, from 4 to 32.
//   - shift: The number of bits to remove from the result.
func inversePass(dst, src []int16, size int, shift uint) {
	round := int32(1) << (shift - 1)
	var values, odd [maxTUSize]int32
	for line := range size {
		values[0] = 64 * int32(src[line])
		for n, step := 2, size/2; n <= size; n, step = n*2, step/2 {
			half := n / 2
			clear(odd[:half])
			for k := 1; k < n; k += 2 {
				c := int32(src[k*step*size+line])
				if c == 0 {
					continue
				}
				for i, v := range transform32[k*maxTUSize/n][:half] {
					odd[i] += int32(v) * c
				}
			}
			for i := range half {
				even := values[i]
				values[i], values[n-1-i] = even+odd[i], even-odd[i]
			}
		}
		row := dst[line*size:][:size]
		for i := range row {
			row[i] = toInt16((values[i] + round) >> shift)
		}
	}
}

// forwardTransform makes the coefficients of a block.
//
// Parameters:
//   - dst: The output, without a space between the rows.
//   - src, stride: The differences and the distance between their rows.
//   - size: The size of the block, from 4 to 32.
//   - depth: The number of bits of a pixel.
func forwardTransform(dst, src []int16, stride, size, depth int) {
	var block, middle [maxTUSize * maxTUSize]int16
	copyBlock(block[:], size, src, stride, size, size)
	logarithm := log2(size)
	forwardPass(middle[:size*size], block[:], size, uint(logarithm-1+depth-8))
	forwardPass(dst, middle[:], size, uint(logarithm+6))
}

// inverseTransform makes the differences from the coefficients of a block.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - src: The coefficients, without a space between the rows.
//   - size: The size of the block, from 4 to 32.
//   - depth: The number of bits of a pixel.
func inverseTransform(dst []int16, stride int, src []int16, size, depth int) {
	var block, middle [maxTUSize * maxTUSize]int16
	inversePass(middle[:size*size], src, size, 7)
	inversePass(block[:size*size], middle[:], size, uint(12-(depth-8)))
	copyBlock(dst, stride, block[:], size, size, size)
}

// forwardSine makes the coefficients of a block of 4x4 differences with the sine transform.
//
// Parameters:
//   - dst: The output, without a space between the rows.
//   - src, stride: The differences and the distance between their rows.
//   - depth: The number of bits of a pixel.
func forwardSine(dst, src []int16, stride, depth int) {
	var block, middle [16]int16
	copyBlock(block[:], 4, src, stride, 4, 4)
	pass := func(dst, src *[16]int16, shift uint) {
		for line := range 4 {
			for k := range 4 {
				sum := int32(1) << (shift - 1)
				for i := range 4 {
					sum += sineMatrix[k][i] * int32(src[line*4+i])
				}
				dst[k*4+line] = int16(sum >> shift)
			}
		}
	}
	pass(&middle, &block, uint(1+depth-8))
	pass((*[16]int16)(dst), &middle, 8)
}

// inverseSine makes the differences from the coefficients of the sine transform.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - src: The coefficients, without a space between the rows.
//   - depth: The number of bits of a pixel.
func inverseSine(dst []int16, stride int, src []int16, depth int) {
	var block, middle [16]int16
	pass := func(dst, src *[16]int16, shift uint) {
		for line := range 4 {
			for i := range 4 {
				sum := int32(1) << (shift - 1)
				for k := range 4 {
					sum += sineMatrix[k][i] * int32(src[k*4+line])
				}
				dst[line*4+i] = toInt16(sum >> shift)
			}
		}
	}
	pass(&middle, (*[16]int16)(src), 7)
	pass(&block, &middle, uint(12-(depth-8)))
	copyBlock(dst, stride, block[:], 4, 4, 4)
}

// lowPassTransform makes only the coefficients of the low frequencies, from a block of half the size. It is faster and not accurate.
//
// Parameters:
//   - transform: The function for the transform of the smaller block.
//   - dst: The output, without a space between the rows.
//   - src, stride: The differences and the distance between their rows.
//   - size: The size of the block, which is 16 or 32.
//   - depth: The number of bits of a pixel.
func lowPassTransform(transform func(dst, src []int16, stride, size, depth int), dst, src []int16, stride, size, depth int) {
	var small, coefficients [maxTUSize * maxTUSize / 4]int16
	half := size / 2
	total := int32(0)
	for y := range half {
		top, bottom := src[2*y*stride:][:size], src[(2*y+1)*stride:][:size]
		for x := range half {
			sum := top[2*x] + top[2*x+1] + bottom[2*x] + bottom[2*x+1]
			small[y*half+x] = sum >> 2
			total += int32(sum)
		}
	}
	transform(coefficients[:], small[:], half, half, depth)
	clear(dst[:size*size])
	copyBlock(dst, size, coefficients[:], half, half, half)
	// The first coefficient comes from the mean of all the values.
	dst[0] = int16(total >> uint(2*log2(size)-7+depth-8))
}

// quantize changes coefficients to levels.
//
// Parameters:
//   - levels: The output.
//   - deltas: The rounding error of each level, with 8 bits for the fraction.
//   - coefficients: The input. Its length is the number of coefficients.
//   - factors: The factor of each coefficient.
//   - bits: The number of bits to remove from the products.
//   - add: The value to add before the removal of the bits.
//
// The result is the number of levels that are not 0.
func quantize(levels []int16, deltas []int32, coefficients []int16, factors []int32, bits uint, add int32) int {
	count := 0
	n := len(coefficients)
	levels, deltas, factors = levels[:n], deltas[:n], factors[:n]
	for i, c := range coefficients {
		product := abs(int32(c)) * factors[i]
		level := (product + add) >> bits
		deltas[i] = (product - level<<bits) >> (bits - 8)
		if level != 0 {
			count++
		}
		if c < 0 {
			level = -level
		}
		levels[i] = toInt16(level)
	}
	return count
}

// quantizeSizes changes coefficients to levels without a sign.
//
// Parameters:
//   - levels: The output.
//   - coefficients: The input. Its length is the number of coefficients.
//   - factors: The factor of each coefficient.
//   - bits: The number of bits to remove from the products.
//   - add: The value to add before the removal of the bits.
//
// The result is the number of levels that are not 0.
func quantizeSizes(levels, coefficients []int16, factors []int32, bits uint, add int32) int {
	count := 0
	n := len(coefficients)
	levels, factors = levels[:n], factors[:n]
	for i, c := range coefficients {
		level := (abs(int32(c))*factors[i] + add) >> bits
		if level != 0 {
			count++
		}
		if c < 0 {
			level = -level
		}
		levels[i] = int16(abs(int32(toInt16(level))))
	}
	return count
}

// dequantize changes levels to coefficients with one factor.
//
// Parameters:
//   - coefficients: The output.
//   - levels: The input. Its length is the number of levels.
//   - scale: The factor.
//   - shift: The number of bits to remove from the products.
func dequantize(coefficients, levels []int16, scale int32, shift uint) {
	add := int32(1) << (shift - 1)
	coefficients = coefficients[:len(levels)]
	for i, v := range levels {
		coefficients[i] = toInt16((int32(v)*scale + add) >> shift)
	}
}

// dequantizeScaled changes levels to coefficients with a factor for each coefficient.
//
// Parameters:
//   - coefficients: The output.
//   - levels: The input. Its length is the number of levels.
//   - factors: The factor of each coefficient.
//   - per: The part of the quantizer that is a power of two.
//   - shift: The number of bits to remove from the products.
func dequantizeScaled(coefficients, levels []int16, factors []int32, per, shift int) {
	shift += 4
	coefficients, factors = coefficients[:len(levels)], factors[:len(levels)]
	if shift > per {
		add := int32(1) << uint(shift-per-1)
		for i, v := range levels {
			coefficients[i] = toInt16((int32(v)*factors[i] + add) >> uint(shift-per))
		}
		return
	}
	for i, v := range levels {
		coefficients[i] = toInt16(clip3(-32768, 32767, int32(v)*factors[i]) << uint(per-shift))
	}
}

// reduceNoise makes coefficients smaller by their mean size in the earlier blocks.
//
// Parameters:
//   - coefficients: The coefficients to change.
//   - sums: The sum of the sizes of each coefficient. The function adds the current sizes.
//   - offsets: The value to subtract from each coefficient.
func reduceNoise(coefficients []int16, sums []uint32, offsets []uint16) {
	for i, c := range coefficients {
		level := abs(int32(c))
		sums[i] += uint32(level)
		level = max(level-int32(offsets[i]), 0)
		if c < 0 {
			level = -level
		}
		coefficients[i] = int16(level)
	}
}

// copyCount copies differences and counts those that are not 0.
//
// Parameters:
//   - dst: The output, without a space between the rows.
//   - src, stride: The differences and the distance between their rows.
//   - size: The size of the block.
func copyCount(dst, src []int16, stride, size int) int {
	count := 0
	for y := range size {
		row := src[y*stride:][:size]
		copy(dst[y*size:][:size], row)
		count += countNonZero(row)
	}
	return count
}

// countNonZero returns the number of values that are not 0.
//
// Parameters:
//   - values: The values.
func countNonZero(values []int16) int {
	count := 0
	for _, v := range values {
		if v != 0 {
			count++
		}
	}
	return count
}

// shiftUp copies a block and multiplies its values by a power of two.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The input and the distance between its rows.
//   - size: The size of the block.
//   - shift: The number of bits.
func shiftUp(dst []int16, strideD int, src []int16, strideS, size int, shift uint) {
	for y := range size {
		rowD, rowS := dst[y*strideD:][:size], src[y*strideS:][:size]
		for x := range rowD {
			rowD[x] = rowS[x] << shift
		}
	}
}

// shiftDown copies a block and divides its values by a power of two, with rounding.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The input and the distance between its rows.
//   - size: The size of the block.
//   - shift: The number of bits.
func shiftDown(dst []int16, strideD int, src []int16, strideS, size int, shift uint) {
	round := int32(1) << (shift - 1)
	for y := range size {
		rowD, rowS := dst[y*strideD:][:size], src[y*strideS:][:size]
		for x := range rowD {
			rowD[x] = int16((int32(rowS[x]) + round) >> shift)
		}
	}
}

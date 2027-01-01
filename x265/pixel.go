// The operations on blocks of pixels in the x265 encoder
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

// Ported to Go from common/pixel.cpp in x265 4.2, commit e444744c.

package x265

// sourceStride is the distance between two rows of a block that the encoder copied from the source.
const sourceStride = maxCUSize

// sad returns the sum of the absolute differences of two blocks.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - width, height: The size of the blocks.
func sad[P sample](a []P, strideA int, b []P, strideB, width, height int) int {
	sum := 0
	for y := range height {
		rowA := a[y*strideA:][:width]
		rowB := b[y*strideB:][:width]
		for x, v := range rowA {
			sum += abs(int(v) - int(rowB[x]))
		}
	}
	return sum
}

// sadMany returns the sums of the absolute differences of a source block and up to four blocks of a picture.
//
// Parameters:
//   - source: The source block. The distance between its rows is sourceStride.
//   - ref, stride: The picture and the distance between its rows.
//   - at: The position of each block in the picture.
//   - width, height: The size of the blocks.
//   - costs: The output. It has one element for each position.
func sadMany[P sample](source, ref []P, stride int, at []int, width, height int, costs *[4]int) {
	for i, position := range at {
		costs[i] = sad(source, sourceStride, ref[position:], stride, width, height)
	}
}

// sse returns the sum of the squared differences of two blocks.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - width, height: The size of the blocks.
func sse[T sample | ~int16](a []T, strideA int, b []T, strideB, width, height int) uint64 {
	sum := uint64(0)
	for y := range height {
		rowA := a[y*strideA:][:width]
		rowB := b[y*strideB:][:width]
		for x, v := range rowA {
			d := int64(v) - int64(rowB[x])
			sum += uint64(d * d)
		}
	}
	return sum
}

// energy returns the sum of the squares of a square block.
//
// Parameters:
//   - a, stride: The block and the distance between its rows.
//   - size: The size of the block.
func energy(a []int16, stride, size int) uint64 {
	sum := uint64(0)
	for y := range size {
		for _, v := range a[y*stride:][:size] {
			sum += uint64(int64(v) * int64(v))
		}
	}
	return sum
}

// butterfly4 makes the transform of Hadamard of four values.
//
// Parameters:
//   - a, b, c, d: The values.
func butterfly4(a, b, c, d int32) (int32, int32, int32, int32) {
	s0, s1, s2, s3 := a+b, a-b, c+d, c-d
	return s0 + s2, s1 + s3, s0 - s2, s1 - s3
}

// satd4x4 returns the sum of the absolute values after a transform of the differences of two blocks of 4x4 pixels. The result is not
// divided by 2.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
func satd4x4[P sample](a []P, strideA int, b []P, strideB int) int32 {
	var t [4][4]int32
	for y := range t {
		rowA, rowB := a[y*strideA:][:4], b[y*strideB:][:4]
		t[y][0], t[y][1], t[y][2], t[y][3] = butterfly4(int32(rowA[0])-int32(rowB[0]), int32(rowA[1])-int32(rowB[1]),
			int32(rowA[2])-int32(rowB[2]), int32(rowA[3])-int32(rowB[3]))
	}
	sum := int32(0)
	for x := range 4 {
		v0, v1, v2, v3 := butterfly4(t[0][x], t[1][x], t[2][x], t[3][x])
		sum += abs(v0) + abs(v1) + abs(v2) + abs(v3)
	}
	return sum
}

// satd returns the sum of the absolute values after transforms of 4x4 differences.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - width, height: The size of the blocks. They are multiples of 4.
func satd[P sample](a []P, strideA int, b []P, strideB, width, height int) int {
	sum := 0
	for y := 0; y < height; y += 4 {
		for x := 0; x < width; x += 4 {
			sum += int(satd4x4(a[y*strideA+x:], strideA, b[y*strideB+x:], strideB) >> 1)
		}
	}
	return sum
}

// sa8d8x8 returns the sum of the absolute values after a transform of the differences of two blocks of 8x8 pixels. The result is not
// divided by 4.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
func sa8d8x8[P sample](a []P, strideA int, b []P, strideB int) int32 {
	var t [8][8]int32
	for y := range t {
		rowA, rowB := a[y*strideA:][:8], b[y*strideB:][:8]
		var d [8]int32
		for x := range d {
			d[x] = int32(rowA[x]) - int32(rowB[x])
		}
		a0, a1, a2, a3 := butterfly4(d[0], d[1], d[2], d[3])
		a4, a5, a6, a7 := butterfly4(d[4], d[5], d[6], d[7])
		t[y] = [8]int32{a0 + a4, a1 + a5, a2 + a6, a3 + a7, a0 - a4, a1 - a5, a2 - a6, a3 - a7}
	}
	sum := int32(0)
	for x := range 8 {
		a0, a1, a2, a3 := butterfly4(t[0][x], t[1][x], t[2][x], t[3][x])
		a4, a5, a6, a7 := butterfly4(t[4][x], t[5][x], t[6][x], t[7][x])
		sum += abs(a0+a4) + abs(a0-a4) + abs(a1+a5) + abs(a1-a5) + abs(a2+a6) + abs(a2-a6) + abs(a3+a7) + abs(a3-a7)
	}
	return sum
}

// sa8d returns the sum of the absolute values after transforms of 8x8 differences. Blocks that have less than 8 columns use transforms
// of 4x4 differences. Blocks that have 16 or more columns round the result one time for each 16x16 pixels, not for each 8x8 pixels.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - width, height: The size of the blocks.
func sa8d[P sample](a []P, strideA int, b []P, strideB, width, height int) int {
	if width < 8 {
		return satd(a, strideA, b, strideB, width, height)
	}
	step := min(width, 16)
	sum := 0
	for y := 0; y < height; y += step {
		for x := 0; x < width; x += step {
			part := int32(0)
			for v := y; v < y+step; v += 8 {
				for u := x; u < x+step; u += 8 {
					part += sa8d8x8(a[v*strideA+u:], strideA, b[v*strideB+u:], strideB)
				}
			}
			sum += int((part + 2) >> 2)
		}
	}
	return sum
}

// psychoEnergy returns the energy of the details in a block of 8x8 or 4x4 pixels, without the mean of the pixels.
//
// Parameters:
//   - pix, stride: The block and the distance between its rows.
//   - size: The size of the block.
func psychoEnergy[P sample](pix []P, stride, size int) int {
	var zero [8]P
	return sa8d(pix, stride, zero[:], 0, size, size) - sad(pix, stride, zero[:], 0, size, size)>>2
}

// psychoCost returns the difference between the energy of the details in two blocks.
//
// Parameters:
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - size: The size of the blocks, from 4 to 64.
func psychoCost[P sample](a []P, strideA int, b []P, strideB, size int) int {
	step := min(size, 8)
	sum := 0
	for y := 0; y < size; y += step {
		for x := 0; x < size; x += step {
			sum += abs(psychoEnergy(a[y*strideA+x:], strideA, step) - psychoEnergy(b[y*strideB+x:], strideB, step))
		}
	}
	return sum
}

// variance returns the sum of the pixels in a block and the sum of their squares.
//
// Parameters:
//   - pix, stride: The block and the distance between its rows.
//   - size: The size of the block.
func variance[P sample](pix []P, stride, size int) (sum, squares uint32) {
	for y := range size {
		for _, v := range pix[y*stride:][:size] {
			sum += uint32(v)
			squares += uint32(v) * uint32(v)
		}
	}
	return sum, squares
}

// copyBlock copies a block.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The input and the distance between its rows.
//   - width, height: The size of the block.
func copyBlock[T any](dst []T, strideD int, src []T, strideS, width, height int) {
	for y := range height {
		copy(dst[y*strideD:][:width], src[y*strideS:][:width])
	}
}

// convertBlock copies a block and changes the type of its values. The values must fit in both types.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The input and the distance between its rows.
//   - width, height: The size of the block.
func convertBlock[D, S integer](dst []D, strideD int, src []S, strideS, width, height int) {
	for y := range height {
		rowD, rowS := dst[y*strideD:][:width], src[y*strideS:][:width]
		for x := range rowD {
			rowD[x] = D(rowS[x])
		}
	}
}

// fillBlock sets all values of a block.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - width, height: The size of the block.
//   - v: The value.
func fillBlock[T any](dst []T, stride, width, height int, v T) {
	for y := range height {
		fill(dst[y*stride:][:width], v)
	}
}

// subtract makes the differences of two blocks.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The block to subtract and the distance between its rows.
//   - width, height: The size of the blocks.
func subtract[P sample](dst []int16, strideD int, a []P, strideA int, b []P, strideB, width, height int) {
	for y := range height {
		rowD := dst[y*strideD:][:width]
		rowA, rowB := a[y*strideA:][:width], b[y*strideB:][:width]
		for x := range rowD {
			rowD[x] = int16(int(rowA[x]) - int(rowB[x]))
		}
	}
}

// addResidual adds the differences to a prediction.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - prediction, strideP: The prediction and the distance between its rows.
//   - residual, strideR: The differences and the distance between their rows.
//   - width, height: The size of the blocks.
//   - limit: The largest value of a pixel.
func addResidual[P sample](dst []P, strideD int, prediction []P, strideP int, residual []int16, strideR, width, height, limit int) {
	for y := range height {
		rowD := dst[y*strideD:][:width]
		rowP, rowR := prediction[y*strideP:][:width], residual[y*strideR:][:width]
		for x := range rowD {
			rowD[x] = P(clip3(0, limit, int(rowP[x])+int(rowR[x])))
		}
	}
}

// mean makes the rounded mean of two blocks.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - width, height: The size of the blocks.
func mean[P sample](dst []P, strideD int, a []P, strideA int, b []P, strideB, width, height int) {
	for y := range height {
		rowD := dst[y*strideD:][:width]
		rowA, rowB := a[y*strideA:][:width], b[y*strideB:][:width]
		for x := range rowD {
			rowD[x] = P((uint32(rowA[x]) + uint32(rowB[x]) + 1) >> 1)
		}
	}
}

// meanOfPrecise makes the mean of two predictions that have more bits than a pixel.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - a, strideA: The first prediction and the distance between its rows.
//   - b, strideB: The second prediction and the distance between its rows.
//   - width, height: The size of the blocks.
//   - depth: The number of bits of a pixel.
func meanOfPrecise[P sample](dst []P, strideD int, a []int16, strideA int, b []int16, strideB, width, height, depth int) {
	shift := interpolationPrecision + 1 - depth
	offset := 1<<(shift-1) + 2*interpolationOffset
	limit := 1<<depth - 1
	for y := range height {
		rowD := dst[y*strideD:][:width]
		rowA, rowB := a[y*strideA:][:width], b[y*strideB:][:width]
		for x := range rowD {
			rowD[x] = P(clip3(0, limit, (int(rowA[x])+int(rowB[x])+offset)>>uint(shift)))
		}
	}
}

// weighting has the values for a weighted prediction.
type weighting struct{ scale, round, shift, offset int }

// weighPrecise makes a weighted prediction from a prediction that has more bits than a pixel.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The prediction and the distance between its rows.
//   - width, height: The size of the block.
//   - w: The factors.
//   - limit: The largest value of a pixel.
func weighPrecise[P sample](dst []P, strideD int, src []int16, strideS, width, height int, w weighting, limit int) {
	for y := range height {
		rowD, rowS := dst[y*strideD:][:width], src[y*strideS:][:width]
		for x := range rowD {
			rowD[x] = P(clip3(0, limit, (w.scale*(int(rowS[x])+interpolationOffset)+w.round)>>uint(w.shift)+w.offset))
		}
	}
}

// weighPixels makes a weighted copy of pixels.
//
// Parameters:
//   - dst, src: The output and the input.
//   - stride: The distance between two rows of the input and of the output.
//   - width, height: The size of the block.
//   - w: The factors. The shift includes the difference of the precision.
//   - depth: The number of bits of a pixel.
func weighPixels[P sample](dst, src []P, stride, width, height int, w weighting, depth int) {
	limit := 1<<depth - 1
	correction := uint(interpolationPrecision - depth)
	for y := range height {
		rowD, rowS := dst[y*stride:][:width], src[y*stride:][:width]
		for x := range rowD {
			rowD[x] = P(clip3(0, limit, (w.scale*int(int16(int(rowS[x])<<correction))+w.round)>>uint(w.shift)+w.offset))
		}
	}
}

// shrinkEdges makes the edges of a block of 32x32 pixels from the edges of a block of 64x64 pixels.
//
// Parameters:
//   - dst: The output, with 64 pixels for each edge.
//   - src: The input, with 128 pixels for each edge.
func shrinkEdges[P sample](dst, src []P) {
	for i := range 128 {
		dst[i] = P((uint32(src[2*i]) + uint32(src[2*i+1]) + 1) >> 1)
	}
}

// shrinkBlock makes a block of 32x32 pixels from a block of 64x64 pixels.
//
// Parameters:
//   - dst: The output. The distance between its rows is 32.
//   - src, stride: The input and the distance between its rows.
func shrinkBlock[P sample](dst, src []P, stride int) {
	for y := range 32 {
		top, bottom := src[2*y*stride:][:64], src[(2*y+1)*stride:][:64]
		row := dst[y*32:][:32]
		for x := range row {
			row[x] = P((uint32(top[2*x]) + uint32(top[2*x+1]) + uint32(bottom[2*x]) + uint32(bottom[2*x+1]) + 2) >> 2)
		}
	}
}

// shrinkPicture makes a picture of half the size, and three more pictures at half positions between its pixels.
//
// Parameters:
//   - dst: The four output planes: full position, half position to the right, half position down, and both.
//   - at, strideD: The position of the first pixel in the output and the distance between its rows.
//   - src, strideS: The input and the distance between its rows. The function also reads one row and one column after the picture.
//   - width, height: The size of the output.
func shrinkPicture[P sample](dst *[4][]P, at, strideD int, src []P, strideS, width, height int) {
	mean4 := func(a, b, c, d P) P {
		return P(((uint32(a)+uint32(b)+1)>>1 + (uint32(c)+uint32(d)+1)>>1 + 1) >> 1)
	}
	n := 2*width + 1
	for y := range height {
		s0, s1, s2 := src[2*y*strideS:][:n], src[(2*y+1)*strideS:][:n], src[(2*y+2)*strideS:][:n]
		start := at + y*strideD
		full, right, down, both := dst[0][start:][:width], dst[1][start:][:width], dst[2][start:][:width], dst[3][start:][:width]
		for x := range full {
			full[x] = mean4(s0[2*x], s1[2*x], s0[2*x+1], s1[2*x+1])
			right[x] = mean4(s0[2*x+1], s1[2*x+1], s0[2*x+2], s1[2*x+2])
			down[x] = mean4(s1[2*x], s2[2*x], s1[2*x+1], s2[2*x+1])
			both[x] = mean4(s1[2*x+1], s2[2*x+1], s1[2*x+2], s2[2*x+2])
		}
	}
}

// similaritySums has the sums of a block of 4x4 pixels for the measurement of the similarity.
type similaritySums struct{ a, b, squares, products int32 }

// add returns the sums of two blocks.
//
// Parameters:
//   - o: The sums of the other block.
func (s similaritySums) add(o similaritySums) similaritySums {
	return similaritySums{s.a + o.a, s.b + o.b, s.squares + o.squares, s.products + o.products}
}

// sumSimilarity makes the sums of two blocks of 4x4 pixels.
//
// Parameters:
//   - a, strideA: The block of the first picture and the distance between its rows.
//   - b, strideB: The block of the second picture and the distance between its rows.
func sumSimilarity[P sample](a []P, strideA int, b []P, strideB int) (s similaritySums) {
	for y := range 4 {
		rowA, rowB := a[y*strideA:][:4], b[y*strideB:][:4]
		for x := range rowA {
			va, vb := int32(rowA[x]), int32(rowB[x])
			s.a += va
			s.b += vb
			s.squares += va*va + vb*vb
			s.products += va * vb
		}
	}
	return s
}

// similarity returns the similarity of two blocks of 8x8 pixels.
//
// Parameters:
//   - s: The sums of the blocks.
//   - depth: The number of bits of a pixel.
func similarity(s similaritySums, depth int) float32 {
	limit := float64(int(1)<<depth - 1)
	c1 := float64(float64(.01*.01*limit)*limit) * 64
	c2 := float64(float64(float64(.03*.03*limit)*limit)*64) * 63
	if depth == 8 {
		a, b, c1, c2 := s.a, s.b, int32(c1+.5), int32(c2+.5)
		variances := s.squares*64 - a*a - b*b
		covariance := s.products*64 - a*b
		return float32(float32(2*a*b+c1)*float32(2*covariance+c2)) / float32(float32(a*a+b*b+c1)*float32(variances+c2))
	}
	// The values of deeper pixels do not fit in 32 bits.
	a, b, k1, k2 := float32(s.a), float32(s.b), float32(c1), float32(c2)
	variances := float32(float32(float32(s.squares)*64)-float32(a*a)) - float32(b*b)
	covariance := float32(float32(s.products)*64) - float32(a*b)
	return float32((float32(2*a*b)+k1)*(2*covariance+k2)) / float32((float32(a*a)+float32(b*b)+k1)*(variances+k2))
}

// spreadCosts estimates how much the quality of each block of a reference picture has an effect on later pictures.
//
// Parameters:
//   - dst: The output.
//   - propagated: The effect of the current block on later pictures.
//   - intra: The costs of the predictions from the same picture.
//   - inter: The costs of the predictions from the reference picture. The two high bits are the lists.
//   - quantSteps: The inverse of the quantizer steps, with 8 bits for the fraction.
//   - factor: The factor for the duration of the picture.
func spreadCosts(dst []int32, propagated []uint16, intra []int32, inter []uint16, quantSteps []int32, factor float64) {
	fps := factor / 256
	for i := range dst {
		intraCost := intra[i]
		if intraCost == 0 {
			dst[i] = 0
			continue
		}
		interCost := min(intraCost, int32(inter[i]&lowResCostMask))
		amount := float64(propagated[i]) + float64(float64(intraCost*quantSteps[i])*fps)
		dst[i] = int32(float64(amount*float64(intraCost-interCost))/float64(intraCost) + 0.5)
	}
}

// lowResCostMask selects the cost in a value that also has the lists of the prediction.
const (
	lowResCostMask  = 1<<14 - 1
	lowResCostShift = 14
)

// structureDistance returns the sum of the squared differences of two blocks and the sum of the squares of the source.
//
// Parameters:
//   - source, strideS: The source and the distance between its rows.
//   - decoded, strideD: The result of the encoder and the distance between its rows.
//   - size: The size of the blocks.
//   - shift: The number of low bits that the sum of the squares ignores.
func structureDistance[P sample](source []P, strideS int, decoded []P, strideD, size, shift int) (distance, squares uint64) {
	for y := range size {
		rowS, rowD := source[y*strideS:][:size], decoded[y*strideD:][:size]
		for x, v := range rowS {
			d := int64(v) - int64(rowD[x])
			distance += uint64(d * d)
			s := uint32(v) >> uint(shift)
			squares += uint64(s * s)
		}
	}
	return distance, squares
}

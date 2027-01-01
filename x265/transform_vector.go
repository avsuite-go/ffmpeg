// Vector code for the transforms and the quantizer of the x265 encoder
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

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package x265

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/ffmpeg/internal/hevcdct"
	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	levelKernels.Add(vec.NameAVX2, coefficientKernels{forwardAVX2, quantizeAVX2, quantizeSizesAVX2, dequantizeAVX2}, vec.HasAVX2())
}

// forwardAVX2 is [forwardTransform] with vectors.
//
// Parameters: Refer to forwardTransform.
func forwardAVX2(dst, src []int16, stride, size, depth int, memory *transformMemory) {
	logarithm := log2(size)
	first, second := uint(logarithm-1+depth-8), uint(logarithm+6)
	switch size {
	case 4:
		forwardFour(dst, src, stride, first, second)
		return
	case 8:
		forwardEight(dst, src, stride, first, second)
		return
	}
	block, turned := &memory.first, &memory.second
	copyBlock(block[:], size, src, stride, size, size)
	hevcdct.Flip.Best(turned, block, size, size)
	pass := forwardDifferences
	if size/2<<depth > 1<<15 {
		pass = forwardColumns
	}
	for x := 0; x < size; x += 16 {
		pass(block, turned, x, size, first, memory)
	}
	hevcdct.Flip.Best(turned, block, size, size)
	for x := 0; x < size; x += 16 {
		forwardColumns(block, turned, x, size, second, memory)
	}
	copy(dst[:size*size], block[:])
	vec.ClearUpperHalves()
}

// sumFour multiplies the values of four rows by one row of the matrix for 4x4 values.
//
// Parameters:
//   - left, right: The values 0 and 1 of each row, and the values 2 and 3.
//   - k: The row of the matrix.
//   - half, unused: The value to add for the rounding, and the number of bits to remove.
func sumFour(left, right vec.Int16x8, k int, half vec.Int32x4, unused vec.Uint32x4) vec.Int32x4 {
	f := &neighborFactors[k*(maxTUSize/4)]
	sum := left.DotProductPairs(vec.BroadcastInt32x4(f[0]).AsInt16x8()).Add(right.DotProductPairs(vec.BroadcastInt32x4(f[1]).AsInt16x8()))
	return sum.Add(half).ShiftRight(unused)
}

// forwardFour makes the transform of a block of 4x4 differences.
//
// Parameters:
//   - dst: The output, without a space between the rows.
//   - src, stride: The differences and the distance between their rows.
//   - first, second: The number of bits to remove after each pass.
func forwardFour(dst, src []int16, stride int, first, second uint) {
	pixelvec.PrepareSmallVectors()
	in, out := newView(src, stride, 4, 4), newView(dst, 4, 4, 4)
	// Each vector has two rows. A pass multiplies the rows, and its output has the rows and the columns in exchange.
	a, b := in.load4(0, stride), in.load4(2*stride, 3*stride)
	for _, shift := range [2]uint{first, second} {
		p, q := a.ToBits().AsUint32x4(), b.ToBits().AsUint32x4()
		low, high := p.InterleaveLo(q), p.InterleaveHi(q)
		left, right := low.InterleaveLo(high).AsUint16x8().BitsToInt16(), low.InterleaveHi(high).AsUint16x8().BitsToInt16()
		half, unused := vec.BroadcastInt32x4(1<<(shift-1)), vec.BroadcastUint32x4(uint32(shift))
		a = sumFour(left, right, 0, half, unused).SaturateToInt16Concat(sumFour(left, right, 1, half, unused))
		b = sumFour(left, right, 2, half, unused).SaturateToInt16Concat(sumFour(left, right, 3, half, unused))
	}
	a.StoreArray((*[8]int16)(out.pointer(0)))
	b.StoreArray((*[8]int16)(out.pointer(8)))
}

// sumEight multiplies the values of eight rows by one row of the matrix for 8x8 values.
//
// Parameters:
//   - v0, v1, v2, v3: The values 2i and 2i+1 of each row in the vector i.
//   - k: The row of the matrix.
//   - half, unused: The value to add for the rounding, and the number of bits to remove.
func sumEight(v0, v1, v2, v3 vec.Int16x16, k int, half vec.Int32x8, unused vec.Uint32x8) vec.Int32x8 {
	f := &eightFactors[k]
	sum := v0.DotProductPairs(vec.LoadInt16x16Array(&f[0])).Add(v1.DotProductPairs(vec.LoadInt16x16Array(&f[1])))
	sum = sum.Add(v2.DotProductPairs(vec.LoadInt16x16Array(&f[2]))).Add(v3.DotProductPairs(vec.LoadInt16x16Array(&f[3])))
	return sum.Add(half).ShiftRight(unused)
}

// rowPairOrder puts the two rows from a pack instruction into the two halves of a vector.
var rowPairOrder = [8]uint32{0, 1, 4, 5, 2, 3, 6, 7}

// forwardEight makes the transform of a block of 8x8 differences.
//
// Parameters: Refer to [forwardFour].
func forwardEight(dst, src []int16, stride int, first, second uint) {
	in, out := newView(src, stride, 8, 8), newView(dst, 8, 8, 8)
	order := vec.LoadUint32x8(rowPairOrder[:])
	// The vector i has the rows i and i+4. Refer to forwardFour for the passes.
	r0 := vec.Int16x16{}.SetLo(in.load8(0)).SetHi(in.load8(4 * stride)).AsInt32x8()
	r1 := vec.Int16x16{}.SetLo(in.load8(stride)).SetHi(in.load8(5 * stride)).AsInt32x8()
	r2 := vec.Int16x16{}.SetLo(in.load8(2 * stride)).SetHi(in.load8(6 * stride)).AsInt32x8()
	r3 := vec.Int16x16{}.SetLo(in.load8(3 * stride)).SetHi(in.load8(7 * stride)).AsInt32x8()
	for _, shift := range [2]uint{first, second} {
		a, b := r0.InterleaveLoGrouped(r2), r0.InterleaveHiGrouped(r2)
		c, d := r1.InterleaveLoGrouped(r3), r1.InterleaveHiGrouped(r3)
		v0, v1 := a.InterleaveLoGrouped(c).AsInt16x16(), a.InterleaveHiGrouped(c).AsInt16x16()
		v2, v3 := b.InterleaveLoGrouped(d).AsInt16x16(), b.InterleaveHiGrouped(d).AsInt16x16()
		h, u := vec.BroadcastInt32x8(1<<(shift-1)), vec.BroadcastUint32x8(uint32(shift))
		r0 = sumEight(v0, v1, v2, v3, 0, h, u).SaturateToInt16ConcatGrouped(sumEight(v0, v1, v2, v3, 4, h, u)).AsInt32x8().Permute(order)
		r1 = sumEight(v0, v1, v2, v3, 1, h, u).SaturateToInt16ConcatGrouped(sumEight(v0, v1, v2, v3, 5, h, u)).AsInt32x8().Permute(order)
		r2 = sumEight(v0, v1, v2, v3, 2, h, u).SaturateToInt16ConcatGrouped(sumEight(v0, v1, v2, v3, 6, h, u)).AsInt32x8().Permute(order)
		r3 = sumEight(v0, v1, v2, v3, 3, h, u).SaturateToInt16ConcatGrouped(sumEight(v0, v1, v2, v3, 7, h, u)).AsInt32x8().Permute(order)
	}
	out.storePart(0, 16, r0.ConcatPermute128Scalars(0, 2, r1).AsInt16x16())
	out.storePart(16, 16, r2.ConcatPermute128Scalars(0, 2, r3).AsInt16x16())
	out.storePart(32, 16, r0.ConcatPermute128Scalars(1, 3, r1).AsInt16x16())
	out.storePart(48, 16, r2.ConcatPermute128Scalars(1, 3, r3).AsInt16x16())
	vec.ClearUpperHalves()
}

// These are the factors for the function DotProductPairs. The index before the last one is the row of the largest matrix.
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
			neighborFactors[row][i] = pixelvec.JoinFactors(int16(factors[2*i]), int16(factors[2*i+1]))
		}
		for i, v := range factors {
			oppositeFactors[0][row][i] = pixelvec.JoinFactors(int16(v), int16(v))
			oppositeFactors[1][row][i] = pixelvec.JoinFactors(int16(v), int16(-v))
		}
	}
}

// writeSums calculates 16 values of one row of the output from pairs of rows.
//
// Parameters:
//   - dst: The output for the row.
//   - shift: The number of bits to remove from the result.
//   - pairs: The values of two rows in turn, with 32 values for each pair of rows.
//   - factors: The factors of each pair.
func writeSums(dst []int16, shift uint, pairs [][32]int16, factors []int32) {
	low := vec.BroadcastInt32x8(1 << (shift - 1))
	high, unused := low, vec.BroadcastUint32x8(uint32(shift))
	factors = factors[:len(pairs)]
	for i := range pairs {
		f, p := vec.BroadcastInt32x8(factors[i]).AsInt16x16(), &pairs[i]
		low = low.Add(vec.LoadInt16x16(p[:]).DotProductPairs(f))
		high = high.Add(vec.LoadInt16x16(p[16:]).DotProductPairs(f))
	}
	low.ShiftRight(unused).SaturateToInt16ConcatGrouped(high.ShiftRight(unused)).Store(dst)
}

// storePair puts the values of two rows in turn.
//
// Parameters:
//   - to: The output.
//   - a, b: The rows.
func storePair(to *[32]int16, a, b vec.Int16x16) {
	a.InterleaveLoGrouped(b).Store(to[:])
	a.InterleaveHiGrouped(b).Store(to[16:])
}

// forwardDifferences makes the transform of 16 columns of differences between pixels. It is faster than [forwardColumns], but the sum of
// half of the differences in a column must fit in 16 bits.
//
// Parameters:
//   - dst, src: The output and the input, without a space between the rows.
//   - x: The first column.
//   - size: The size of the block, 16 or 32.
//   - shift: The number of bits to remove from the result.
//   - memory: The temporary values.
func forwardDifferences(dst, src *[maxTUSize * maxTUSize]int16, x, size int, shift uint, memory *transformMemory) {
	out, values, rows := dst[x:], src[:], size
	// Each step splits the rows into an even part and an odd part. The even part is a smaller transform.
	for n, step := size, maxTUSize/size; n > 2; n, step = n/2, step*2 {
		half := n / 2
		for i := 0; i < half; i += 2 {
			a, b := vec.LoadInt16x16(values[i*rows+x:]), vec.LoadInt16x16(values[(n-1-i)*rows+x:])
			c, d := vec.LoadInt16x16(values[(i+1)*rows+x:]), vec.LoadInt16x16(values[(n-2-i)*rows+x:])
			storePair(&memory.pairs[i/2], a.Sub(b), c.Sub(d))
			a.Add(b).Store(memory.sums[i*16:])
			c.Add(d).Store(memory.sums[(i+1)*16:])
		}
		for k := 1; k < n; k += 2 {
			writeSums(out[k*step*size/maxTUSize*size:], shift, memory.pairs[:half/2], neighborFactors[k*step][:])
		}
		values, rows, x = memory.sums[:], 16, 0
	}
	storePair(&memory.pairs[0], vec.LoadInt16x16(memory.sums[:]), vec.LoadInt16x16(memory.sums[16:]))
	writeSums(out, shift, memory.pairs[:1], neighborFactors[0][:])
	writeSums(out[size/2*size:], shift, memory.pairs[:1], neighborFactors[maxTUSize/2][:])
}

// forwardColumns makes the transform of 16 columns. All values can have 16 bits.
//
// Parameters: Refer to [forwardDifferences].
func forwardColumns(dst, src *[maxTUSize * maxTUSize]int16, x, size int, shift uint, memory *transformMemory) {
	half := size / 2
	for i := range half {
		storePair(&memory.pairs[i], vec.LoadInt16x16(src[i*size+x:]), vec.LoadInt16x16(src[(size-1-i)*size+x:]))
	}
	for k := range size {
		writeSums(dst[k*size+x:], shift, memory.pairs[:half], oppositeFactors[k&1][k*maxTUSize/size][:])
	}
}

// quantizeAVX2 is [quantize] with vectors.
//
// Parameters: Refer to quantize.
func quantizeAVX2(levels []int16, deltas []int32, coefficients []int16, factors []int32, bits uint, add int32) int {
	n := len(coefficients)
	levels, deltas, factors = levels[:n], deltas[:n], factors[:n]
	round, unused, kept := vec.BroadcastInt32x8(add), vec.BroadcastUint32x8(uint32(bits)), vec.BroadcastUint32x8(uint32(bits-8))
	one, zeros := vec.BroadcastInt32x8(1), vec.Int32x8{}
	for i := 0; i < n; i += 8 {
		c := vec.LoadInt16x8(coefficients[i:]).ExtendToInt32()
		sign := c.ShiftAllRight(31)
		product := c.Xor(sign).Sub(sign).Mul(vec.LoadInt32x8(factors[i:]))
		level := product.Add(round).ShiftRight(unused)
		product.Sub(level.ShiftLeft(unused)).ShiftRight(kept).Store(deltas[i:])
		signed := level.Xor(sign).Sub(sign)
		result := signed.GetLo().SaturateToInt16Concat(signed.GetHi())
		result.Store(levels[i:])
		zeros = zeros.Add(one.Sub(level.Abs().Min(one)))
	}
	count := n - addLanes(zeros)
	vec.ClearUpperHalves()
	return count
}

// quantizeSizesAVX2 is [quantizeSizes] with vectors.
//
// Parameters: Refer to quantizeSizes.
func quantizeSizesAVX2(levels, coefficients []int16, factors []int32, bits uint, add int32) int {
	n := len(coefficients)
	levels, factors = levels[:n], factors[:n]
	round, unused := vec.BroadcastInt32x8(add), vec.BroadcastUint32x8(uint32(bits))
	one, zeros := vec.BroadcastInt32x8(1), vec.Int32x8{}
	for i := 0; i < n; i += 8 {
		c := vec.LoadInt16x8(coefficients[i:]).ExtendToInt32()
		level := c.Abs().Mul(vec.LoadInt32x8(factors[i:])).Add(round).ShiftRight(unused)
		result := level.GetLo().SaturateToInt16Concat(level.GetHi())
		result.Store(levels[i:])
		zeros = zeros.Add(one.Sub(level.Abs().Min(one)))
	}
	count := n - addLanes(zeros)
	vec.ClearUpperHalves()
	return count
}

// dequantizeAVX2 is [dequantize] with vectors.
//
// Parameters: Refer to dequantize.
func dequantizeAVX2(coefficients, levels []int16, scale int32, shift uint) {
	coefficients = coefficients[:len(levels)]
	factor, half, unused := vec.BroadcastInt32x8(scale), vec.BroadcastInt32x8(1<<(shift-1)), vec.BroadcastUint32x8(uint32(shift))
	for i := 0; i < len(levels); i += 8 {
		v := vec.LoadInt16x8(levels[i:]).ExtendToInt32().Mul(factor).Add(half).ShiftRight(unused)
		v.GetLo().SaturateToInt16Concat(v.GetHi()).Store(coefficients[i:])
	}
	vec.ClearUpperHalves()
}

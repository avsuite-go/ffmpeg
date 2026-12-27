// Vector code for the VVC decoder
// Copyright (C) 2022 Nuo Mi
// Copyright (C) 2023 Nuo Mi
// /* The copyright in this software is being made available under the BSD
// Copyright (c) 2010-2021, ITU/ISO/IEC
// THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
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

// Ported to Go from libavcodec/vvc/filter_template.c and libavcodec/vvc/inter_template.c and libavcodec/vvc/itx_1d.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package vvc

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.
	"unsafe"

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/h26x"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	hasAVX2 := vec.HasAVX2()
	byteKernels.Add(vec.NameAVX2, vectorKernels[uint8](), hasAVX2)
	wordKernels.Add(vec.NameAVX2, vectorKernels[uint16](), hasAVX2)
	compareKernels.Add(vec.NameAVX2, compareRowsAVX2, hasAVX2)
	transformKernels.Add(vec.NameAVX2, transformAVX2, hasAVX2)
}

// vectorKernels returns the functions with vectors.
func vectorKernels[P sample]() kernels[P] {
	return kernels[P]{addResidualAVX2[P], interpolateLinearAVX2[P], findGradientRowAVX2[P], adaptLumaAVX2[P], adaptChromaAVX2[P]}
}

// addResidualAVX2 is [addResidual] with vectors.
//
// Parameters: refer to addResidual.
func addResidualAVX2[P sample](pix []P, stride int, residual []int32, width int, most int32) {
	if width%16 != 0 {
		addResidual(pix, stride, residual, width, most)
		return
	}
	limit := vec.BroadcastInt16x16(int16(most))
	for y := range len(residual) / width {
		row, in := pix[y*stride:][:width], residual[y*width:][:width]
		for x := 0; x < width; x += 16 {
			a, b := vec.LoadInt32x8(in[x:]), vec.LoadInt32x8(in[x+8:])
			// The conversion to 16 bits operates on each half of the vectors.
			change := a.ConcatPermute128Scalars(0, 2, b).SaturateToInt16ConcatGrouped(a.ConcatPermute128Scalars(1, 3, b))
			h26x.StoreSamples(row[x:], h26x.LoadSamples(row[x:]).AddSaturated(change), limit, 16)
		}
	}
	vec.ClearUpperHalves()
}

// interpolateLinearAVX2 is [interpolateLinear] with vectors.
//
// Parameters: refer to interpolateLinear.
func interpolateLinearAVX2[P sample](to []int16, src area[P], width, height int, fractionX, fractionY int32, depth int, rows []int16) {
	if depth > 10 && fractionX|fractionY == 0 || !h26x.CanRead(src.block(), h26x.RoundUp(width)+1, height+1) {
		interpolateLinear(to, src, width, height, fractionX, fractionY, depth, rows)
		return
	}
	shift := uint(depth - 6)
	switch {
	case fractionX == 0 && fractionY == 0:
		factor := vec.BroadcastInt16x16(1 << uint(10-depth))
		for y := range height {
			in, out := src.at(0, y), to[y*partStride:]
			for x := 0; x < width; x += 16 {
				h26x.LoadSamples(in[x:]).Mul(factor).Store(out[x:])
			}
		}
	case fractionY == 0:
		mixRows(to, src.pix, src.stride, 1, width, height, fractionX, shift)
	case fractionX == 0:
		mixRows(to, src.pix, src.stride, src.stride, width, height, fractionY, shift)
	default:
		mixRows(rows, src.pix, src.stride, 1, width, height+1, fractionX, shift)
		again := unsafe.Slice((*uint16)(unsafe.Pointer(unsafe.SliceData(rows))), len(rows)) // The values are not negative.
		mixRows(to, again, partStride, partStride, width, height, fractionY, 4)
	}
	vec.ClearUpperHalves()
}

// mixRows calculates the values between two rows or columns of a block.
//
// Parameters:
//   - to: the output. The distance between two rows is partStride.
//   - from, stride: the input, and the distance between two rows.
//   - step: the distance between the two values for each output.
//   - width, height: the size of the block.
//   - fraction: the position in 1/16.
//   - shift: the number of low bits that are not necessary.
func mixRows[P sample](to []int16, from []P, stride, step, width, height int, fraction int32, shift uint) {
	factors := vec.BroadcastInt32x8(pixelvec.JoinFactors(int16(16-fraction), int16(fraction))).AsInt16x16()
	half, unused := vec.BroadcastInt32x8(1<<shift>>1), vec.BroadcastUint32x8(uint32(shift))
	for y := range height {
		in, out := from[y*stride:], to[y*partStride:]
		for x := 0; x < width; x += 16 {
			a, b := h26x.LoadSamples(in[x:]), h26x.LoadSamples(in[x+step:])
			low := a.InterleaveLoGrouped(b).DotProductPairs(factors).Add(half).ShiftRight(unused)
			high := a.InterleaveHiGrouped(b).DotProductPairs(factors).Add(half).ShiftRight(unused)
			low.SaturateToInt16ConcatGrouped(high).Store(out[x:])
		}
	}
}

// compareRowsAVX2 is [compareRows] with vectors.
//
// Parameters: refer to compareRows.
func compareRowsAVX2(a, b []int16, width, height int) int32 {
	sum, ones := vec.Int32x8{}, vec.BroadcastInt16x16(1)
	for y := 0; y < height; y += 2 {
		first, second := a[y*partStride:], b[y*partStride:]
		if width == 8 {
			v := vec.LoadInt16x8(first).Sub(vec.LoadInt16x8(second)).Abs()
			sum = sum.Add(vec.Int16x16{}.SetLo(v).DotProductPairs(ones))
			continue
		}
		for x := 0; x < width; x += 16 {
			v := vec.LoadInt16x16(first[x:]).Sub(vec.LoadInt16x16(second[x:])).Abs()
			sum = sum.Add(v.DotProductPairs(ones))
		}
	}
	var parts [8]int32
	sum.StoreArray(&parts)
	vec.ClearUpperHalves()
	return parts[0] + parts[1] + parts[2] + parts[3] + parts[4] + parts[5] + parts[6] + parts[7]
}

// findGradientRowAVX2 is [findGradientRow] with vectors.
//
// Parameters: refer to findGradientRow.
func findGradientRowAVX2[P sample](to *gradientRow, count int, above, first, second, below []P) {
	// The even elements of each vector are for the first sample of an area, and the odd ones are for the second sample.
	even, ones := vec.BroadcastInt32x8(0xFFFF).AsInt16x16(), vec.BroadcastInt16x16(1)
	for i := 0; i < count; i += 8 {
		pair := func(a, b []P, x int) vec.Int16x16 {
			return h26x.LoadSamples(a[2*i+x:]).And(even).Or(h26x.LoadSamples(b[2*i+x:]).AndNot(even))
		}
		center := pair(first, second, 1)
		center = center.Add(center)
		store := func(direction int, a, b vec.Int16x16) {
			center.Sub(a).Sub(b).Abs().DotProductPairs(ones).Store(to[direction][i:])
		}
		store(gradientVertical, pair(above, first, 1), pair(second, below, 1))
		store(gradientHorizontal, pair(first, second, 0), pair(first, second, 2))
		store(gradientFalling, pair(above, first, 0), pair(second, below, 2))
		store(gradientRising, pair(above, first, 2), pair(second, below, 0))
	}
	vec.ClearUpperHalves()
}

// tap is the position of two opposite samples that have the same coefficient in an adaptive filter.
type tap struct{ rows, columns int }

// These are the positions for each coefficient.
var (
	lumaTaps = [lumaCoefficients]tap{
		{3, 0}, {2, 1}, {2, 0}, {2, -1}, {1, 2}, {1, 1}, {1, 0}, {1, -1}, {1, -2}, {0, 3}, {0, 2}, {0, 1},
	}
	chromaTaps = [chromaCoefficients]tap{{2, 0}, {1, 1}, {1, 0}, {1, -1}, {0, 2}, {0, 1}}
)

// tapVectors has the coefficients and the limits of an adaptive filter for 16 columns. Each vector of coefficients has those of two
// taps in turn, for a half of the columns.
type tapVectors struct {
	low, high [lumaCoefficients / 2]vec.Int16x16
	limits    [lumaCoefficients]vec.Int16x16
}

// adaptColumns applies an adaptive filter to 16 columns.
//
// Parameters:
//   - to: the output.
//   - from: the block with its border.
//   - x, width: the first column, and the width of the block.
//   - top, bottom: the first row and the end.
//   - taps: the positions of the samples.
//   - v: the coefficients and the limits.
//   - boundary: the row whose samples above and below are independent.
//   - most: the largest value of a sample.
func adaptColumns[P sample](to, from area[P], x, width, top, bottom int, taps []tap, v *tapVectors, boundary int, most int32) {
	limit := vec.BroadcastInt16x16(int16(most))
	for y := top; y < bottom; y++ {
		reach := reachAt(y, boundary)
		shift := uint32(7)
		if reach == 0 {
			shift = 10
		}
		at := (y+filterBorder)*from.stride + x + filterBorder
		center := h26x.LoadSamples(from.pix[at:])
		// difference returns the sum of the differences for a tap, with the limits.
		difference := func(i int) vec.Int16x16 {
			step := min(taps[i].rows, reach)*from.stride + taps[i].columns
			most := v.limits[i]
			least := most.Neg()
			a := h26x.LoadSamples(from.pix[at+step:]).Sub(center).Min(most).Max(least)
			return h26x.LoadSamples(from.pix[at-step:]).Sub(center).Min(most).Max(least).Add(a)
		}
		half := vec.BroadcastInt32x8(1 << shift >> 1)
		low, high := half, half
		for i := 0; i < len(taps); i += 2 {
			a, b := difference(i), difference(i+1)
			low = low.Add(a.InterleaveLoGrouped(b).DotProductPairs(v.low[i/2]))
			high = high.Add(a.InterleaveHiGrouped(b).DotProductPairs(v.high[i/2]))
		}
		unused := vec.BroadcastUint32x8(shift)
		change := low.ShiftRight(unused).SaturateToInt16ConcatGrouped(high.ShiftRight(unused))
		h26x.StoreSamples(to.at(x, y), center.AddSaturated(change), limit, width-x)
	}
}

// adaptLumaAVX2 is [adaptLuma] with vectors.
//
// Parameters: refer to adaptLuma.
func adaptLumaAVX2[P sample](to, from area[P], width, height int, a *adaptiveState, boundary int, most int32) {
	var v tapVectors
	for y := 0; y < height; y += adaptiveSize {
		kinds := a.kinds[y/adaptiveSize*(mostBlock/adaptiveSize):][:width/adaptiveSize]
		for x := 0; x < width; x += 16 {
			parts := kinds[x/adaptiveSize:]
			filter := func(i int) *lumaFilter { return &a.luma[parts[min(i, len(parts)-1)]] }
			f0, f1, f2, f3 := filter(0), filter(1), filter(2), filter(3)
			for i := range v.low {
				pair := func(f, g *lumaFilter) vec.Int16x16 {
					first := vec.BroadcastInt32x4(pixelvec.JoinFactors(f.coefficients[2*i], f.coefficients[2*i+1]))
					second := vec.BroadcastInt32x4(pixelvec.JoinFactors(g.coefficients[2*i], g.coefficients[2*i+1]))
					return vec.Int32x8{}.SetLo(first).SetHi(second).AsInt16x16()
				}
				v.low[i], v.high[i] = pair(f0, f2), pair(f1, f3)
			}
			for i := range v.limits {
				limits := [4]uint64{fourTimes(f0.limits[i]), fourTimes(f1.limits[i]), fourTimes(f2.limits[i]), fourTimes(f3.limits[i])}
				v.limits[i] = vec.LoadUint64x4Array(&limits).AsInt16x16()
			}
			adaptColumns(to, from, x, width, y, y+adaptiveSize, lumaTaps[:], &v, boundary, most)
		}
	}
	vec.ClearUpperHalves()
}

// fourTimes returns a number with four copies of a limit.
//
// Parameters:
//   - v: the limit.
func fourTimes(v int16) uint64 { return uint64(uint16(v)) * 0x0001_0001_0001_0001 }

// adaptChromaAVX2 is [adaptChroma] with vectors.
//
// Parameters: refer to adaptChroma.
func adaptChromaAVX2[P sample](to, from area[P], width, height int, c, l *[chromaCoefficients]int16, boundary int, most int32) {
	var v tapVectors
	for i, limit := range l {
		v.limits[i] = vec.BroadcastInt16x16(limit)
		factors := vec.BroadcastInt32x8(pixelvec.JoinFactors(c[i&^1], c[i|1])).AsInt16x16()
		v.low[i/2], v.high[i/2] = factors, factors
	}
	for x := 0; x < width; x += 16 {
		adaptColumns(to, from, x, width, 0, height, chromaTaps[:], &v, boundary, most)
	}
	vec.ClearUpperHalves()
}

// transformAVX2 is a [transformFunc] with vectors. It calculates eight columns at the same time.
//
// Parameters: refer to [transformPlain].
func transformAVX2(to, from []int32, p *transformPass) {
	if p.isWide || p.bits < 2 {
		transformPlain(to, from, p)
		return
	}
	size := 1 << p.bits
	factors := &factorsOf()[p.kind]
	half, unused := vec.BroadcastInt32x8(1<<p.shift>>1), vec.BroadcastUint32x8(uint32(p.shift))
	least, most := vec.BroadcastInt32x8(-p.most-1), vec.BroadcastInt32x8(p.most)
	var pairs [mostInputs / 2]vec.Int16x16
	var sums [64]vec.Int32x8
	for column := 0; column < p.columns; column += 8 {
		// load reads a row of coefficients. A row after the last one is zero.
		load := func(k int) vec.Int32x8 {
			if k >= p.count {
				return vec.Int32x8{}
			}
			row := from[k*p.columns+column:]
			if len(row) < 8 {
				var part [8]int32
				copy(part[:], row)
				return vec.LoadInt32x8Array(&part)
			}
			return vec.LoadInt32x8(row)
		}
		// multiply returns one row of the product of a matrix and the pairs of coefficients.
		multiply := func(row []int16, count int) vec.Int32x8 {
			sum := vec.Int32x8{}
			for k := range count {
				sum = sum.Add(pairs[k].DotProductPairs(vec.BroadcastInt32x8(pixelvec.JoinFactors(row[2*k], row[2*k+1])).AsInt16x16()))
			}
			return sum
		}
		// join prepares the pairs from each coefficient with a specified distance.
		join := func(first, step int) (count int) {
			for k := first; k < p.count; k += 2 * step {
				pairs[count] = joinWords(load(k), load(k+step))
				count++
			}
			return count
		}
		if p.kind == transformCosine {
			sums[0] = load(0).ShiftAllLeft(6)
			for level := uint(1); level <= p.bits; level++ {
				step, last := size>>level, 1<<level-1
				count := join(step, 2*step)
				for i := range 1 << (level - 1) {
					odd, even := multiply(factors[level][i*mostInputs:], count), sums[i]
					sums[i], sums[last-i] = even.Add(odd), even.Sub(odd)
				}
			}
		} else {
			count := join(0, 1)
			for i := range size {
				sums[i] = multiply(factors[p.bits][i*mostInputs:], count)
			}
		}
		for i := range size {
			sums[i] = sums[i].Add(half).ShiftRight(unused).Max(least).Min(most)
		}
		storeColumns(to[column<<p.bits:], &sums, p.bits, min(p.columns-column, 8))
	}
	vec.ClearUpperHalves()
}

// joinWords makes pairs from the low 16 bits of two vectors.
//
// Parameters:
//   - a, b: the vectors.
func joinWords(a, b vec.Int32x8) vec.Int16x16 {
	return a.And(vec.BroadcastInt32x8(0xFFFF)).Or(b.ShiftAllLeft(16)).AsInt16x16()
}

// storeColumns writes each column of a block as a row.
//
// Parameters:
//   - to: the output. There is no space between the rows.
//   - from: the rows of the block.
//   - bits: the logarithm of the number of rows, 2 or more.
//   - columns: the number of columns, 8 or fewer.
func storeColumns(to []int32, from *[64]vec.Int32x8, bits uint, columns int) {
	for y := 0; y < 1<<bits; y += 4 {
		a, b := from[y].InterleaveLoGrouped(from[y+1]).AsInt64x4(), from[y].InterleaveHiGrouped(from[y+1]).AsInt64x4()
		c, d := from[y+2].InterleaveLoGrouped(from[y+3]).AsInt64x4(), from[y+2].InterleaveHiGrouped(from[y+3]).AsInt64x4()
		// Each vector has four values of column i, and four values of column i+4.
		parts := [4]vec.Int64x4{a.InterleaveLoGrouped(c), a.InterleaveHiGrouped(c), b.InterleaveLoGrouped(d), b.InterleaveHiGrouped(d)}
		for i := range min(columns, 4) {
			v := parts[i].AsInt32x8()
			v.GetLo().Store(to[i<<bits+y:])
			if i+4 < columns {
				v.GetHi().Store(to[(i+4)<<bits+y:])
			}
		}
	}
}

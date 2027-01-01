// Vector code for the pixels of the x265 encoder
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

// Ported to Go from common/pixel.cpp and common/loopfilter.cpp in x265 4.2, commit e444744c.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package x265

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.
	"unsafe"

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	bytes, words := vectorKernels[uint8](), vectorKernels[uint16]()
	bytes.sad, bytes.planar = sadBytesAVX2, planarBytesAVX2
	byteKernels.Add(vec.NameAVX2, bytes, vec.HasAVX2())
	wordKernels.Add(vec.NameAVX2, words, vec.HasAVX2())
}

// vectorKernels returns the vector functions that are the same for all pixels.
func vectorKernels[P sample]() kernels[P] {
	return kernels[P]{
		sad: sadWordsAVX2[P], satd: satdAVX2[P], sa8d: sa8dAVX2[P], sse: sseAVX2[P], psychoCost: psychoCostAVX2[P],
		mean: meanAVX2[P], subtract: subtractAVX2[P], addResidual: addResidualAVX2[P], countEdges: countEdgesAVX2[P],
		planar: predictPlanar[P], slant: slantAVX2[P],
	}
}

// view reads and writes the values of a block as vectors with 16 bits for each value. [newView] examines the size of the block one
// time. The other methods do not examine their parameters, thus they are much faster than slices.
//
// The parameter at of all methods is the distance from the first value of the block.
type view[T sample | ~int16] struct{ start unsafe.Pointer }

// newView makes a view. It panics if the slice does not contain the full block.
//
// Parameters:
//   - list: The values, from the first one of the block.
//   - stride: The distance between two rows. It must not be negative.
//   - width, height: The size of the block.
func newView[T sample | ~int16](list []T, stride, width, height int) view[T] {
	if stride < 0 || width <= 0 || height <= 0 || len(list) < (height-1)*stride+width {
		panic("x265: the block is larger than its memory")
	}
	return view[T]{unsafe.Pointer(&list[0])}
}

// pointer returns the address of a value.
func (v view[T]) pointer(at int) unsafe.Pointer {
	return unsafe.Add(v.start, at*int(unsafe.Sizeof(T(0))))
}

// load16 reads 16 values.
func (v view[T]) load16(at int) vec.Int16x16 {
	if unsafe.Sizeof(T(0)) == 1 {
		return vec.LoadUint8x16Array((*[16]uint8)(v.pointer(at))).ExtendToUint16().BitsToInt16()
	}
	return vec.LoadInt16x16Array((*[16]int16)(v.pointer(at)))
}

// load8 reads 8 values.
func (v view[T]) load8(at int) vec.Int16x8 {
	if unsafe.Sizeof(T(0)) == 1 {
		return vec.Uint64x2{}.SetElem(0, *(*uint64)(v.pointer(at))).AsUint8x16().ExtendLo8ToUint16().BitsToInt16()
	}
	return vec.LoadInt16x8Array((*[8]int16)(v.pointer(at)))
}

// load4 reads two groups of 4 values.
//
// Parameters:
//   - first, second: The distances of the groups from the first value.
func (v view[T]) load4(first, second int) vec.Int16x8 {
	if unsafe.Sizeof(T(0)) == 1 {
		both := uint64(*(*uint32)(v.pointer(first))) | uint64(*(*uint32)(v.pointer(second)))<<32
		return vec.Uint64x2{}.SetElem(0, both).AsUint8x16().ExtendLo8ToUint16().BitsToInt16()
	}
	return vec.Uint64x2{}.SetElem(0, *(*uint64)(v.pointer(first))).SetElem(1, *(*uint64)(v.pointer(second))).AsUint8x16().AsInt16x8()
}

// loadPart reads 16, 8 or 4 values. The other values are not important.
//
// Parameters:
//   - width: The number of values.
func (v view[T]) loadPart(at, width int) vec.Int16x16 {
	switch width {
	case 16:
		return v.load16(at)
	case 8:
		return vec.Int16x16{}.SetLo(v.load8(at))
	}
	return vec.Int16x16{}.SetLo(v.load4(at, at))
}

// storePart writes the first 16, 8 or 4 values of a vector.
//
// Parameters:
//   - width: The number of values.
//   - s: The values. They must be possible for the type.
func (v view[T]) storePart(at, width int, s vec.Int16x16) {
	if unsafe.Sizeof(T(0)) == 1 {
		switch bytes := pixelvec.ToBytes(s.ToBits()); width {
		case 16:
			bytes.StoreArray((*[16]uint8)(v.pointer(at)))
		case 8:
			*(*uint64)(v.pointer(at)) = bytes.AsUint64x2().GetElem(0)
		default:
			*(*uint32)(v.pointer(at)) = bytes.AsUint32x4().GetElem(0)
		}
		return
	}
	switch width {
	case 16:
		s.StoreArray((*[16]int16)(v.pointer(at)))
	case 8:
		s.GetLo().StoreArray((*[8]int16)(v.pointer(at)))
	default:
		*(*uint64)(v.pointer(at)) = s.GetLo().AsUint64x2().GetElem(0)
	}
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

// isVectorSize tells if the vector code can process a block. The width must be a multiple of four.
//
// Parameters:
//   - width, height: The size.
func isVectorSize(width, height int) bool { return width&3 == 0 && width > 0 && height > 0 }

// addLanes adds the values in a vector.
//
// Parameters:
//   - v: The values.
func addLanes(v vec.Int32x8) int {
	half := v.GetLo().Add(v.GetHi())
	return int(half.GetElem(0) + half.GetElem(1) + half.GetElem(2) + half.GetElem(3))
}

// addWide adds the values in a vector that have 32 bits without a sign.
//
// Parameters:
//   - v: The values.
func addWide(v vec.Int32x8) uint64 {
	pairs := v.AsInt64x4().ToBits()
	sum := pairs.ShiftAllRight(32).Add(pairs.ShiftAllLeft(32).ShiftAllRight(32))
	half := sum.GetLo().Add(sum.GetHi())
	return half.GetElem(0) + half.GetElem(1)
}

// sadBytesAVX2 is [sad] with vectors for pixels of 8 bits.
//
// Parameters: Refer to sad.
func sadBytesAVX2(a []uint8, strideA int, b []uint8, strideB, width, height int) int {
	if !isVectorSize(width, height) || height&1 != 0 {
		return sad(a, strideA, b, strideB, width, height)
	}
	p, q := pixelvec.NewView(a, strideA, width, height), pixelvec.NewView(b, strideB, width, height)
	total, x := 0, 0
	if width >= 32 {
		var wide vec.Uint64x4
		for ; x+32 <= width; x += 32 {
			for y := range height {
				wide = wide.Add(p.Load32(y*strideA + x).SumOf8AbsDiff(q.Load32(y*strideB + x)))
			}
		}
		half := wide.GetLo().Add(wide.GetHi())
		total = int(half.GetElem(0) + half.GetElem(1))
	}
	pixelvec.PrepareSmallVectors()
	sum := vec.BroadcastUint64x2(0)
	for x < width {
		part := partWidth(width - x)
		switch part {
		case 16:
			for y := range height {
				sum = sum.Add(p.Load16(y*strideA + x).SumOf8AbsDiff(q.Load16(y*strideB + x)))
			}
		case 8:
			for y := 0; y < height; y += 2 {
				i, j := y*strideA+x, y*strideB+x
				sum = sum.Add(p.LoadPair8(i, i+strideA).SumOf8AbsDiff(q.LoadPair8(j, j+strideB)))
			}
		default:
			for y := 0; y < height; y += 2 {
				i, j := y*strideA+x, y*strideB+x
				u := p.Load4(i).AsUint32x4().InterleaveLo(p.Load4(i + strideA).AsUint32x4()).AsUint8x16()
				v := q.Load4(j).AsUint32x4().InterleaveLo(q.Load4(j + strideB).AsUint32x4()).AsUint8x16()
				sum = sum.Add(u.SumOf8AbsDiff(v))
			}
		}
		x += part
	}
	return total + int(sum.GetElem(0)+sum.GetElem(1))
}

// sadWordsAVX2 is [sad] with vectors for all pixels.
//
// Parameters: Refer to sad.
func sadWordsAVX2[P sample](a []P, strideA int, b []P, strideB, width, height int) int {
	if !isVectorSize(width, height) {
		return sad(a, strideA, b, strideB, width, height)
	}
	p, q := newView(a, strideA, width, height), newView(b, strideB, width, height)
	ones := vec.BroadcastInt16x16(1)
	var sum, twice vec.Int32x8
	for x := 0; x < width; {
		part := partWidth(width - x)
		switch part {
		case 16:
			for y := range height {
				sum = sum.Add(p.load16(y*strideA + x).Sub(q.load16(y*strideB + x)).Abs().DotProductPairs(ones))
			}
		case 8:
			for y := range height {
				d := p.load8(y*strideA + x).Sub(q.load8(y*strideB + x)).Abs()
				sum = sum.Add(vec.Int16x16{}.SetLo(d).DotProductPairs(ones))
			}
		default:
			for y := range height {
				i, j := y*strideA+x, y*strideB+x
				twice = twice.Add(vec.Int16x16{}.SetLo(p.load4(i, i).Sub(q.load4(j, j)).Abs()).DotProductPairs(ones))
			}
		}
		x += part
	}
	total := addLanes(sum) + addLanes(twice)/2
	vec.ClearUpperHalves()
	return total
}

// sseAVX2 is [sse] with vectors.
//
// Parameters: Refer to sse.
func sseAVX2[P sample](a []P, strideA int, b []P, strideB, width, height int) uint64 {
	if !isVectorSize(width, height) || height > maxCUSize {
		return sse(a, strideA, b, strideB, width, height)
	}
	p, q := newView(a, strideA, width, height), newView(b, strideB, width, height)
	total := uint64(0)
	for x := 0; x < width; {
		// The sums of a group of columns fit in 32 bits without a sign.
		part, twice := partWidth(width-x), false
		var sum vec.Int32x8
		switch part {
		case 16:
			for y := range height {
				d := p.load16(y*strideA + x).Sub(q.load16(y*strideB + x))
				sum = sum.Add(d.DotProductPairs(d))
			}
		case 8:
			for y := range height {
				d := vec.Int16x16{}.SetLo(p.load8(y*strideA + x).Sub(q.load8(y*strideB + x)))
				sum = sum.Add(d.DotProductPairs(d))
			}
		default:
			twice = true
			for y := range height {
				i, j := y*strideA+x, y*strideB+x
				d := vec.Int16x16{}.SetLo(p.load4(i, i).Sub(q.load4(j, j)))
				sum = sum.Add(d.DotProductPairs(d))
			}
		}
		strip := addWide(sum)
		if twice {
			strip /= 2
		}
		total += strip
		x += part
	}
	vec.ClearUpperHalves()
	return total
}

// The transforms do the vertical steps first. The last horizontal step operates on pairs of values. The sum of |a+b| and |a-b| is
// two times the larger one of |a| and |b|, thus the code calculates only the larger one. The result is then the half of the sum.

// finishRows4 does the horizontal steps of the transform of 4 values for two rows. The result has sums for pairs of values. The lower
// half of each value of 32 bits is a number without a sign, and the upper half is not important.
//
// Parameters:
//   - a, b: The rows. Each group of four values is a row of a different block.
func finishRows4(a, b vec.Int16x16) vec.Int16x16 {
	low, high := a.AsInt32x8().InterleaveLoGrouped(b.AsInt32x8()).AsInt64x4(), a.AsInt32x8().InterleaveHiGrouped(b.AsInt32x8()).AsInt64x4()
	left, right := low.InterleaveLoGrouped(high).AsInt16x16(), low.InterleaveHiGrouped(high).AsInt16x16()
	return largerOfPairs(left.Add(right)).Add(largerOfPairs(left.Sub(right)))
}

// largerOfPairs returns the larger absolute value of each pair, in the lower half of 32 bits.
//
// Parameters:
//   - v: The pairs.
func largerOfPairs(v vec.Int16x16) vec.Int16x16 {
	v = v.Abs()
	return v.Max(v.AsUint32x8().ShiftAllRight(16).AsInt16x16())
}

// lowerHalves returns the lower halves of values with 32 bits.
//
// Parameters:
//   - v: The values.
func lowerHalves(v vec.Int16x16) vec.Int32x8 {
	return v.AsUint32x8().ShiftAllLeft(16).ShiftAllRight(16).AsInt32x8()
}

// transform4x4 returns the sums of the absolute values after the transform of 4x4 blocks.
//
// Parameters:
//   - d0, d1, d2, d3: The rows. Each group of four values is a row of a different block.
func transform4x4(d0, d1, d2, d3 vec.Int16x16) vec.Int32x8 {
	s0, s1, s2, s3 := d0.Add(d1), d0.Sub(d1), d2.Add(d3), d2.Sub(d3)
	// The sum of the two results can have more than 16 bits for pixels with 12 bits.
	return lowerHalves(finishRows4(s0.Add(s2), s1.Add(s3))).Add(lowerHalves(finishRows4(s0.Sub(s2), s1.Sub(s3))))
}

// satdAVX2 is [satd] with vectors.
//
// Parameters: Refer to satd.
func satdAVX2[P sample](a []P, strideA int, b []P, strideB, width, height int) int {
	p, q := newView(a, strideA, width, height), newView(b, strideB, width, height)
	var sum, twice vec.Int32x8
	x := 0
	for ; x+16 <= width; x += 16 {
		for y := 0; y < height; y += 4 {
			i, j := y*strideA+x, y*strideB+x
			sum = sum.Add(transform4x4(
				p.load16(i).Sub(q.load16(j)), p.load16(i+strideA).Sub(q.load16(j+strideB)),
				p.load16(i+2*strideA).Sub(q.load16(j+2*strideB)), p.load16(i+3*strideA).Sub(q.load16(j+3*strideB)),
			))
		}
	}
	// Narrow blocks have two groups of four rows in each vector. If there is only one group, the vector has it two times.
	if width&8 != 0 {
		row := func(i, j, belowA, belowB int) vec.Int16x16 {
			return vec.Int16x16{}.SetLo(p.load8(i).Sub(q.load8(j))).SetHi(p.load8(i + belowA).Sub(q.load8(j + belowB)))
		}
		y := 0
		for ; y+8 <= height; y += 8 {
			i, j, m, n := y*strideA+x, y*strideB+x, 4*strideA, 4*strideB
			sum = sum.Add(transform4x4(row(i, j, m, n), row(i+strideA, j+strideB, m, n),
				row(i+2*strideA, j+2*strideB, m, n), row(i+3*strideA, j+3*strideB, m, n)))
		}
		if y < height {
			i, j := y*strideA+x, y*strideB+x
			twice = twice.Add(transform4x4(row(i, j, 0, 0), row(i+strideA, j+strideB, 0, 0),
				row(i+2*strideA, j+2*strideB, 0, 0), row(i+3*strideA, j+3*strideB, 0, 0)))
		}
		x += 8
	}
	if width&4 != 0 {
		row := func(i, j, belowA, belowB int) vec.Int16x16 {
			return vec.Int16x16{}.SetLo(p.load4(i, i+belowA).Sub(q.load4(j, j+belowB)))
		}
		y := 0
		for ; y+8 <= height; y += 8 {
			i, j, m, n := y*strideA+x, y*strideB+x, 4*strideA, 4*strideB
			sum = sum.Add(transform4x4(row(i, j, m, n), row(i+strideA, j+strideB, m, n),
				row(i+2*strideA, j+2*strideB, m, n), row(i+3*strideA, j+3*strideB, m, n)))
		}
		if y < height {
			i, j := y*strideA+x, y*strideB+x
			twice = twice.Add(transform4x4(row(i, j, 0, 0), row(i+strideA, j+strideB, 0, 0),
				row(i+2*strideA, j+2*strideB, 0, 0), row(i+3*strideA, j+3*strideB, 0, 0)))
		}
	}
	total := addLanes(sum) + addLanes(twice)/2
	vec.ClearUpperHalves()
	return total
}

// finishWords8 does the horizontal steps of the transform of 8 values for four rows, with 32 bits for the results. It is necessary for
// pixels with 12 bits.
//
// Parameters:
//   - r0, r1, r2, r3: The rows.
func finishWords8(r0, r1, r2, r3 vec.Int16x16) vec.Int32x8 {
	var sum vec.Int32x8
	for _, second := range [2]int16{1, -1} {
		factors := vec.BroadcastInt32x8(pixelvec.JoinFactors(1, second)).AsInt16x16()
		a, b, c, d := r0.DotProductPairs(factors), r1.DotProductPairs(factors), r2.DotProductPairs(factors), r3.DotProductPairs(factors)
		low, high := a.InterleaveLoGrouped(b), a.InterleaveHiGrouped(b)
		low2, high2 := c.InterleaveLoGrouped(d), c.InterleaveHiGrouped(d)
		// The pairs (v0, v1) and (v2, v3) of each row are now in the two halves of the vectors with 64 bits.
		v0, v1 := low.AsInt64x4().InterleaveLoGrouped(low2.AsInt64x4()).AsInt32x8(), low.AsInt64x4().InterleaveHiGrouped(low2.AsInt64x4()).AsInt32x8()
		v2, v3 := high.AsInt64x4().InterleaveLoGrouped(high2.AsInt64x4()).AsInt32x8(), high.AsInt64x4().InterleaveHiGrouped(high2.AsInt64x4()).AsInt32x8()
		sum = sum.Add(v0.Add(v1).Abs().Max(v2.Add(v3).Abs())).Add(v0.Sub(v1).Abs().Max(v2.Sub(v3).Abs()))
	}
	return sum
}

// finishRows8 does the horizontal steps of the transform of 8 values for two rows. Refer to [finishRows4].
//
// Parameters:
//   - a, b: The rows. Each half of a vector is a row of a different block.
func finishRows8(a, b vec.Int16x16) vec.Int16x16 {
	left := a.AsInt64x4().InterleaveLoGrouped(b.AsInt64x4()).AsInt16x16()
	right := a.AsInt64x4().InterleaveHiGrouped(b.AsInt64x4()).AsInt16x16()
	return finishRows4(left.Add(right), left.Sub(right))
}

// finishHalf8 does the remaining steps of the 8x8 transform for four rows after the first vertical step.
//
// Parameters:
//   - d0, d1, d2, d3: The rows.
func finishHalf8[P sample](d0, d1, d2, d3 vec.Int16x16) vec.Int32x8 {
	s0, s1, s2, s3 := d0.Add(d2), d1.Add(d3), d0.Sub(d2), d1.Sub(d3)
	if unsafe.Sizeof(P(0)) == 1 {
		return lowerHalves(finishRows8(s0.Add(s1), s0.Sub(s1)).Add(finishRows8(s2.Add(s3), s2.Sub(s3))))
	}
	return finishWords8(s0.Add(s1), s0.Sub(s1), s2.Add(s3), s2.Sub(s3))
}

// splitHalves adds the values in each half of two vectors.
//
// Parameters:
//   - a, b: The values.
//
// The results are the sums of the lower half and of the upper half of a, and then those of b.
func splitHalves(a, b vec.Int32x8) (lowA, highA, lowB, highB int) {
	v := a.InterleaveLoGrouped(b).Add(a.InterleaveHiGrouped(b))
	v = v.Add(v.AsInt64x4().InterleaveHiGrouped(v.AsInt64x4()).AsInt32x8())
	low, high := v.GetLo().AsUint64x2().GetElem(0), v.GetHi().AsUint64x2().GetElem(0)
	return int(uint32(low)), int(uint32(high)), int(low >> 32), int(high >> 32)
}

// sa8dAVX2 is [sa8d] with vectors.
//
// Parameters: Refer to sa8d.
func sa8dAVX2[P sample](a []P, strideA int, b []P, strideB, width, height int) int {
	if width < 8 {
		return satdAVX2(a, strideA, b, strideB, width, height)
	}
	if step := min(width, 16); width%step != 0 || height%step != 0 {
		return sa8d(a, strideA, b, strideB, width, height)
	}
	p, q := newView(a, strideA, width, height), newView(b, strideB, width, height)
	total := 0
	if width == 8 {
		for y := 0; y < height; y += 16 {
			i, j, m, n := y*strideA, y*strideB, 8*strideA, 8*strideB
			if y+16 > height {
				m, n = 0, 0 // The two halves of the vectors are the same.
			}
			first := func(row int) (sum, difference vec.Int16x16) {
				load := func(i, j int) vec.Int16x16 {
					return vec.Int16x16{}.SetLo(p.load8(i).Sub(q.load8(j))).SetHi(p.load8(i + m).Sub(q.load8(j + n)))
				}
				u, v := load(i+row*strideA, j+row*strideB), load(i+(row+4)*strideA, j+(row+4)*strideB)
				return u.Add(v), u.Sub(v)
			}
			s0, d0 := first(0)
			s1, d1 := first(1)
			s2, d2 := first(2)
			s3, d3 := first(3)
			low, high, _, _ := splitHalves(finishHalf8[P](s0, s1, s2, s3).Add(finishHalf8[P](d0, d1, d2, d3)), vec.Int32x8{})
			if total += (low + 1) >> 1; m != 0 {
				total += (high + 1) >> 1
			}
		}
		vec.ClearUpperHalves()
		return total
	}
	for y := 0; y < height; y += 16 {
		for x := 0; x < width; x += 16 {
			var sum vec.Int32x8
			for part := 0; part < 16; part += 8 {
				i, j := (y+part)*strideA+x, (y+part)*strideB+x
				first := func(row int) (sum, difference vec.Int16x16) {
					u := p.load16(i + row*strideA).Sub(q.load16(j + row*strideB))
					v := p.load16(i + (row+4)*strideA).Sub(q.load16(j + (row+4)*strideB))
					return u.Add(v), u.Sub(v)
				}
				s0, d0 := first(0)
				s1, d1 := first(1)
				s2, d2 := first(2)
				s3, d3 := first(3)
				sum = sum.Add(finishHalf8[P](s0, s1, s2, s3)).Add(finishHalf8[P](d0, d1, d2, d3))
			}
			total += (addLanes(sum) + 1) >> 1
		}
	}
	vec.ClearUpperHalves()
	return total
}

// psychoCostAVX2 is [psychoCost] with vectors.
//
// Parameters: Refer to psychoCost.
func psychoCostAVX2[P sample](a []P, strideA int, b []P, strideB, size int) int {
	if size < 8 {
		return psychoCost(a, strideA, b, strideB, size)
	}
	p, q := newView(a, strideA, size, size), newView(b, strideB, size, size)
	ones := vec.BroadcastInt16x16(1)
	total := 0
	for y := 0; y < size; y += 8 {
		for x := 0; x < size; x += 8 {
			i, j := y*strideA+x, y*strideB+x
			// The lower halves of the vectors have the first block, and the upper halves have the second block.
			first := func(row int) (sum, difference vec.Int16x16) {
				u := vec.Int16x16{}.SetLo(p.load8(i + row*strideA)).SetHi(q.load8(j + row*strideB))
				v := vec.Int16x16{}.SetLo(p.load8(i + (row+4)*strideA)).SetHi(q.load8(j + (row+4)*strideB))
				return u.Add(v), u.Sub(v)
			}
			s0, d0 := first(0)
			s1, d1 := first(1)
			s2, d2 := first(2)
			s3, d3 := first(3)
			pixels := s0.Add(s1).Add(s2.Add(s3)).DotProductPairs(ones)
			detailsA, detailsB, sumA, sumB := splitHalves(finishHalf8[P](s0, s1, s2, s3).Add(finishHalf8[P](d0, d1, d2, d3)), pixels)
			total += abs((detailsA+1)>>1 - sumA>>2 - (detailsB+1)>>1 + sumB>>2)
		}
	}
	vec.ClearUpperHalves()
	return total
}

// meanAVX2 is [mean] with vectors.
//
// Parameters: Refer to mean.
func meanAVX2[P sample](dst []P, strideD int, a []P, strideA int, b []P, strideB, width, height int) {
	if !isVectorSize(width, height) {
		mean(dst, strideD, a, strideA, b, strideB, width, height)
		return
	}
	d, p, q := newView(dst, strideD, width, height), newView(a, strideA, width, height), newView(b, strideB, width, height)
	for x := 0; x < width; {
		part := partWidth(width - x)
		for y := range height {
			v := p.loadPart(y*strideA+x, part).ToBits().Average(q.loadPart(y*strideB+x, part).ToBits())
			d.storePart(y*strideD+x, part, v.BitsToInt16())
		}
		x += part
	}
	vec.ClearUpperHalves()
}

// subtractAVX2 is [subtract] with vectors.
//
// Parameters: Refer to subtract.
func subtractAVX2[P sample](dst []int16, strideD int, a []P, strideA int, b []P, strideB, width, height int) {
	if !isVectorSize(width, height) {
		subtract(dst, strideD, a, strideA, b, strideB, width, height)
		return
	}
	d, p, q := newView(dst, strideD, width, height), newView(a, strideA, width, height), newView(b, strideB, width, height)
	for x := 0; x < width; {
		part := partWidth(width - x)
		for y := range height {
			d.storePart(y*strideD+x, part, p.loadPart(y*strideA+x, part).Sub(q.loadPart(y*strideB+x, part)))
		}
		x += part
	}
	vec.ClearUpperHalves()
}

// addResidualAVX2 is [addResidual] with vectors.
//
// Parameters: Refer to addResidual.
func addResidualAVX2[P sample](dst []P, strideD int, prediction []P, strideP int, residual []int16, strideR, width, height, limit int) {
	if !isVectorSize(width, height) {
		addResidual(dst, strideD, prediction, strideP, residual, strideR, width, height, limit)
		return
	}
	d, p, r := newView(dst, strideD, width, height), newView(prediction, strideP, width, height), newView(residual, strideR, width, height)
	zero, most := vec.Int16x16{}, vec.BroadcastInt16x16(int16(limit))
	for x := 0; x < width; {
		part := partWidth(width - x)
		for y := range height {
			v := p.loadPart(y*strideP+x, part).AddSaturated(r.loadPart(y*strideR+x, part))
			d.storePart(y*strideD+x, part, v.Max(zero).Min(most))
		}
		x += part
	}
	vec.ClearUpperHalves()
}

// lastColumns has the mask for the columns of a rectangle in its last vector. The mask starts at the number of the other columns.
var lastColumns = [32]int16{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}

// countEdgesAVX2 is [countEdges] with vectors.
//
// Parameters: Refer to countEdges.
func countEdgesAVX2[P sample](source []P, strideS int, recon []P, at, strideR, d, width, height int, counts, sums *[saoClasses]int32) {
	// The vectors also have pixels after the rectangle. The last mask removes them.
	columns, first := (width+15)&^15, at-d // The step d always goes to the right or to the next row.
	if width <= 0 || height <= 0 || len(source) < (height-1)*strideS+columns || len(recon) < first+(height-1)*strideR+columns+2*d {
		countEdges(source, strideS, recon, at, strideR, d, width, height, counts, sums)
		return
	}
	s, r := newView(source, strideS, columns, height), newView(recon[first:], strideR, columns+2*d, height)
	last := vec.LoadInt16x16(lastColumns[columns-width:])
	ones := vec.BroadcastInt16x16(1)
	var number, total [5]vec.Int32x8
	for y := range height {
		for x := 0; x < columns; x += 16 {
			used := ones
			if x+16 == columns {
				used = last
			}
			i := y*strideR + x
			before, here, after := r.load16(i), r.load16(i+d), r.load16(i+2*d)
			// The result of a comparison is -1, thus the class is the number of smaller neighbors less the number of larger neighbors.
			isLarger := here.Greater(before).ToInt16x16().Add(here.Greater(after).ToInt16x16())
			isSmaller := before.Greater(here).ToInt16x16().Add(after.Greater(here).ToInt16x16())
			class, difference := isSmaller.Sub(isLarger), s.load16(y*strideS+x).Sub(here)
			for k := range number {
				selected := class.Equal(vec.BroadcastInt16x16(int16(k - 2))).ToInt16x16().And(used)
				number[k] = number[k].Add(selected.DotProductPairs(ones))
				total[k] = total[k].Add(selected.DotProductPairs(difference))
			}
		}
	}
	for k := range number {
		class := saoEdgeClasses[k]
		counts[class] += int32(addLanes(number[k]))
		sums[class] += int32(addLanes(total[k]))
	}
	vec.ClearUpperHalves()
}

// planarBytesAVX2 is [predictPlanar] with vectors for pixels with 8 bits. The sums of larger pixels do not fit in 16 bits.
//
// Parameters: Refer to predictPlanar.
func planarBytesAVX2(dst []uint8, stride int, edge []uint8, size int) {
	edge = edge[1:][:4*size]
	out, above, left := newView(dst, stride, size, size), newView(edge, 0, 2*size, 1), edge[2*size:]
	shift := uint64(log2(size) + 1)
	for x := 0; x < size; x += 16 {
		part := partWidth(size - x)
		// The sum of the parts that change only with the row, without the left sample. Each row adds the same values to it.
		column := vec.LoadInt16x16(columnNumbers[x:])
		v := above.loadPart(x, part)
		step := vec.BroadcastInt16x16(int16(left[size])).Sub(v)
		sum := column.Mul(vec.BroadcastInt16x16(int16(edge[size]))).Add(v.Mul(vec.BroadcastInt16x16(int16(size)))).Add(vec.BroadcastInt16x16(int16(size)))
		rest := vec.BroadcastInt16x16(int16(size)).Sub(column)
		for y := range size {
			sum = sum.Add(step)
			out.storePart(y*stride+x, part, sum.Add(rest.Mul(vec.BroadcastInt16x16(int16(left[y])))).ToBits().ShiftAllRight(shift).BitsToInt16())
		}
	}
	vec.ClearUpperHalves()
}

// columnNumbers has the number of each column, from 1.
var columnNumbers = [32]int16{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}

// slantAVX2 is [slant] with vectors.
//
// Parameters: Refer to slant.
func slantAVX2[P sample](dst []P, stride int, line []P, at, size, angle int) {
	out := newView(dst, stride, size, size)
	// The first and the last row have the smallest and the largest position.
	first, last := at+angle>>5, at+(size*angle)>>5
	_, _ = line[min(first, last)], line[max(first, last)+size]
	in := newView(line, 0, 1, 1)
	one := vec.BroadcastInt16x16(1)
	for y := range size {
		sum := (y + 1) * angle
		// These factors give the product divided by 16 in the upper half of 32 bits, thus pixels with 12 bits are also correct.
		from, fraction := at+sum>>5, vec.BroadcastInt16x16(int16(sum&31<<9))
		for x := 0; x < size; x += 16 {
			part := partWidth(size - x)
			v := in.loadPart(from+x, part)
			change := in.loadPart(from+x+1, part).Sub(v).ShiftAllLeft(3).MulHigh(fraction)
			out.storePart(y*stride+x, part, v.Add(change.Add(one).ShiftAllRight(1)))
		}
	}
	vec.ClearUpperHalves()
}

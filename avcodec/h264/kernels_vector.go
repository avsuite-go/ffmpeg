// H.264: vector code for the prediction and the deblocking filter
// Copyright (c) 2003-2010 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/h264qpel_template.c, h264chroma_template.c and h264dsp_template.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package h264

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	byteKernels.Add(vec.NameAVX2, kernels[uint8]{
		halfHorizontalAVX2, halfVerticalAVX2, halfBothAVX2, copyBlock[uint8], meanBlockAVX2, moveChromaAVX2, deblockLumaAVX2, deblockChromaAVX2,
		deblockLumaStrongAVX2, deblockChromaStrongAVX2,
		addTransform4x4[uint8], addTransform8x8[uint8], addMean[uint8], weighBlockAVX2,
	}, vec.HasAVX2())
	addAssembly() // This is last, because the assembly code is the fastest.
}

// load reads samples and extends them to 16 bits.
//
// Parameters:
//   - src: the samples.
//   - at: the position of the first sample.
func load(src pixelvec.View, at int) vec.Int16x16 {
	return src.Load16(at).ExtendToUint16().BitsToInt16()
}

// tap6Words is [tap6] for vectors.
//
// Parameters: refer to [tap6].
func tap6Words(a, b, c, d, e, f vec.Int16x16) vec.Int16x16 {
	// 20*(c+d) - 5*(b+e) is the same as 5*(4*(c+d) - (b+e)).
	v := c.Add(d).ShiftAllLeft(2).Sub(b.Add(e))
	return v.ShiftAllLeft(2).Add(v).Add(a).Add(f)
}

// alongRow applies the filter to the samples of one row.
//
// Parameters:
//   - src: the samples.
//   - at: the position of the first sample.
func alongRow(src pixelvec.View, at int) vec.Int16x16 {
	return tap6Words(load(src, at), load(src, at+1), load(src, at+2), load(src, at+3), load(src, at+4), load(src, at+5))
}

// halfHorizontalAVX2 is [halfHorizontal] with vectors.
//
// Parameters: refer to halfHorizontal.
func halfHorizontalAVX2(dst, src block[uint8], width, height int, most int32) {
	if !canRead(src, vectorSize+5, height) {
		halfHorizontal(dst, src, width, height, most)
		return
	}
	half := vec.BroadcastInt16x16(16)
	in, out := pixelvec.NewView(src.pix, src.stride, vectorSize+5, height), pixelvec.NewView(dst.pix, dst.stride, width, height)
	from := 0
	for to := 0; to < height*dst.stride; to += dst.stride {
		out.StorePart(to, width, pixelvec.LimitToBytes(alongRow(in, from).Add(half).ShiftAllRight(5)))
		from += src.stride
	}
	vec.ClearUpperHalves()
}

// halfVerticalAVX2 is [halfVertical] with vectors.
//
// Parameters: refer to halfVertical.
func halfVerticalAVX2(dst, src block[uint8], width, height int, most int32) {
	if !canRead(src, vectorSize, height+5) {
		halfVertical(dst, src, width, height, most)
		return
	}
	half := vec.BroadcastInt16x16(16)
	in, out := pixelvec.NewView(src.pix, src.stride, vectorSize, height+5), pixelvec.NewView(dst.pix, dst.stride, width, height)
	row := func(y int) vec.Int16x16 { return load(in, y*src.stride) }
	a, b, c, d, e := row(0), row(1), row(2), row(3), row(4)
	from := 5 * src.stride
	for to := 0; to < height*dst.stride; to += dst.stride {
		f := load(in, from)
		v := tap6Words(a, b, c, d, e, f)
		out.StorePart(to, width, pixelvec.LimitToBytes(v.Add(half).ShiftAllRight(5)))
		a, b, c, d, e = b, c, d, e, f
		from += src.stride
	}
	vec.ClearUpperHalves()
}

// halfBothAVX2 is [halfBoth] with vectors.
//
// Parameters: refer to halfBoth.
func halfBothAVX2(dst, src block[uint8], width, height int, most int32) {
	if !canRead(src, vectorSize+5, height+5) {
		halfBoth(dst, src, width, height, most)
		return
	}
	// The sum of the products needs more than 16 bits. This order of additions and shifts gives the same result with 16 bits.
	// If one of the additions gets to the limit, the sample gets the largest or the smallest value in all cases.
	half := vec.BroadcastInt16x16(32)
	in, out := pixelvec.NewView(src.pix, src.stride, vectorSize+5, height+5), pixelvec.NewView(dst.pix, dst.stride, width, height)
	row := func(y int) vec.Int16x16 { return alongRow(in, y*src.stride) }
	a, b, c, d, e := row(0), row(1), row(2), row(3), row(4)
	from := 5 * src.stride
	for to := 0; to < height*dst.stride; to += dst.stride {
		f := alongRow(in, from)
		outer, near, middle := a.Add(f), b.Add(e), c.Add(d)
		v := outer.Sub(near).ShiftAllRight(2).SubSaturated(near).AddSaturated(middle).ShiftAllRight(2).Add(middle)
		out.StorePart(to, width, pixelvec.LimitToBytes(v.Add(half).ShiftAllRight(6)))
		a, b, c, d, e = b, c, d, e, f
		from += src.stride
	}
	vec.ClearUpperHalves()
}

// meanBlockAVX2 is [meanBlock] with vectors.
//
// Parameters: refer to meanBlock.
func meanBlockAVX2(dst, src block[uint8], width, height int) {
	if !canRead(src, vectorSize, height) || !canRead(dst, vectorSize, height) {
		meanBlock(dst, src, width, height)
		return
	}
	pixelvec.PrepareSmallVectors()
	in, out := pixelvec.NewView(src.pix, src.stride, vectorSize, height), pixelvec.NewView(dst.pix, dst.stride, vectorSize, height)
	from := 0
	for to := 0; to < height*dst.stride; to += dst.stride {
		out.StorePart(to, width, out.Load16(to).Average(in.Load16(from)))
		from += src.stride
	}
}

// weighBlockAVX2 is [weighBlock] with vectors.
//
// Parameters: refer to weighBlock. The scales have 16 bits or less.
func weighBlockAVX2(dst, src block[uint8], width, height int, w weighting, _ int32) {
	pixelvec.PrepareSmallVectors()
	in, out := pixelvec.NewView(src.pix, src.stride, width, height), pixelvec.NewView(dst.pix, dst.stride, width, height)
	scales := vec.BroadcastInt32x4(w.scales[0]&0xFFFF | w.scales[1]<<16).AsInt16x8()
	offset, shift := vec.BroadcastInt32x4(w.offset), vec.BroadcastUint32x4(uint32(w.shift))
	// sum calculates the result for four samples, from pairs with one sample of each block.
	sum := func(pairs vec.Int16x8) vec.Int32x4 {
		return pairs.DotProductPairs(scales).Add(offset).ShiftRight(shift)
	}
	order := vec.LoadInt8x16Array(&pixelvec.LowBytes)
	zero, largest := vec.BroadcastInt16x8(0), vec.BroadcastInt16x8(255)
	columns := min(width, 8) // The function writes a block with 16 columns as two blocks.
	for y := range height {
		for x := 0; x < width; x += columns {
			to := y*dst.stride + x
			a := out.LoadPart(to, columns).ExtendLo8ToUint16().BitsToInt16()
			b := in.LoadPart(y*src.stride+x, columns).ExtendLo8ToUint16().BitsToInt16()
			v := sum(a.InterleaveLo(b)).SaturateToInt16Concat(sum(a.InterleaveHi(b)))
			out.StorePart(to, columns, v.Max(zero).Min(largest).ToBits().AsUint8x16().PermuteOrZero(order))
		}
	}
}

// moveChromaAVX2 is [moveChroma] with vectors.
//
// Parameters: refer to moveChroma.
func moveChromaAVX2(dst, src block[uint8], width, height, x, y int) {
	if x|y == 0 || width > 8 || !canRead(src, 9, height+1) {
		moveChroma(dst, src, width, height, x, y)
		return
	}
	pixelvec.PrepareSmallVectors()
	scale := func(v int) vec.Uint16x8 { return vec.BroadcastUint16x8(uint16(v)) }
	a, b, c, d := scale((8-x)*(8-y)), scale(x*(8-y)), scale((8-x)*y), scale(x*y)
	half, order := scale(32), vec.LoadInt8x16Array(&pixelvec.LowBytes)
	in, out := pixelvec.NewView(src.pix, src.stride, 9, height+1), pixelvec.NewView(dst.pix, dst.stride, width, height)
	row := func(at int) (left, right vec.Uint16x8) {
		return in.Load8(at).ExtendLo8ToUint16(), in.Load8(at + 1).ExtendLo8ToUint16()
	}
	left, right := row(0)
	from := src.stride
	for to := 0; to < height*dst.stride; to += dst.stride {
		v := left.Mul(a).Add(right.Mul(b))
		left, right = row(from)
		v = v.Add(left.Mul(c)).Add(right.Mul(d)).Add(half).ShiftAllRight(6)
		out.StorePart(to, width, v.AsUint8x16().PermuteOrZero(order))
		from += src.stride
	}
}

// The bytes of four 32-bit strengths that become the 16-bit strengths of 16 samples, for the two halves of a vector.
var (
	firstStrengths = [16]int8{0, 1, 0, 1, 0, 1, 0, 1, 4, 5, 4, 5, 4, 5, 4, 5}
	lastStrengths  = [16]int8{8, 9, 8, 9, 8, 9, 8, 9, 12, 13, 12, 13, 12, 13, 12, 13}
)

// spreadStrengths returns the strength for each of the 16 samples.
//
// Parameters:
//   - l: the thresholds.
func spreadStrengths(l *limits) vec.Int16x16 {
	v := vec.LoadInt32x4Array(&l.strengths).AsUint8x16()
	first := v.PermuteOrZero(vec.LoadInt8x16Array(&firstStrengths)).AsInt16x8()
	return vec.BroadcastInt16x16(0).SetLo(first).SetHi(v.PermuteOrZero(vec.LoadInt8x16Array(&lastStrengths)).AsInt16x8())
}

// deblockLumaAVX2 is [deblockLuma] with vectors.
//
// Parameters: refer to deblockLuma.
func deblockLumaAVX2(pix []uint8, e edge, l *limits, most int32) {
	if e.run != 4 || e.at+2*e.across+15*e.along+vectorSize > len(pix) || e.across == 1 && e.at < 4 {
		deblockLuma(pix, e, l, most)
		return
	}
	if step := e.across; e.along == 1 {
		rows := pixelvec.NewView(pix[e.at-3*step:], step, vectorSize, 6)
		p1, p0, q0, q1 := filterLumaWords(l,
			load(rows, 0), load(rows, step), load(rows, 2*step), load(rows, 3*step), load(rows, 4*step), load(rows, 5*step))
		rows.Store16(step, pixelvec.LimitToBytes(p1))
		rows.Store16(2*step, pixelvec.LimitToBytes(p0))
		rows.Store16(3*step, pixelvec.LimitToBytes(q0))
		rows.Store16(4*step, pixelvec.LimitToBytes(q1))
	} else {
		var s edgeWords // Refer to deblockLumaStrongAVX2.
		rows := pixelvec.NewView(pix[e.at-4:], e.along, 8, vectorSize)
		loadColumns(&s, rows, e.along)
		p1, p0, q0, q1 := filterLumaWords(l, s.p2, s.p1, s.p0, s.q0, s.q1, s.q2)
		storeColumns(rows, e.along, p1, p0, q0, q1)
	}
	vec.ClearUpperHalves()
}

// between16 limits values to a symmetrical range.
//
// Parameters:
//   - v: the values.
//   - most: the largest absolute values.
func between16(v, most vec.Int16x16) vec.Int16x16 { return v.Max(most.Neg()).Min(most) }

// isNear compares the difference of two values with a threshold.
//
// Parameters:
//   - a, b: the values.
//   - most: the threshold.
func isNear(a, b, most vec.Int16x16) vec.Mask16x16 { return a.Sub(b).Abs().Less(most) }

// filterLumaWords returns the new values of the two samples before the edge and the two samples after it, for 16 positions
// on the edge.
//
// Parameters:
//   - l: the thresholds.
//   - p2, p1, p0: the samples before the edge.
//   - q0, q1, q2: the samples after the edge.
func filterLumaWords(l *limits, p2, p1, p0, q0, q1, q2 vec.Int16x16) (newP1, newP0, newQ0, newQ1 vec.Int16x16) {
	beta, strength := vec.BroadcastInt16x16(int16(l.beta)), spreadStrengths(l)
	one := vec.BroadcastInt16x16(1)
	used := isNear(p0, q0, vec.BroadcastInt16x16(int16(l.alpha))).And(isNear(p1, p0, beta)).And(isNear(q1, q0, beta))
	// A sample that must not change gets a strength of zero.
	used = used.And(strength.GreaterEqual(vec.BroadcastInt16x16(0)))
	strength = strength.Masked(used)
	usedP, usedQ := isNear(p2, p0, beta).And(used), isNear(q2, q0, beta).And(used)
	middle := p0.Add(q0).Add(one).ShiftAllRight(1)
	newP1 = p1.Add(between16(p2.Add(middle).ShiftAllRight(1).Sub(p1), strength.Masked(usedP)))
	newQ1 = q1.Add(between16(q2.Add(middle).ShiftAllRight(1).Sub(q1), strength.Masked(usedQ)))
	strength = strength.Add(one.Masked(usedP)).Add(one.Masked(usedQ))
	delta := q0.Sub(p0).ShiftAllLeft(2).Add(p1).Sub(q1).Add(vec.BroadcastInt16x16(4)).ShiftAllRight(3)
	delta = between16(delta, strength)
	return newP1, p0.Add(delta), q0.Sub(delta), newQ1
}

// edgeWords has the samples at the two sides of an edge, for 16 positions. The samples p0 and q0 are next to the edge.
type edgeWords struct{ p3, p2, p1, p0, q0, q1, q2, q3 vec.Int16x16 }

// loadColumns reads the four samples at the two sides of a vertical edge.
//
// Parameters:
//   - s: the output.
//   - pix: the samples, from the fourth sample before the edge.
//   - stride: the distance between two rows.
func loadColumns(s *edgeWords, pix pixelvec.View, stride int) {
	row := func(y int) vec.Int16x16 {
		return pix.LoadPair8(y*stride, (y+8)*stride).ExtendToUint16().BitsToInt16()
	}
	// Each step puts the elements of two rows at alternate positions.
	r0, r1, r2, r3, r4, r5, r6, r7 := row(0), row(1), row(2), row(3), row(4), row(5), row(6), row(7)
	a0, a1 := r0.InterleaveLoGrouped(r4), r0.InterleaveHiGrouped(r4)
	b0, b1 := r1.InterleaveLoGrouped(r5), r1.InterleaveHiGrouped(r5)
	c0, c1 := r2.InterleaveLoGrouped(r6), r2.InterleaveHiGrouped(r6)
	d0, d1 := r3.InterleaveLoGrouped(r7), r3.InterleaveHiGrouped(r7)
	e0, e1 := a0.InterleaveLoGrouped(c0), a0.InterleaveHiGrouped(c0)
	f0, f1 := b0.InterleaveLoGrouped(d0), b0.InterleaveHiGrouped(d0)
	g0, g1 := a1.InterleaveLoGrouped(c1), a1.InterleaveHiGrouped(c1)
	h0, h1 := b1.InterleaveLoGrouped(d1), b1.InterleaveHiGrouped(d1)
	s.p3, s.p2 = e0.InterleaveLoGrouped(f0), e0.InterleaveHiGrouped(f0)
	s.p1, s.p0 = e1.InterleaveLoGrouped(f1), e1.InterleaveHiGrouped(f1)
	s.q0, s.q1 = g0.InterleaveLoGrouped(h0), g0.InterleaveHiGrouped(h0)
	s.q2, s.q3 = g1.InterleaveLoGrouped(h1), g1.InterleaveHiGrouped(h1)
}

// storeColumns writes the four samples next to a vertical edge.
//
// Parameters:
//   - pix: the samples, from the fourth sample before the edge.
//   - stride: the distance between two rows.
//   - p1, p0, q0, q1: the values.
func storeColumns(pix pixelvec.View, stride int, p1, p0, q0, q1 vec.Int16x16) {
	limit := func(v vec.Int16x16) vec.Int16x16 {
		return v.Max(vec.BroadcastInt16x16(0)).Min(vec.BroadcastInt16x16(255))
	}
	// Each 16-bit element gets the values of two columns.
	left := limit(p1).Or(limit(p0).ShiftAllLeft(8))
	right := limit(q0).Or(limit(q1).ShiftAllLeft(8))
	low, high := left.InterleaveLoGrouped(right).AsUint32x8(), left.InterleaveHiGrouped(right).AsUint32x8()
	store := func(y int, rows vec.Uint32x4) { // It writes four rows.
		pix.Put4(y*stride+2, rows.GetElem(0))
		pix.Put4((y+1)*stride+2, rows.GetElem(1))
		pix.Put4((y+2)*stride+2, rows.GetElem(2))
		pix.Put4((y+3)*stride+2, rows.GetElem(3))
	}
	store(0, low.GetLo())
	store(4, high.GetLo())
	store(8, low.GetHi())
	store(12, high.GetHi())
}

// deblockChromaAVX2 is [deblockChroma] with vectors, for edges with eight samples.
//
// Parameters: refer to deblockLuma.
func deblockChromaAVX2(pix []uint8, e edge, l *limits, most int32) {
	if hasSmallVectors(pix, e) {
		filterChromaEdge(pix, e, l, false)
	} else {
		deblockChroma(pix, e, l, most)
	}
}

// deblockChromaStrongAVX2 is [deblockChromaStrong] with vectors, for edges with eight samples.
//
// Parameters: refer to deblockLuma.
func deblockChromaStrongAVX2(pix []uint8, e edge, l *limits) {
	if hasSmallVectors(pix, e) {
		filterChromaEdge(pix, e, l, true)
	} else {
		deblockChromaStrong(pix, e, l)
	}
}

// hasSmallVectors tells if [filterChromaEdge] can filter an edge.
//
// Parameters:
//   - pix: the plane.
//   - e: the edge.
func hasSmallVectors(pix []uint8, e edge) bool {
	return e.run == 2 && e.at+e.across+7*e.along+vectorSize <= len(pix)
}

// filterChromaEdge filters an edge of chroma with eight samples.
//
// Parameters:
//   - pix: the plane.
//   - e: the edge.
//   - l: the thresholds.
//   - isStrong: the edge is next to a macroblock without motion.
func filterChromaEdge(pix []uint8, e edge, l *limits, isStrong bool) {
	pixelvec.PrepareSmallVectors()
	step, number := e.across, 4 // The stride and the number of rows.
	if e.along != 1 {
		step, number = e.along, 8
	}
	rows := pixelvec.NewView(pix[e.at-2*e.across:], step, 8, number)
	row := func(at int) vec.Int16x8 { return rows.Load8(at).ExtendLo8ToUint16().BitsToInt16() }
	if e.along == 1 {
		p0, q0 := filterChromaWords(l, isStrong, row(0), row(step), row(2*step), row(3*step))
		order := vec.LoadInt8x16Array(&pixelvec.LowBytes)
		rows.Store8(step, p0.AsUint8x16().PermuteOrZero(order))
		rows.Store8(2*step, q0.AsUint8x16().PermuteOrZero(order))
		return
	}
	// Each step puts the elements of two rows at alternate positions.
	line := func(y int) vec.Int16x8 { return row(y * step) }
	r0, r1, r2, r3, r4, r5, r6, r7 := line(0), line(1), line(2), line(3), line(4), line(5), line(6), line(7)
	a0, a1, a2, a3 := r0.InterleaveLo(r4), r1.InterleaveLo(r5), r2.InterleaveLo(r6), r3.InterleaveLo(r7)
	b0, b1, b2, b3 := a0.InterleaveLo(a2), a1.InterleaveLo(a3), a0.InterleaveHi(a2), a1.InterleaveHi(a3)
	p0, q0 := filterChromaWords(l, isStrong, b0.InterleaveLo(b1), b0.InterleaveHi(b1), b2.InterleaveLo(b3), b2.InterleaveHi(b3))
	pairs := p0.Or(q0.ShiftAllLeft(8)).AsUint16x8()
	low, high := pairs.AsUint64x2().GetElem(0), pairs.AsUint64x2().GetElem(1)
	for y := range 4 {
		rows.Put2(y*step+1, uint16(low>>(16*y)))
		rows.Put2((y+4)*step+1, uint16(high>>(16*y)))
	}
}

// strengthPairs has the bytes of four 32-bit strengths that become the 16-bit strengths of eight samples.
var strengthPairs = [16]int8{0, 1, 0, 1, 4, 5, 4, 5, 8, 9, 8, 9, 12, 13, 12, 13}

// filterChromaWords returns the new values of the samples next to the edge, for eight positions on the edge.
//
// Parameters:
//   - l, isStrong: refer to [filterChromaEdge].
//   - p1, p0: the samples before the edge.
//   - q0, q1: the samples after the edge.
func filterChromaWords(l *limits, isStrong bool, p1, p0, q0, q1 vec.Int16x8) (newP0, newQ0 vec.Int16x8) {
	zero := vec.BroadcastInt16x8(0)
	beta := vec.BroadcastInt16x8(int16(l.beta))
	used := p0.Sub(q0).Abs().Less(vec.BroadcastInt16x8(int16(l.alpha))).
		And(p1.Sub(p0).Abs().Max(q1.Sub(q0).Abs()).Less(beta))
	if isStrong {
		two := vec.BroadcastInt16x8(2)
		newP0 = p1.ShiftAllLeft(1).Add(p0).Add(q1).Add(two).ShiftAllRight(2)
		newQ0 = q1.ShiftAllLeft(1).Add(q0).Add(p1).Add(two).ShiftAllRight(2)
		return p0.Add(newP0.Sub(p0).Masked(used)), q0.Add(newQ0.Sub(q0).Masked(used))
	}
	strength := vec.LoadInt32x4Array(&l.strengths).AsUint8x16().
		PermuteOrZero(vec.LoadInt8x16Array(&strengthPairs)).AsInt16x8()
	strength = strength.Add(vec.BroadcastInt16x8(1)).Masked(used) // The strength -1 becomes zero, thus nothing changes.
	delta := q0.Sub(p0).ShiftAllLeft(2).Add(p1).Sub(q1).Add(vec.BroadcastInt16x8(4)).ShiftAllRight(3)
	delta = delta.Max(strength.Neg()).Min(strength)
	largest := vec.BroadcastInt16x8(255)
	return p0.Add(delta).Max(zero).Min(largest), q0.Sub(delta).Max(zero).Min(largest)
}

// deblockLumaStrongAVX2 is [deblockLumaStrong] with vectors.
//
// Parameters: refer to deblockLuma.
func deblockLumaStrongAVX2(pix []uint8, e edge, l *limits) {
	if e.run != 4 || e.at < 4*e.across || e.at+3*e.across+15*e.along+vectorSize > len(pix) {
		deblockLumaStrong(pix, e, l)
		return
	}
	var s edgeWords // Go clears it with SSE instructions, thus this must be before the first AVX instruction.
	step := e.across
	if e.along == 1 {
		rows := pixelvec.NewView(pix[e.at-4*step:], step, vectorSize, 8)
		s.p3, s.p2, s.p1, s.p0 = load(rows, 0), load(rows, step), load(rows, 2*step), load(rows, 3*step)
		s.q0, s.q1, s.q2, s.q3 = load(rows, 4*step), load(rows, 5*step), load(rows, 6*step), load(rows, 7*step)
		p2, p1, p0, q0, q1, q2 := filterStrongWords(l, &s)
		rows.Store16(step, pixelvec.ToBytes(p2.ToBits()))
		rows.Store16(2*step, pixelvec.ToBytes(p1.ToBits()))
		rows.Store16(3*step, pixelvec.ToBytes(p0.ToBits()))
		rows.Store16(4*step, pixelvec.ToBytes(q0.ToBits()))
		rows.Store16(5*step, pixelvec.ToBytes(q1.ToBits()))
		rows.Store16(6*step, pixelvec.ToBytes(q2.ToBits()))
	} else {
		rows := pixelvec.NewView(pix[e.at-4:], e.along, 8, vectorSize)
		loadColumns(&s, rows, e.along)
		p2, p1, p0, q0, q1, q2 := filterStrongWords(l, &s)
		s.p2, s.p1, s.p0, s.q0, s.q1, s.q2 = p2, p1, p0, q0, q1, q2
		storeAllColumns(rows, e.along, &s)
	}
	vec.ClearUpperHalves()
}

// filterStrongWords returns the new values of the three samples before the edge and the three samples after it, for 16 positions
// on the edge.
//
// Parameters:
//   - l: the thresholds.
//   - s: the samples.
func filterStrongWords(l *limits, s *edgeWords) (p2, p1, p0, q0, q1, q2 vec.Int16x16) {
	beta, two := vec.BroadcastInt16x16(int16(l.beta)), vec.BroadcastInt16x16(2)
	used := isNear(s.p0, s.q0, vec.BroadcastInt16x16(int16(l.alpha))).And(isNear(s.p1, s.p0, beta)).And(isNear(s.q1, s.q0, beta))
	flat := isNear(s.p0, s.q0, vec.BroadcastInt16x16(int16(l.alpha>>2+2))).And(used)
	middle := s.p0.Add(s.q0).Add(two)
	p2, p1, p0 = strongSide(s.p3, s.p2, s.p1, s.p0, s.q1, middle, used, isNear(s.p2, s.p0, beta).And(flat))
	q2, q1, q0 = strongSide(s.q3, s.q2, s.q1, s.q0, s.p1, middle, used, isNear(s.q2, s.q0, beta).And(flat))
	return p2, p1, p0, q0, q1, q2
}

// strongSide returns the new values of the samples at one side of the edge.
//
// Parameters:
//   - d, c, b, a: the samples. The last one is next to the edge.
//   - other: the second sample at the other side.
//   - middle: the sum of the two samples next to the edge, plus two.
//   - used: the positions where the filter changes a sample.
//   - flat: the positions where the filter changes three samples.
func strongSide(d, c, b, a, other, middle vec.Int16x16, used, flat vec.Mask16x16) (newC, newB, newA vec.Int16x16) {
	sum := middle.Add(b) // The sum of the three samples next to the edge.
	newC = d.Add(c).ShiftAllLeft(1).Add(c).Add(sum).Add(vec.BroadcastInt16x16(2)).ShiftAllRight(3)
	newB = sum.Add(c).ShiftAllRight(2)
	three := sum.ShiftAllLeft(1).Add(c).Add(other).ShiftAllRight(3)
	one := b.ShiftAllLeft(1).Add(a).Add(other).Add(vec.BroadcastInt16x16(2)).ShiftAllRight(2)
	return newC.IfElse(flat, c), newB.IfElse(flat, b), three.IfElse(flat, one.IfElse(used, a))
}

// storeAllColumns writes the samples at the two sides of a vertical edge.
//
// Parameters:
//   - pix: the samples, from the fourth sample before the edge.
//   - stride: the distance between two rows.
//   - s: the values. They are not larger than 255.
func storeAllColumns(pix pixelvec.View, stride int, s *edgeWords) {
	// Each 16-bit element gets the values of two columns.
	a, b := s.p3.Or(s.p2.ShiftAllLeft(8)), s.p1.Or(s.p0.ShiftAllLeft(8))
	c, d := s.q0.Or(s.q1.ShiftAllLeft(8)), s.q2.Or(s.q3.ShiftAllLeft(8))
	a0, a1 := a.InterleaveLoGrouped(b).AsInt32x8(), a.InterleaveHiGrouped(b).AsInt32x8()
	c0, c1 := c.InterleaveLoGrouped(d).AsInt32x8(), c.InterleaveHiGrouped(d).AsInt32x8()
	store := func(y int, pair vec.Uint8x32) { // It writes two rows in each half of the macroblock.
		pix.StorePair8(y*stride, (y+1)*stride, pair.GetLo())
		pix.StorePair8((y+8)*stride, (y+9)*stride, pair.GetHi())
	}
	store(0, a0.InterleaveLoGrouped(c0).AsUint8x32())
	store(2, a0.InterleaveHiGrouped(c0).AsUint8x32())
	store(4, a1.InterleaveLoGrouped(c1).AsUint8x32())
	store(6, a1.InterleaveHiGrouped(c1).AsUint8x32())
}

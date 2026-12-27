// Inter prediction of VVC
// Copyright (C) 2022 Nuo Mi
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

// Ported to Go from libavcodec/vvc/inter.c and libavcodec/vvc/inter_template.c in FFmpeg 9.1.

package vvc

import (
	"sync"

	"github.com/avsuite-go/kernels/ffmpeg/h26x"
)

// These are the numbers of the samples that an interpolation uses before and after the position of the block.
const (
	marginBefore = h26x.MarginBefore
	marginAfter  = h26x.MarginAfter
	mostScaled   = 2*mostBlock + 2 // The largest size of the source of a block in a reference with a different size.
)

// The predicted blocks have 14 bits for each sample. There is one more sample at each side.
const (
	partStride = mostBlock + 16
	partStart  = partStride + 1 // The first element of the block.
)

// predicted is a block between the interpolation and the calculation of the samples.
type predicted [partStride * (mostBlock + 2)]int16

// block returns the values without the samples at the sides, for the package h26x.
func (p *predicted) block() h26x.Block[int16] {
	return h26x.Block[int16]{Pix: p[partStart:], Stride: partStride}
}

// These are the numbers of the interpolation filters.
const (
	filterNormal = iota
	filterHalf   // The filter for the positions in the middle between two samples is smoother.
	filterShrinkLess
	filterShrinkMore
	filterAffine
)

// chromaFilters returns the interpolation filters for chroma. They have the same number of factors as those for luma.
var chromaFilters = sync.OnceValue(func() *[3][32][8]int8 {
	var all [3][32][8]int8
	for i := range all {
		for j := range all[i] {
			copy(all[i][j][marginBefore-1:], constants.chroma[i][j][:])
		}
	}
	return &all
})

// interpolator has the temporary memory of the inter prediction.
type interpolator[P sample] struct {
	blocks [2]predicted
	rows   [(mostScaled + marginBefore + marginAfter) * partStride]int16 // The result of the horizontal filter.
	padded [(mostScaled + marginBefore + marginAfter) * (mostScaled + 16)]P
	other  [mostBlock * mostBlock]P // The inter prediction of a block that also has an intra prediction.
	flow   flowSums
}

// part is a part of a block in one plane, for the inter prediction.
type part struct {
	plane, x, y, width, height int // In samples of the plane.
	filter                     int // For luma: the type of the filter.
	hasBorder                  bool
}

// predictInter makes the inter prediction of the current block.
//
// Parameters:
//   - t: the tree with the block.
func (p *samplePainter[P]) predictInter(t *tree) {
	b := &t.block
	switch {
	case b.isSplit:
		p.predictSplit(t)
	case b.isAffine:
		p.predictAffine(t)
	default:
		filter := boolean(b.isHalf)
		width, height := b.width/b.columns, b.height/b.rows
		for y := b.y; y < b.y+b.height; y += height {
			for x := b.x; x < b.x+b.width; x += width {
				m, r := *t.motionAt(x, y), rectangle{x, y, width, height}
				from, usesFlow := m.vectors, b.usesFlow
				if b.refines {
					usesFlow = p.refine(t, &m, &r) && usesFlow
					eachRow(t.picture.motion, t.unitColumns, &r, unitBits, func(row []motion) { fill(row, m) })
				}
				for plane := range t.planes {
					p.predictPart(t, &m, &from, &r, plane, filter, usesFlow && plane == planeY)
				}
			}
		}
	}
	if !b.isCombined {
		p.mapLuma(t, p.planes[planeY].at(b.x, b.y), p.planes[planeY].stride)
	}
}

// mapLuma applies the brightness curve to the inter prediction of the current block.
//
// Parameters:
//   - t: the tree with the block.
//   - pix, stride: the samples.
func (p *samplePainter[P]) mapLuma(t *tree, pix []P, stride int) {
	c := t.slice.picture.curves
	if !t.slice.LMCSUsedFlag || c == nil {
		return
	}
	for y := range t.block.height {
		row := pix[y*stride:][:t.block.width]
		for x, v := range row {
			row[x] = P(c.forward[v])
		}
	}
}

// predictPart makes the prediction of a part of a block that has one motion.
//
// Parameters:
//   - t: the tree with the block.
//   - m: the motion.
//   - from: the vectors before the refinement in the decoder.
//   - r: the area in the luma plane.
//   - plane: the plane.
//   - filter: the type of the filter for luma.
//   - usesFlow: true to use the optical flow.
func (p *samplePainter[P]) predictPart(t *tree, m *motion, from *[2]vector, r *rectangle, plane, filter int, usesFlow bool) {
	q := part{
		plane: plane, x: r.x >> t.shiftX[plane], y: r.y >> t.shiftY[plane], width: r.width >> t.shiftX[plane],
		height: r.height >> t.shiftY[plane], filter: filter, hasBorder: usesFlow,
	}
	for i := range from {
		if m.lists>>i&1 != 0 {
			p.predictFrom(t, &p.interpolator.blocks[i], t.reference(i, m), m.vectors[i], from[i], &q)
		}
	}
	to := area[P]{p.planes[plane].at(q.x, q.y), p.planes[plane].stride}
	isCombined := t.block.isCombined && (plane == planeY || q.width > 2)
	if isCombined {
		to = area[P]{p.interpolator.other[:], mostBlock}
	}
	if usesFlow {
		p.addFlow(to, q.width, q.height, t.depth)
	} else {
		p.combine(t, to, m, &q)
	}
	if isCombined {
		p.predictIntra(t, r, plane)
		if plane == planeY {
			p.mapLuma(t, to.pix, to.stride)
		}
		weight := uint32(t.intraWeight())
		for y := range q.height {
			row := p.planes[plane].at(q.x, q.y+y)[:q.width]
			for x, v := range to.at(0, y)[:q.width] {
				row[x] = P((uint32(row[x])*weight + uint32(v)*(4-weight) + 2) >> 2)
			}
		}
	}
}

// intraWeight returns the weight of the intra prediction of the current block in quarters.
func (t *tree) intraWeight() int {
	b := &t.block
	weight := 1
	if t.near.above && t.motionAt(b.x+b.width-1, b.y-1).lists == listsNone {
		weight++
	}
	if t.near.left && t.motionAt(b.x-1, b.y+b.height-1).lists == listsNone {
		weight++
	}
	return weight
}

// predictFrom makes a prediction from one reference.
//
// Parameters:
//   - t: the tree with the block.
//   - to: the output.
//   - r: the reference.
//   - v: the vector.
//   - from: the vector before the refinement in the decoder.
//   - q: the part of the block.
func (p *samplePainter[P]) predictFrom(t *tree, to *predicted, r *reference, v, from vector, q *part) {
	if r.picture == nil {
		clear(to[:])
		return
	}
	if r.isScaled {
		p.predictScaled(t, to, r, v, q)
		return
	}
	shiftX, shiftY := t.shiftX[q.plane], t.shiftY[q.plane]
	x, y := q.x+int(v.x>>(4+shiftX)), q.y+int(v.y>>(4+shiftY))
	src := p.fetch(t, r.picture, q.plane, rectangle{x, y, q.width, q.height}, q.x+int(from.x>>(4+shiftX)), q.y+int(from.y>>(4+shiftY)))
	fractionX, fractionY := v.x&(16<<shiftX-1), v.y&(16<<shiftY-1)
	var filterX, filterY *[8]int8
	if q.plane == planeY {
		filters := &constants.luma[q.filter]
		filterX, filterY = &filters[fractionX], &filters[fractionY]
	} else {
		fractionX, fractionY = fractionX<<(1-shiftX), fractionY<<(1-shiftY)
		filters := &chromaFilters()[0]
		filterX, filterY = &filters[fractionX], &filters[fractionY]
	}
	if fractionX == 0 {
		filterX = nil
	}
	if fractionY == 0 {
		filterY = nil
	}
	p.common.Interpolate(to.block(), src.block(), q.width, q.height, filterX, filterY, uint(t.depth), p.interpolator.rows[:])
	if q.hasBorder {
		first := (marginBefore-1+int(fractionY>>3))*src.stride + marginBefore - 1 + int(fractionX>>3)
		addBorder(to, src.pix[first:], src.stride, q.width, q.height, uint(14-t.depth))
	}
}

// addBorder writes the samples around a predicted block. They have no interpolation.
//
// Parameters:
//   - to: the block.
//   - pix, stride: the samples of the reference. The first one is above the block and to the left.
//   - width, height: the size of the block.
//   - shift: the number of additional bits.
func addBorder[P sample](to *predicted, pix []P, stride, width, height int, shift uint) {
	for x := range width + 2 {
		to[x] = int16(pix[x]) << shift
		to[(height+1)*partStride+x] = int16(pix[(height+1)*stride+x]) << shift
	}
	for y := 1; y <= height; y++ {
		to[y*partStride] = int16(pix[y*stride]) << shift
		to[y*partStride+width+1] = int16(pix[y*stride+width+1]) << shift
	}
}

// combine calculates the samples from one or two predictions.
//
// Parameters:
//   - t: the tree with the block.
//   - to: the output.
//   - m: the motion.
//   - q: the part of the block.
func (p *samplePainter[P]) combine(t *tree, to area[P], m *motion, q *part) {
	hasWeights := t.slice.SliceType == sliceP && t.pps.WeightedPredFlag || t.slice.SliceType == sliceB && t.pps.WeightedBipredFlag
	weights := t.slice.weights
	shift := uint(14 - t.depth)
	blocks := &p.interpolator.blocks
	if m.lists != listsBoth {
		i := int(m.lists - listsFirst)
		if !hasWeights {
			p.common.Round(to.block(), blocks[i].block(), q.width, q.height, shift, p.most)
			return
		}
		w := &weights.lists[i][m.references[i]]
		if !t.reference(i, m).isScaled { // FFmpeg does not use the logarithm of the factor 1 for these references.
			shift += uint(weights.shifts[q.plane])
		}
		one := h26x.Weights{First: w.factors[q.plane], Offset: 1<<(shift-1) + w.offsets[q.plane]<<(uint(t.depth-8)+shift), Shift: shift}
		p.common.MixWeighted(to.block(), blocks[i].block(), blocks[i].block(), q.width, q.height, one, p.most)
		return
	}
	shift++
	both, offset := h26x.Weights{}, int32(0)
	switch {
	case m.weight != 0 && !t.block.isCombined:
		both.Second = [5]int32{4, 5, 3, 10, -2}[m.weight]
		both.First = 8 - both.Second
		shift += 2
	case m.weight == 0 && hasWeights && !t.block.refines:
		first, second := &weights.lists[0][m.references[0]], &weights.lists[1][m.references[1]]
		both.First, both.Second = first.factors[q.plane], second.factors[q.plane]
		offset = (first.offsets[q.plane] + second.offsets[q.plane]) << uint(t.depth-8)
		shift += uint(weights.shifts[q.plane])
	default:
		p.common.Average(to.block(), blocks[0].block(), blocks[1].block(), q.width, q.height, shift, p.most)
		return
	}
	both.Offset, both.Shift = (offset+1)<<(shift-1), shift
	p.common.MixWeighted(to.block(), blocks[0].block(), blocks[1].block(), q.width, q.height, both, p.most)
}

// span is a range of coordinates.
type span struct{ start, end int }

// within makes the range smaller, but keeps one coordinate or more.
//
// Parameters:
//   - o: the other range.
func (s span) within(o span) span {
	return span{min(max(s.start, o.start), s.end-1), max(min(s.end, o.end), s.start+1)}
}

// fetch returns the samples of a reference for the interpolation. The first one is marginBefore samples to the left of the block
// and above it.
//
// Parameters:
//   - t: the tree with the current block.
//   - r: the reference.
//   - plane: the plane.
//   - at: the position of the block in the reference.
//   - x, y: the position before the refinement in the decoder. The function does not use samples that this position does not use.
func (p *samplePainter[P]) fetch(t *tree, r *picture, plane int, at rectangle, x, y int) area[P] {
	l := r.layout
	shiftX, shiftY := l.shiftX[plane], l.shiftY[plane]
	s := &l.subpictures[min(t.slice.subpicture, len(l.subpictures)-1)]
	columns, rows := span{s.x >> shiftX, (s.x + s.width) >> shiftX}, span{s.y >> shiftY, (s.y + s.height) >> shiftY}
	before, after := marginBefore, marginAfter
	if plane != planeY {
		before, after = 1, 2
	}
	usedX, usedY := span{x - before, x + at.width + after}, span{y - before, y + at.height + after}
	isRefined := x != at.x || y != at.y
	if isRefined {
		rows = rows.within(usedY)
	}
	r.rows.Wait(min(max(at.y+at.height+after, 1)<<shiftY, l.height))
	from := area[P]{samplesOf[P](&r.samples)[plane], r.strides[plane]}
	width, height := at.width+marginBefore+marginAfter, at.height+marginBefore+marginAfter
	left, top := at.x-marginBefore, at.y-marginBefore

	// If the picture repeats, a part of the block or the full block can move to the other side of the picture.
	limits := func(moved int) span {
		if !isRefined {
			return columns
		}
		return columns.within(span{usedX.start + moved, usedX.end + moved})
	}
	moved, second := 0, width // The distance for the first part, and the start of the second part.
	movedSecond, limitsSecond := 0, span{}
	limitsFirst := limits(0)
	if t.pps.RefWraparoundEnabledFlag {
		size, distance := l.width>>shiftX, l.wraparound<<l.cellBits>>shiftX
		start, end := max(at.x, x)-before, min(at.x, x)+at.width+after
		switch {
		case start >= 0 && end <= size:
		case end <= 0:
			moved, limitsFirst = distance, limits(distance)
		case start >= size:
			moved, limitsFirst = -distance, limits(-distance)
		case start < 0:
			moved, second = distance, min(max(-left, 0), width)
			limitsFirst, limitsSecond = columns, columns
			if isRefined {
				limitsFirst = columns.within(span{usedX.start + distance, distance})
				limitsSecond = columns.within(span{0, usedX.end})
			}
		default:
			movedSecond, second = -distance, min(max(size-left, 0), width)
			limitsFirst, limitsSecond = columns, columns
			if isRefined {
				limitsFirst = columns.within(span{usedX.start, size})
				limitsSecond = columns.within(span{size - distance, usedX.end - distance})
			}
		}
	}
	left += moved
	if second == width && left >= limitsFirst.start && left+width <= limitsFirst.end && top >= rows.start && top+height <= rows.end {
		return area[P]{from.pix[top*from.stride+left:], from.stride}
	}
	to := area[P]{p.interpolator.padded[:], mostScaled + 16}
	pad(to, from, left, top, second, height, limitsFirst, rows)
	if second < width {
		pad(area[P]{to.pix[second:], to.stride}, from, left-moved+second+movedSecond, top, width-second, height, limitsSecond, rows)
	}
	return to
}

// pad copies a block. The samples outside of the limits get the value of the nearest sample.
//
// Parameters:
//   - to: the output.
//   - from: the plane.
//   - x, y, width, height: the block.
//   - columns, rows: the limits.
func pad[P sample](to, from area[P], x, y, width, height int, columns, rows span) {
	// These are the first column with its own sample, and the column after the last one.
	start := min(max(columns.start-x, 0), width)
	end := max(min(columns.end-x, width), start)
	for i := range height {
		row := to.at(0, i)[:width]
		src := from.pix[min(max(y+i, rows.start), rows.end-1)*from.stride:]
		if start > 0 {
			fill(row[:start], src[columns.start])
		}
		if start < end {
			copy(row[start:end], src[x+start:])
		}
		if end < width {
			fill(row[end:], src[columns.end-1])
		}
	}
}

// predictScaled makes a prediction from a reference with a different size.
//
// Parameters:
//   - t: the tree with the block.
//   - to: the output.
//   - r: the reference.
//   - v: the vector.
//   - q: the part of the block.
func (p *samplePainter[P]) predictScaled(t *tree, to *predicted, r *reference, v vector, q *part) {
	const precision = 10 // The number of bits after the point in a position.
	isChroma := boolean(q.plane != planeY)
	place := func(at, offset int, v int32, scale int, shift uint, isCollocated bool) int {
		added := 0
		if isChroma != 0 && !isCollocated {
			added = 8 * (scale - 1<<14)
		}
		position := ((at-offset<<shift)<<(4+shift)+int(v))*scale + added
		sign := 1
		if position <= 0 {
			sign = -1
		}
		return sign*((position*sign+128<<isChroma)>>(8+isChroma)) + offset<<(precision-shift) + 32>>isChroma
	}
	window := &t.picture.window
	x := place(q.x, window.x, v.x, r.scaleX, t.shiftX[q.plane], t.ChromaHorizontalCollocatedFlag)
	y := place(q.y, window.y, v.y, r.scaleY, t.shiftY[q.plane], t.ChromaVerticalCollocatedFlag)
	stepX, stepY := (r.scaleX+8)>>4, (r.scaleY+8)>>4
	filterFor := func(scale int) (filters [][8]int8) {
		size := boolean(scale > 20480) + boolean(scale > 28672)
		switch {
		case isChroma != 0:
			return chromaFilters()[size][:]
		case t.block.isAffine:
			return constants.luma[filterAffine+size][:]
		case size > 0:
			size++ // The filter with number 1 is for a different purpose.
		}
		return constants.luma[size][:]
	}
	filtersX, filtersY := filterFor(r.scaleX), filterFor(r.scaleY)
	firstX, firstY := x>>precision, y>>precision
	sourceSize := func(at, step, count int) int { return (at+(count-1)*step)>>precision - at>>precision + 1 }
	source := rectangle{firstX, firstY, sourceSize(x, stepX, q.width), sourceSize(y, stepY, q.height)}
	src := p.fetch(t, r.picture, q.plane, source, firstX, firstY)

	fraction := func(at int) int { return at >> (6 - isChroma) & (16<<isChroma - 1) }
	rows, shift := p.interpolator.rows[:], uint(t.depth-8)
	for i := range q.width {
		at := x + i*stepX
		f := &filtersX[fraction(at)]
		column := at>>precision - firstX
		for j := range source.height + marginBefore + marginAfter {
			sum := int32(0)
			for k, v := range src.at(column, j)[:len(f)] {
				sum += int32(v) * int32(f[k])
			}
			rows[j*partStride+i] = int16(sum >> shift)
		}
	}
	for i := range q.height {
		at := y + i*stepY
		h26x.FilterLine(to[partStart+i*partStride:][:q.width], rows[(at>>precision-firstY)*partStride:], partStride, &filtersY[fraction(at)], 6)
	}
}

// predictSplit makes the prediction of the current block from two parts with an oblique edge.
//
// Parameters:
//   - t: the tree with the block.
func (p *samplePainter[P]) predictSplit(t *tree) {
	b := &t.block
	e := newEdge(b.partition, b.width, b.height)
	shift := uint(17 - t.depth)
	for plane := range t.planes {
		shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
		q := part{plane: plane, x: b.x >> shiftX, y: b.y >> shiftY, width: b.width >> shiftX, height: b.height >> shiftY}
		for i := range b.halves {
			m := &b.halves[i]
			list := int(m.lists - listsFirst)
			p.predictFrom(t, &p.interpolator.blocks[i], t.reference(list, m), m.vectors[list], m.vectors[list], &q)
		}
		for y := range q.height {
			out := p.planes[plane].at(q.x, q.y+y)[:q.width]
			at := partStart + y*partStride
			first, second := p.interpolator.blocks[0][at:][:q.width], p.interpolator.blocks[1][at:][:q.width]
			for x := range out {
				weight := e.weight(x<<shiftX, y<<shiftY)
				out[x] = limit[P]((int32(first[x])*weight+int32(second[x])*(8-weight)+1<<(shift-1))>>shift, p.most)
			}
		}
	}
}

// weight returns the weight of the first part for a sample. The largest weight is 8.
//
// Parameters:
//   - x, y: the position in the block.
func (e *edge) weight(x, y int) int32 {
	distance := (2*(x+e.x)+1)*e.stepX + (2*(y+e.y)+1)*e.stepY
	if e.isFlipped {
		distance = -distance
	}
	return int32(min(max((32+distance+4)>>3, 0), 8))
}

// predictAffine makes the prediction of a block whose parts have different vectors.
//
// Parameters:
//   - t: the tree with the block.
func (p *samplePainter[P]) predictAffine(t *tree) {
	b := &t.block
	for y := 0; y < b.height; y += 4 {
		for x := 0; x < b.width; x += 4 {
			m := t.motionAt(b.x+x, b.y+y)
			q := part{x: b.x + x, y: b.y + y, width: 4, height: 4, filter: filterAffine}
			for i, v := range m.vectors {
				if m.lists>>i&1 != 0 {
					q.hasBorder = b.usesSlopes[i]
					to := &p.interpolator.blocks[i]
					p.predictFrom(t, to, t.reference(i, m), v, v, &q)
					if q.hasBorder {
						addSlopes(to, &b.slopes[i], t.depth)
					}
				}
			}
			p.combine(t, area[P]{p.planes[planeY].at(q.x, q.y), p.planes[planeY].stride}, m, &q)
		}
	}
	if t.planes == 1 {
		return
	}
	// The blocks of chroma have a size of 4x4, and use the mean value of two vectors.
	stepX, stepY := 4<<t.shiftX[planeCb], 4<<t.shiftY[planeCb]
	for y := b.y; y < b.y+b.height; y += stepY {
		for x := b.x; x < b.x+b.width; x += stepX {
			m, other := *t.motionAt(x, y), t.motionAt(x+stepX-4, y+stepY-4)
			for i := range m.vectors {
				m.vectors[i] = m.vectors[i].add(other.vectors[i]).rounded(1)
			}
			for plane := planeCb; plane <= planeCr; plane++ {
				p.predictPart(t, &m, &m.vectors, &rectangle{x, y, stepX, stepY}, plane, filterNormal, false)
			}
		}
	}
}

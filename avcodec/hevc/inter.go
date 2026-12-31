// HEVC prediction from other pictures
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

// Ported to Go from libavcodec/hevc/hevcdec.c and h26x/h2656_inter_template.c in FFmpeg 9.1.

package hevc

import (
	"github.com/avsuite-go/ffmpeg/internal/prefetch"
	"github.com/avsuite-go/kernels/ffmpeg/h26x"
)

// partStride is the distance between two rows of a predicted block before the last calculation.
const partStride = 64

// predicted is a block with more bits for each sample. The values have 14 bits.
type predicted [partStride * 64]int16

// block returns the values as a block for the package h26x.
func (p *predicted) block() h26x.Block[int16] {
	return h26x.Block[int16]{Pix: p[:], Stride: partStride}
}

// lumaFilters gives the factors for the positions between two samples of luma.
var lumaFilters = [4][8]int8{
	{0, 0, 0, 64, 0, 0, 0, 0},
	{-1, 4, -10, 58, 17, -5, 1, 0},
	{-1, 4, -11, 40, 40, -11, 4, -1},
	{0, 1, -5, 17, 58, -10, 4, -1},
}

// chromaFilters gives the factors for the positions between two samples of chroma. They have the same length as those for luma.
var chromaFilters = [8][8]int8{
	{0, 0, 0, 64, 0, 0, 0, 0},
	{0, 0, -2, 58, 10, -2, 0, 0},
	{0, 0, -4, 54, 16, -2, 0, 0},
	{0, 0, -6, 46, 28, -4, 0, 0},
	{0, 0, -4, 36, 36, -4, 0, 0},
	{0, 0, -4, 28, 46, -6, 0, 0},
	{0, 0, -2, 16, 54, -4, 0, 0},
	{0, 0, -2, 10, 58, -2, 0, 0},
}

const (
	mostSource = 64 + h26x.MarginBefore + h26x.MarginAfter
)

// weights are the parameters of a prediction that changes the brightness.
type weights struct {
	factor, offset int32
}

// paintInter makes the prediction of a block from one or two other pictures.
//
// Parameters:
//   - t: the state of the picture.
//   - b: the block.
//   - m: the motion of the block.
func (p *samplePainter[P]) paintInter(t *tree, b *predictionBlock, m *motion) {
	var references [2]*picture
	for list := range references {
		if m.lists>>uint(list)&1 == 0 {
			continue
		}
		r := t.slice.reference(list, m.references[list]).picture
		if r == nil {
			return
		}
		// Blocks above the picture use its first row.
		r.rows.Wait(min(max(b.y+b.height+int(m.vectors[list].y>>2)+h26x.MarginAfter<<t.shiftY[1], 1), t.height))
		references[list] = r
		p.request(t, b, m.vectors[list], r)
	}
	for plane := range t.planes {
		p.predictPlane(t, plane, b, m, &references)
	}
}

// request asks the processor to load the samples of another picture for all planes of a block, and also those at their right side. The
// loads for the last planes then occur during the prediction of the first plane. The subsequent block frequently has almost the same
// motion, thus it uses the samples at the right side. Refer to package prefetch.
//
// Parameters:
//   - t: the state of the picture.
//   - b: the block.
//   - v: the vector.
//   - r: the other picture.
func (p *samplePainter[P]) request(t *tree, b *predictionBlock, v vector, r *picture) {
	for plane, pix := range samplesOf[P](&r.samples)[:t.planes] {
		shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
		x, y := b.x>>shiftX+int(v.x)>>(2+shiftX), b.y>>shiftY+int(v.y)>>(2+shiftY)
		at, rows := y*r.strides[plane]+x, b.height>>shiftY
		prefetch.Rows(pix, at, r.strides[plane], rows)
		prefetch.Rows(pix, at+b.width>>shiftX, r.strides[plane], rows)
	}
}

// predictPlane makes the prediction of a block in one plane.
//
// Parameters:
//   - t: the state of the picture.
//   - plane: the plane.
//   - b: the block.
//   - m: the motion of the block.
//   - references: the pictures. An element is nil if the block does not use the list.
func (p *samplePainter[P]) predictPlane(t *tree, plane int, b *predictionBlock, m *motion, references *[2]*picture) {
	dst := p.at(t, plane, b.x, b.y)
	width, height := b.width>>t.shiftX[plane], b.height>>t.shiftY[plane]
	most := int32(1)<<uint(t.depth) - 1
	shift := uint(14 - t.depth)
	s := t.slice
	if references[0] != nil && references[1] != nil {
		for list, r := range references {
			src, filterX, filterY := p.locate(t, plane, b, m.vectors[list], r)
			p.common.Interpolate(p.parts[list].block(), src.block(), width, height, filterX, filterY, uint(t.depth), p.rows[:])
		}
		if !s.isWeighted {
			p.common.Average(dst.block(), p.parts[0].block(), p.parts[1].block(), width, height, shift+1, most)
			return
		}
		first, second := s.weight(0, m.references[0], plane), s.weight(1, m.references[1], plane)
		both := h26x.Weights{First: first.factor, Second: second.factor, Shift: shift + s.weightShift(plane) + 1}
		both.Offset = (first.offset + second.offset + 1) << (both.Shift - 1)
		p.common.MixWeighted(dst.block(), p.parts[0].block(), p.parts[1].block(), width, height, both, most)
		return
	}
	list := 0
	if references[0] == nil {
		list = 1
	}
	src, filterX, filterY := p.locate(t, plane, b, m.vectors[list], references[list])
	if !s.isWeighted && filterX == nil && filterY == nil {
		origin := h26x.MarginBefore*src.stride + h26x.MarginBefore
		for y := range height {
			copy(dst.pix[y*dst.stride:][:width], src.pix[origin+y*src.stride:])
		}
		return
	}
	p.common.Interpolate(p.parts[0].block(), src.block(), width, height, filterX, filterY, uint(t.depth), p.rows[:])
	if !s.isWeighted {
		p.common.Round(dst.block(), p.parts[0].block(), width, height, shift, most)
		return
	}
	w := s.weight(list, m.references[list], plane)
	shift += s.weightShift(plane)
	one := h26x.Weights{First: w.factor, Offset: 1<<shift>>1 + w.offset<<shift, Shift: shift}
	p.common.MixWeighted(dst.block(), p.parts[0].block(), p.parts[0].block(), width, height, one, most)
}

// locate finds the samples for the prediction of a block. It copies them if some of them are not in the picture. The output starts
// at the first sample that a filter uses. A filter is nil if the position is on a sample.
//
// Parameters:
//   - t: the state of the picture.
//   - plane: the plane.
//   - b: the block.
//   - v: the vector.
//   - r: the other picture.
func (p *samplePainter[P]) locate(t *tree, plane int, b *predictionBlock, v vector, r *picture) (src area[P], filterX, filterY *[8]int8) {
	shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
	partX, partY := int(v.x)&(4<<shiftX-1), int(v.y)&(4<<shiftY-1)
	filters := lumaFilters[:]
	if plane > 0 {
		filters = chromaFilters[:]
		partX, partY = partX<<(1-shiftX), partY<<(1-shiftY)
	}
	if partX != 0 {
		filterX = &filters[partX]
	}
	if partY != 0 {
		filterY = &filters[partY]
	}
	// The position and the size are those of the samples that the filters use. The output has all margins, but only a filter uses them.
	x, y := b.x>>shiftX+int(v.x)>>(2+shiftX), b.y>>shiftY+int(v.y)>>(2+shiftY)
	columns, rows := b.width>>shiftX, b.height>>shiftY
	marginX, marginY := h26x.MarginBefore, h26x.MarginBefore // The parts of the margins that no filter uses.
	if filterX != nil {
		x, columns, marginX = x-h26x.MarginBefore, columns+h26x.MarginBefore+h26x.MarginAfter, 0
	}
	if filterY != nil {
		y, rows, marginY = y-h26x.MarginBefore, rows+h26x.MarginBefore+h26x.MarginAfter, 0
	}
	width, height := t.planeSize(plane)
	pix, stride := samplesOf[P](&r.samples)[plane], r.strides[plane]
	start := (y-marginY)*stride + x - marginX
	if x >= 0 && y >= 0 && x+columns <= width && y+rows <= height && start >= 0 {
		return area[P]{pix[start:], stride}, filterX, filterY
	}
	src = area[P]{p.outside[:], mostSource}
	copyOutside(area[P]{src.pix[marginY*mostSource+marginX:], mostSource}, area[P]{pix, stride}, x, y, columns, rows, width, height)
	return src, filterX, filterY
}

// copyOutside copies a block that is not fully in a picture. The samples outside the picture have the value of the nearest sample.
//
// Parameters:
//   - dst: the output.
//   - src: the picture.
//   - x, y: the position of the block in the picture.
//   - columns, rows: the size of the block.
//   - width, height: the size of the picture.
func copyOutside[P sample](dst, src area[P], x, y, columns, rows, width, height int) {
	left := min(max(-x, 0), columns)                  // The number of columns to the left of the picture.
	inside := max(min(x+columns, width)-max(x, 0), 0) // The number of columns in the picture.
	if inside == 0 {
		left = 0
		if x < 0 {
			left = columns
		}
	}
	last := -1
	for i := range rows {
		out := dst.pix[i*dst.stride:][:columns]
		from := min(max(y+i, 0), height-1)
		if from == last {
			copy(out, dst.pix[(i-1)*dst.stride:])
			continue
		}
		last = from
		row := src.pix[from*src.stride:][:width]
		fillSamples(out[:left], row[0])
		if inside > 0 {
			copy(out[left:left+inside], row[max(x, 0):])
		}
		fillSamples(out[left+inside:], row[width-1])
	}
}

// filteredRows has the rows of a block after the horizontal filter.
type filteredRows [mostSource * partStride]int16

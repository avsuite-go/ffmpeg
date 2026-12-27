// Sequence of the filters of VVC, and the sample adaptive offset
// Copyright (C) 2021 Nuo Mi
// Copyright (C) 2024 Nuo Mi
// Copyright (C) 2012 - 2013 Guillaume Martres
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

// Ported to Go from libavcodec/vvc/filter.c and libavcodec/h26x/h2656_sao_template.c in FFmpeg 9.1.

package vvc

// filterBorder is the number of samples around a block that the filters after the deblocking filter can read.
const filterBorder = 3

// filters has the temporary memory of the filters.
type filters[P sample] struct {
	deblocked [3]window[P]                                                             // The samples before the sample adaptive offset.
	adjusted  [3]window[P]                                                             // The samples before the adaptive filter.
	isolated  [(mostBlock+2*filterBorder)*(mostBlock+2*filterBorder) + vectorPadding]P // A block with its own border.
	adaptive  adaptiveState
}

// window has a copy of the samples of a row of coding tree blocks. Thus the filters do not read samples that they changed. The
// window also has the adjacent samples. Outside of the picture, these are equal to the nearest samples.
type window[P sample] struct {
	area[P]
	row    int // The row, or a negative number if the window is empty.
	height int // The number of rows of samples without the border.
}

// load copies a row of coding tree blocks.
//
// Parameters:
//   - from: the plane.
//   - width, height: the size of the plane.
//   - row: the row.
//   - size: the height of a coding tree block in samples of the plane.
func (w *window[P]) load(from *area[P], width, height, row, size int) {
	const border = filterBorder
	if stride := width + 2*border; stride != w.stride || len(w.pix) != stride*(size+2*border)+vectorPadding {
		w.area, w.row = area[P]{make([]P, stride*(size+2*border)+vectorPadding), stride}, -2
	}
	top := row * size
	w.height = min(size, height-top)
	copyRow := func(y int) {
		to := w.pix[(y+border)*w.stride:][:w.stride]
		src := from.at(0, min(max(top+y, 0), height-1))[:width]
		copy(to[border:], src)
		fill(to[:border], src[0])
		fill(to[border+width:], src[width-1])
	}
	if row > 0 && w.row == row-1 {
		// The filter already changed these samples in the picture.
		copy(w.pix[:border*w.stride], w.pix[size*w.stride:])
	} else {
		for y := -border; y < 0; y++ {
			copyRow(y)
		}
	}
	for y := range w.height + border {
		copyRow(y)
	}
	w.row = row
}

// block returns the samples of a block with its border.
//
// Parameters:
//   - x, y: the position in the row of coding tree blocks.
func (w *window[P]) block(x, y int) area[P] { return area[P]{w.at(x, y), w.stride} }

// startFilters prepares the filters for a picture.
//
// Parameters:
//   - t: the tree of the picture.
func (p *samplePainter[P]) startFilters(t *tree) {
	for i := range p.filters.deblocked {
		p.filters.deblocked[i].row, p.filters.adjusted[i].row = -2, -2
	}
	p.filters.adaptive.filters = nil
}

// filter implements [painter].
func (p *samplePainter[P]) filter(t *tree, row int) {
	p.unmapRow(t, row)
	p.deblockRow(t, row)
	// Each filter needs the samples of the subsequent row after the previous filter.
	isLast := row == t.rows-1
	offset, adaptive := row, row
	if t.SAOEnabledFlag {
		offset, adaptive = row-1, row-1
		p.offsetRow(t, offset)
		if isLast {
			p.offsetRow(t, row)
		}
	}
	complete := (offset + 1) << t.blockBits
	if t.ALFEnabledFlag {
		adaptive--
		complete = (adaptive + 1) << t.blockBits
		p.adaptRow(t, adaptive)
		for next := adaptive + 1; isLast && next < t.rows; next++ {
			p.adaptRow(t, next)
		}
	} else if !t.SAOEnabledFlag {
		complete -= 8 // The deblocking filter can change these rows with the subsequent coding tree blocks.
	}
	if !isLast && complete > 0 {
		t.picture.rows.Report(complete)
	}
}

// unmapRow changes the luma of a row of coding tree blocks back to the brightness of the picture.
//
// Parameters:
//   - t: the tree of the picture.
//   - row: the row.
func (p *samplePainter[P]) unmapRow(t *tree, row int) {
	for column := range t.columns {
		s := t.slices[t.picture.owners[row*t.columns+column]]
		if !s.LMCSUsedFlag || s.picture.curves == nil {
			continue
		}
		curve := s.picture.curves.inverse
		x, y := column<<t.blockBits, row<<t.blockBits
		width := min(t.blockSize, t.width-x)
		for i := range min(t.blockSize, t.height-y) {
			samples := p.planes[planeY].at(x, y+i)[:width]
			for j, v := range samples {
				samples[j] = P(curve[v])
			}
		}
	}
}

// side is the position of an adjacent block.
type side struct{ x, y int }

// These are the sides of a block.
const (
	sideLeft = iota
	sideTop
	sideRight
	sideBottom
)

// sides has the position of the adjacent block for each side.
var sides = [4]side{{-1, 0}, {0, -1}, {1, 0}, {0, 1}}

// isClosed tells if the filters must not use the samples after a side of a coding tree block. The function does not examine the
// slices.
//
// Parameters:
//   - s: the slice of the block.
//   - column, row: the position of the block.
//   - n: the side.
func (t *tree) isClosed(s *slice, column, row, n int) bool {
	at, starts, size := row, t.tileTop, t.rows
	if sides[n].x != 0 {
		at, starts, size = column, t.tileLeft, t.columns
	}
	isAfter := n >= sideRight
	edge := at + boolean(isAfter) // The first position after the edge.
	if edge == 0 || edge == size {
		return true
	}
	if !t.pps.LoopFilterAcrossTilesEnabledFlag && starts[edge] == edge || s.picture.isBoundary(edge<<t.blockBits, sides[n].x != 0) {
		return true
	}
	if len(t.Subpics) == 0 || t.Subpics[s.subpicture].LoopFilterAcrossSubpicEnabledFlag {
		return false
	}
	p := &t.Subpics[s.subpicture]
	first, count := p.CTUTopLeftY, p.HeightMinus1+1
	if sides[n].x != 0 {
		first, count = p.CTUTopLeftX, p.WidthMinus1+1
	}
	return edge == first+boolean(isAfter)*count
}

// canCross tells if a filter can use the samples of an other coding tree block, although it can be in a different slice.
//
// Parameters:
//   - column, row: the position of the block. The other block must be in the picture.
//   - to: the position of the other block.
func (t *tree) canCross(column, row int, to side) bool {
	owners := t.picture.owners
	return t.pps.LoopFilterAcrossSlicesEnabledFlag ||
		owners[row*t.columns+column] == owners[(row+to.y)*t.columns+column+to.x]
}

// offsetSteps has the direction to one of the two samples for each class of edges. The other sample is in the opposite direction.
var offsetSteps = [4]side{{-1, 0}, {0, -1}, {-1, -1}, {1, -1}}

// offsetRow adds the sample adaptive offset to a row of coding tree blocks.
//
// Parameters:
//   - t: the tree of the picture.
//   - row: the row. The function does nothing if it is negative.
func (p *samplePainter[P]) offsetRow(t *tree, row int) {
	if row < 0 {
		return
	}
	blocks := t.blocks[row*t.columns:][:t.columns]
	for plane := range t.planes {
		isUsed := false
		for i := range blocks {
			isUsed = isUsed || blocks[i].offsets[plane].kind != offsetNone
		}
		if !isUsed {
			continue
		}
		width, height := t.planeSize(plane)
		w := &p.filters.deblocked[plane]
		w.load(&p.planes[plane], width, height, row, t.blockSize>>t.shiftY[plane])
		for column := range blocks {
			o := &blocks[column].offsets[plane]
			x := column << t.blockBits >> t.shiftX[plane]
			size := min(t.blockSize>>t.shiftX[plane], width-x)
			to := area[P]{p.planes[plane].at(x, row<<t.blockBits>>t.shiftY[plane]), p.planes[plane].stride}
			switch o.kind {
			case offsetBands:
				var bands [32]int16
				for i, v := range o.offsets {
					bands[(int(o.class)+i)&31] = v
				}
				p.common.OffsetBands(to.block(), to.block(), size, w.height, &bands, uint(t.depth))
			case offsetEdges:
				from := w.block(x, 0)
				values := [5]int16{o.offsets[0], o.offsets[1], 0, o.offsets[2], o.offsets[3]}
				step := offsetSteps[o.class]
				start := area[P]{from.at(filterBorder-1, filterBorder-1), from.stride}
				p.common.OffsetEdges(to.block(), start.block(), size, w.height, step.y*from.stride+step.x, &values, p.most)
				t.keepSamples(column, row, plane, offsetSteps[o.class], func(x, y, width, height int) {
					x, width = min(x, size-1), min(width, size)
					y, height = min(y, w.height-1), min(height, w.height)
					for i := y; i < y+height; i++ {
						copy(to.at(x, i)[:width], from.at(x+filterBorder, i+filterBorder))
					}
				})
			}
		}
	}
}

// keepSamples finds the samples of a coding tree block that the offset for edges must not change, because the filter must not use
// one of their two adjacent samples.
//
// Parameters:
//   - column, row: the position of the coding tree block.
//   - plane: the plane.
//   - step: the direction to one of the adjacent samples.
//   - keep: receives each area. Its size and position can be larger than those of the block.
func (t *tree) keepSamples(column, row, plane int, step side, keep func(x, y, width, height int)) {
	const far = mostBlock
	s := t.slices[t.picture.owners[row*t.columns+column]]
	var closed [4]bool
	isOpen := true
	for i := range closed {
		closed[i] = t.isClosed(s, column, row, i)
		isOpen = isOpen && !closed[i]
	}
	// A boundary in the block changes two rows or columns.
	x, y := column<<t.blockBits, row<<t.blockBits
	for _, v := range s.picture.columns {
		if v > x && v < x+t.blockSize && step.x != 0 {
			keep((v-x)>>t.shiftX[plane]-1, 0, 2, far)
		}
	}
	for _, v := range s.picture.rows {
		if v > y && v < y+t.blockSize && step.y != 0 {
			keep(0, (v-y)>>t.shiftY[plane]-1, far, 2)
		}
	}
	if isOpen && t.pps.LoopFilterAcrossSlicesEnabledFlag {
		return
	}
	isUsable := func(to side) bool {
		return !(to.x < 0 && closed[sideLeft] || to.x > 0 && closed[sideRight] || to.y < 0 && closed[sideTop] || to.y > 0 && closed[sideBottom]) &&
			t.canCross(column, row, to)
	}
	width, height := min(t.blockSize, t.width-x)>>t.shiftX[plane], min(t.blockSize, t.height-y)>>t.shiftY[plane]
	for _, d := range [2]side{step, {-step.x, -step.y}} {
		// These are the samples whose adjacent sample is after one side, and the sample at the corner.
		edgeX, edgeY := boolean(d.x > 0)*(width-1), boolean(d.y > 0)*(height-1)
		if d.x != 0 && !isUsable(side{d.x, 0}) {
			keep(edgeX, boolean(d.y < 0), 1, height-boolean(d.y != 0))
		}
		if d.y != 0 && !isUsable(side{0, d.y}) {
			keep(boolean(d.x < 0), edgeY, width-boolean(d.x != 0), 1)
		}
		if d.x != 0 && d.y != 0 && !isUsable(d) {
			keep(edgeX, edgeY, 1, 1)
		}
	}
}

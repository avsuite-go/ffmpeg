// Deblocking filter of VVC
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/filter.c and libavcodec/vvc/filter_template.c in FFmpeg 9.1.

package vvc

import "slices"

// These are the smallest distances between two edges that the deblocking filter changes, in samples of the plane.
const (
	lumaGrid   = 4
	chromaGrid = 8
)

// edgeUnit has the parameters of the deblocking filter for the edge at the start of a unit of 4x4 samples.
type edgeUnit struct {
	strengths [3]uint8 // For each plane. The filter does not change an edge with the strength 0.
	before    uint8    // The largest number of luma samples that the filter changes on the first side of the edge.
	after     uint8    // The same for the second side.
}

// deblockThresholds and deblockLimits have the parameters of the filter for each quantizer. They are for a depth of 8 bits and of
// 10 bits.
var (
	deblockThresholds = [64]uint8{
		16: 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 20, 22, 24, 26, 28, 30, 32, 34, 36, 38, 40, 42, 44, 46, 48, 50, 52, 54, 56,
		58, 60, 62, 64, 66, 68, 70, 72, 74, 76, 78, 80, 82, 84, 86, 88,
	}
	deblockLimits = [66]uint16{
		18: 3, 4, 4, 4, 4, 5, 5, 5, 5, 7, 7, 8, 9, 10, 10, 11, 13, 14, 15, 17, 19, 21, 24, 25, 29, 33, 36, 41, 45, 51, 57, 64, 71, 80,
		89, 100, 112, 125, 141, 157, 177, 198, 222, 250, 280, 314, 352, 395,
	}
)

// findEdges finds the edges of the current coding block that the deblocking filter changes.
func (t *tree) findEdges() {
	if t.slice.DeblockingFilterDisabledFlag {
		return
	}
	for i := range t.transforms {
		u := &t.transforms[i]
		for j := range u.blocks[:u.count] {
			b := &u.blocks[j]
			for direction := range t.edges {
				switch isVertical := direction == 0; b.plane {
				case planeY:
					t.findLumaEdge(u, isVertical)
				case planeCb:
					r := rectangle{b.x, b.y, b.width << t.shiftX[planeCb], b.height << t.shiftY[planeCb]}
					t.findChromaEdge(u, &r, isVertical)
				}
			}
		}
	}
}

// isEdge tells if the filter can change the edge at the start of a block.
//
// Parameters:
//   - x, y: the position of the block.
//   - grid: the smallest distance between two edges in luma samples.
//   - isVertical: true for the left edge, false for the upper edge.
func (t *tree) isEdge(x, y, grid int, isVertical bool) bool {
	position, starts, at, step := y, t.tileTop, t.row, t.columns
	if isVertical {
		position, starts, at, step = x, t.tileLeft, t.column, 1
	}
	if position == 0 || position&(grid-1) != 0 {
		return false
	}
	if position&(t.blockSize-1) != 0 {
		return true
	}
	address := t.row*t.columns + t.column
	owner, other := t.picture.owners[address], t.picture.owners[address-step]
	if owner != other && !t.pps.LoopFilterAcrossSlicesEnabledFlag || starts[at] == at && !t.pps.LoopFilterAcrossTilesEnabledFlag {
		return false
	}
	if len(t.Subpics) == 0 {
		return true
	}
	p := &t.Subpics[t.slice.subpicture]
	start := p.CTUTopLeftY
	if isVertical {
		start = p.CTUTopLeftX
	}
	return start != at || p.LoopFilterAcrossSubpicEnabledFlag && t.Subpics[t.slices[other].subpicture].LoopFilterAcrossSubpicEnabledFlag
}

// isBoundary tells if there is a virtual boundary at a position.
//
// Parameters:
//   - position: the position.
//   - isVertical: true for a column, false for a row.
func (h *header) isBoundary(position int, isVertical bool) bool {
	if isVertical {
		return slices.Contains(h.columns, position)
	}
	return slices.Contains(h.rows, position)
}

// findLumaEdge finds the parameters for the first edge of a transform block of luma, and for the edges between the parts of the
// coding block that have different motion.
//
// Parameters:
//   - u: the transform block.
//   - isVertical: true for the left edge, false for the upper edge.
func (t *tree) findLumaEdge(u *transformUnit, isVertical bool) {
	b := &t.block
	table := t.edges[boolean(!isVertical)]
	// The position and the size are in the direction across the edge.
	position, start, size, blockSize, length := u.y, b.y, u.height, b.height, u.width
	if isVertical {
		position, start, size, blockSize, length = u.x, b.x, u.width, b.width, u.height
	}
	hasParts := (b.mode == modeInter || b.mode == modeSkip) && (b.isSubMerged || b.isAffine && !b.isMerged) && blockSize > 8
	at := u.y>>unitBits*t.unitColumns + u.x>>unitBits
	along, across := 1, t.unitColumns
	if isVertical {
		along, across = across, along
	}
	if t.isEdge(u.x, u.y, lumaGrid, isVertical) {
		isBoundary := t.slice.picture.isBoundary(position, isVertical)
		offset := position - start
		cellX, cellY := u.x-boolean(isVertical), u.y-boolean(!isVertical)
		for i := 0; i < length; i += 4 {
			x, y := cellX, cellY
			if isVertical {
				y += i
			} else {
				x += i
			}
			e := &table[at+i>>unitBits*along]
			e.strengths[planeY] = 0
			if !isBoundary {
				e.strengths[planeY] = t.edgeStrength(u, planeY, x, y, at+i>>unitBits*along, offset == 0 || offset%8 == 0 && hasParts)
			}
			other := &t.units[at-across+i>>unitBits*along]
			otherSize := int(other.heights[0])
			if isVertical {
				otherSize = int(other.widths[0])
			}
			e.before, e.after = 1, 1
			if otherSize > 4 && size > 4 {
				e.before, e.after = 3, 3
				if otherSize >= 32 {
					e.before = 7
				}
				if size >= 32 {
					e.after = 7
				}
			}
			if hasParts {
				e.after = min(e.after, 5)
			}
			if c := &t.cells[y>>t.cellBits*t.cellColumns+x>>t.cellBits]; c.isSubMerged || c.isAffine {
				e.before = min(e.before, 5)
			}
		}
	}
	if !hasParts {
		return
	}
	for i := 8 - (position-start)%8; i < size; i += 8 {
		isBoundary := t.slice.picture.isBoundary(position+i, isVertical)
		most := uint8(3)
		if i == 4 || i == size-4 {
			most = 1
		} else if i == 8 || i == size-8 {
			most = 2
		}
		for j := range length >> unitBits {
			here := at + i>>unitBits*across + j*along
			strength := uint8(0)
			if !isBoundary {
				strength = motionStrength(&t.motion[here], &t.motion[here-across], t.slice.references, t.slice.references)
			}
			table[here].strengths[planeY], table[here].before, table[here].after = strength, most, most
		}
	}
}

// findChromaEdge finds the parameters for the first edge of the transform blocks of chroma.
//
// Parameters:
//   - u: the transform blocks.
//   - r: their area in luma samples.
//   - isVertical: true for the left edge, false for the upper edge.
func (t *tree) findChromaEdge(u *transformUnit, r *rectangle, isVertical bool) {
	shift := t.shiftY[planeCb]
	if isVertical {
		shift = t.shiftX[planeCb]
	}
	if !t.isEdge(r.x, r.y, chromaGrid<<shift, isVertical) {
		return
	}
	table := t.edges[boolean(!isVertical)]
	position, length, along := r.y, r.width, 1
	if isVertical {
		position, length, along = r.x, r.height, t.unitColumns
	}
	isBoundary := t.slice.picture.isBoundary(position, isVertical)
	at := r.y>>unitBits*t.unitColumns + r.x>>unitBits
	for i := 0; i < length; i += 4 {
		x, y := r.x-boolean(isVertical), r.y-boolean(!isVertical)
		if isVertical {
			y += i
		} else {
			x += i
		}
		here := at + i>>unitBits*along
		for plane := planeCb; plane <= planeCr; plane++ {
			strength := uint8(0)
			if !isBoundary {
				strength = t.edgeStrength(u, plane, x, y, here, true)
			}
			table[here].strengths[plane] = strength
		}
	}
}

// edgeStrength returns the strength of the filter for four luma samples of an edge.
//
// Parameters:
//   - u: the transform blocks after the edge.
//   - plane: the plane.
//   - x, y: the position of the adjacent block before the edge.
//   - at: the number of the unit after the edge.
//   - usesMotion: true if different motion is a reason to filter the edge.
func (t *tree) edgeStrength(u *transformUnit, plane, x, y, at int, usesMotion bool) uint8 {
	b := &t.block
	channel := boolean(plane > 0)
	otherAt := y>>unitBits*t.unitColumns + x>>unitBits
	other := &t.places[channel][y>>t.cellBits*t.cellColumns+x>>t.cellBits]
	m, otherMotion, otherUnit := &t.motion[at], &t.motion[otherAt], &t.units[otherAt]
	switch {
	case other.isDirect && b.isDirect[channel]:
		return 0
	case other.mode == modeIntra || b.mode == modeIntra || m.isCombined || otherMotion.isCombined:
		return 2
	case otherUnit.isCoded[plane] || u.isCoded[plane] || plane > 0 && (otherUnit.isJoint || u.isJoint):
		return 1
	case plane > 0 || !usesMotion:
		return 0
	case withoutSkip(other.mode) != withoutSkip(b.mode):
		return 1
	}
	owner := t.picture.owners[y>>t.blockBits*t.columns+x>>t.blockBits]
	return motionStrength(m, otherMotion, t.slice.references, t.slices[owner].references)
}

// withoutSkip returns the type of prediction of a block. It is the same for blocks with and without a residual.
//
// Parameters:
//   - mode: the mode.
func withoutSkip(mode uint8) uint8 {
	if mode == modeSkip {
		return modeInter
	}
	return mode
}

// isFar tells if the difference between two motion vectors is half a sample or more.
//
// Parameters:
//   - a, b: the vectors.
func isFar(a, b vector) bool {
	d := a.sub(b)
	return d.x >= 8 || d.x <= -8 || d.y >= 8 || d.y <= -8
}

// motionStrength returns the strength of the filter for two units with inter prediction.
//
// Parameters:
//   - a, b: the motion of the units after the edge and before it.
//   - listsA, listsB: their references.
func motionStrength(a, b *motion, listsA, listsB *referenceLists) uint8 {
	order := func(m *motion, lists *referenceLists, list int) int32 {
		return lists.lists[list][m.references[list]].order
	}
	differ := func(first, second int) bool {
		return isFar(a.vectors[0], b.vectors[first]) || isFar(a.vectors[1], b.vectors[second])
	}
	switch {
	case a.lists == listsPalette:
		return 0
	case a.lists == listsCopy:
		return uint8(boolean(isFar(a.vectors[0], b.vectors[0])))
	case a.lists == listsBoth && b.lists == listsBoth:
		a0, a1, b0, b1 := order(a, listsA, 0), order(a, listsA, 1), order(b, listsB, 0), order(b, listsB, 1)
		switch {
		case a0 == b0 && a0 == a1 && b0 == b1:
			return uint8(boolean(differ(0, 1) && differ(1, 0)))
		case a0 == b0 && a1 == b1:
			return uint8(boolean(differ(0, 1)))
		case a0 == b1 && a1 == b0:
			return uint8(boolean(differ(1, 0)))
		}
	case a.lists != listsBoth && b.lists != listsBoth:
		listA, listB := boolean(a.lists&1 == 0), boolean(b.lists&1 == 0)
		return uint8(boolean(order(a, listsA, listA) != order(b, listsB, listB) || isFar(a.vectors[listA], b.vectors[listB])))
	}
	return 1
}

// deblockRow applies the deblocking filter to a row of coding tree blocks.
//
// Parameters:
//   - t: the tree of the picture.
//   - row: the row.
func (p *samplePainter[P]) deblockRow(t *tree, row int) {
	for _, isVertical := range [2]bool{true, false} {
		for column := range t.columns {
			s := t.slices[t.picture.owners[row*t.columns+column]]
			if s.DeblockingFilterDisabledFlag {
				continue
			}
			r := rectangle{column << t.blockBits, row << t.blockBits, 0, 0}
			r.width, r.height = min(t.blockSize, t.width-r.x), min(t.blockSize, t.height-r.y)
			for plane := range t.planes {
				p.deblockBlock(t, s, &r, plane, isVertical)
			}
		}
	}
}

// deblockBlock applies the deblocking filter to the edges with one direction in a coding tree block.
//
// Parameters:
//   - t: the tree of the picture.
//   - s: the slice of the block.
//   - r: the block.
//   - plane: the plane.
//   - isVertical: the direction of the edges.
func (p *samplePainter[P]) deblockBlock(t *tree, s *slice, r *rectangle, plane int, isVertical bool) {
	to := &p.planes[plane]
	shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
	table := t.edges[boolean(!isVertical)]
	gridX, gridY := 1, 1 // In units.
	e := edgeFilter{across: to.stride, along: 1, count: 4 >> shiftX}
	if isVertical {
		e = edgeFilter{across: 1, along: to.stride, count: 4 >> shiftY}
	}
	if plane > 0 {
		if isVertical {
			gridX = chromaGrid << shiftX >> unitBits
		} else {
			gridY = chromaGrid << shiftY >> unitBits
		}
	}
	channel := boolean(plane > 0)
	for y := 0; y < r.height>>unitBits; y += gridY {
		unitY := r.y>>unitBits + y
		for x := 0; x < r.width>>unitBits; x += gridX {
			unitX := r.x>>unitBits + x
			at := unitY*t.unitColumns + unitX
			strength := int(table[at].strengths[plane])
			if strength == 0 {
				continue
			}
			lumaX, lumaY := unitX<<unitBits, unitY<<unitBits
			otherX, otherY := lumaX-boolean(isVertical), lumaY-boolean(!isVertical)
			otherAt := otherY>>unitBits*t.unitColumns + otherX>>unitBits
			origin := lumaY>>shiftY*to.stride + lumaX>>shiftX
			e.isTreeEdge = !isVertical && y == 0
			quantizer := 0
			if plane == planeY {
				quantizer = (t.quantizerAt(lumaX, lumaY) + t.quantizerAt(otherX, otherY) + 1) >> 1
				if t.LADFEnabledFlag {
					quantizer += t.brightnessOffset(cornerMean(to.pix, origin, e.across, e.along))
				}
				e.before, e.after = int(table[at].before), int(table[at].after)
			} else {
				a, b := &t.units[at], &t.units[otherAt]
				quantizer = (int(a.quantizers[plane-1]) + int(b.quantizers[plane-1]) - 2*t.depthOffset + 1) >> 1
				sizeA, sizeB := a.heights[1], b.heights[1]
				if isVertical {
					sizeA, sizeB = a.widths[1], b.widths[1]
				}
				if e.before, e.after = 3, 3; sizeA < 8 || sizeB < 8 {
					if strength != 2 {
						continue
					}
					e.before, e.after = 1, 1
				} else if e.isTreeEdge {
					e.before = 1
				}
			}
			limit := int32(deblockLimits[min(max(quantizer+2*(strength-1)+s.threshold[plane]&^1, 0), mostQuantizer+2)])
			if t.depth < 10 {
				e.limit = (limit + 1<<uint(9-t.depth)) >> uint(10-t.depth)
			} else {
				e.limit = limit << uint(t.depth-10)
			}
			if e.limit == 0 {
				continue
			}
			e.threshold = int32(deblockThresholds[min(max(quantizer+s.strength[plane], 0), mostQuantizer)]) << uint(t.depth-8)
			if t.PaletteEnabledFlag {
				e.keepsBefore = t.places[channel][otherY>>t.cellBits*t.cellColumns+otherX>>t.cellBits].mode == modePalette
				e.keepsAfter = t.places[channel][lumaY>>t.cellBits*t.cellColumns+lumaX>>t.cellBits].mode == modePalette
			}
			if plane == planeY {
				deblockLuma(to.pix, origin, &e, p.most)
			} else {
				deblockChroma(to.pix, origin, &e, p.most)
			}
		}
	}
}

// quantizerAt returns the quantizer of luma at a position.
//
// Parameters:
//   - x, y: the position.
func (t *tree) quantizerAt(x, y int) int {
	return int(t.cells[y>>t.cellBits*t.cellColumns+x>>t.cellBits].quantizer)
}

// brightnessOffset returns the change of the quantizer for the brightness of an edge.
//
// Parameters:
//   - level: the brightness.
func (s *sequence) brightnessOffset(level int) int {
	offset := s.LADFLowestIntervalQPOffset
	for i, start := range s.brightness[1:] {
		if level <= start {
			break
		}
		offset = s.LADFIntervals[i].QPOffset
	}
	return offset
}

// cornerMean returns the brightness of four samples of an edge: those of the first and of the last line.
//
// Parameters:
//   - pix: the samples.
//   - at: the first sample after the edge.
//   - across, along: the distance between two samples in the two directions.
func cornerMean[P sample](pix []P, at, across, along int) int {
	last := at + 3*along
	return (int(pix[at-across]) + int(pix[last-across]) + int(pix[at]) + int(pix[last])) >> 2
}

// edgeFilter has the parameters for a part of an edge.
type edgeFilter struct {
	across, along           int   // The distance between two samples in the two directions.
	count                   int   // The number of lines.
	limit, threshold        int32 // The names in the specification are tC and beta.
	before, after           int   // The largest number of samples that change on each side.
	keepsBefore, keepsAfter bool  // The samples on this side do not change.
	isTreeEdge              bool  // This is the upper edge of a coding tree block.
}

// line gives access to the samples of a line across an edge. The number of the first sample after the edge is 0.
type line[P sample] struct {
	pix        []P
	at, across int
}

// get returns a sample.
//
// Parameters:
//   - i: the number of the sample. It is negative before the edge.
func (l *line[P]) get(i int) int32 { return int32(l.pix[l.at+i*l.across]) }

// change changes a sample, but not more than a limit.
//
// Parameters:
//   - i: the number of the sample.
//   - v: the new value.
//   - limit: the largest change.
func (l *line[P]) change(i int, v, limit int32) {
	old := l.get(i)
	l.pix[l.at+i*l.across] = P(min(max(v, old-limit), old+limit))
}

// bend returns how much three samples are different from a straight line.
//
// Parameters:
//   - i, step: the number of the first sample, and the distance to the next one.
func (l *line[P]) bend(i, step int) int32 { return abs(l.get(i) - 2*l.get(i+step) + l.get(i+2*step)) }

// isFlat tells if the samples near the edge have almost the same values.
//
// Parameters:
//   - first, last: the numbers of the last samples that the filter reads.
//   - threshold, limit: the largest differences on the sides, and at the edge.
func (l *line[P]) isFlat(first, last int, threshold, limit int32) bool {
	return abs(l.get(first)-l.get(-1))+abs(l.get(0)-l.get(last)) < threshold && abs(l.get(-1)-l.get(0)) < limit
}

// deblockLuma filters four lines of an edge between two blocks of luma.
//
// Parameters:
//   - pix: the samples.
//   - at: the first sample after the edge.
//   - e: the parameters.
//   - most: the largest value of a sample.
func deblockLuma[P sample](pix []P, at int, e *edgeFilter, most int32) {
	ends := [2]line[P]{{pix, at, e.across}, {pix, at + 3*e.along, e.across}}
	var before, after [2]int32
	for i := range ends {
		before[i], after[i] = ends[i].bend(-1, -1), ends[i].bend(0, 1)
	}
	limit := (5*e.limit + 1) >> 1
	if isLargeBefore, isLargeAfter := e.before > 3 && !e.isTreeEdge, e.after > 3; isLargeBefore || isLargeAfter {
		countBefore, countAfter := 3, 3
		if isLargeBefore {
			countBefore = e.before
		}
		if isLargeAfter {
			countAfter = e.after
		}
		total, isSmooth := int32(0), true
		for i := range ends {
			l := &ends[i]
			bends := longBend(l, -1, -1, before[i], isLargeBefore) + longBend(l, 0, 1, after[i], isLargeAfter)
			total += bends
			isSmooth = isSmooth && 2*bends < e.threshold>>4 && abs(l.get(-1)-l.get(0)) < limit &&
				slope(l, -1, -1, countBefore, isLargeBefore)+slope(l, 0, 1, countAfter, isLargeAfter) < e.threshold*3>>5
		}
		if total < e.threshold && isSmooth {
			for i := range 4 {
				smoothFar(line[P]{pix, at + i*e.along, e.across}, countBefore, countAfter, e)
			}
			return
		}
	}
	first, last := before[0]+after[0], before[1]+after[1]
	if first+last >= e.threshold {
		return
	}
	if e.before > 2 && e.after > 2 && 2*first < e.threshold>>2 && 2*last < e.threshold>>2 &&
		ends[0].isFlat(-4, 3, e.threshold>>3, limit) && ends[1].isFlat(-4, 3, e.threshold>>3, limit) {
		for i := range 4 {
			smoothNear(line[P]{pix, at + i*e.along, e.across}, e)
		}
		return
	}
	hasTwo := e.before > 1 && e.after > 1
	side := (e.threshold + e.threshold>>1) >> 3
	changesBefore, changesAfter := hasTwo && before[0]+before[1] < side, hasTwo && after[0]+after[1] < side
	for i := range 4 {
		adjustLine(line[P]{pix, at + i*e.along, e.across}, e, changesBefore, changesAfter, most)
	}
}

// longBend returns the mean difference from a straight line for the first six samples of a side.
//
// Parameters:
//   - l: the line.
//   - start, step: the first sample of the side, and the distance to the next one.
//   - near: the difference for the first three samples.
//   - isLarge: false to use only this difference.
func longBend[P sample](l *line[P], start, step int, near int32, isLarge bool) int32 {
	if !isLarge {
		return near
	}
	return (near + l.bend(start+3*step, step) + 1) >> 1
}

// slope returns the change of the samples on a side.
//
// Parameters:
//   - l: the line.
//   - start, step: the first sample of the side, and the distance to the next one.
//   - count: the number of samples that the filter can change.
//   - isLarge: true if the filter can change more than three samples.
func slope[P sample](l *line[P], start, step, count int, isLarge bool) int32 {
	get := func(i int) int32 { return l.get(start + i*step) }
	v := abs(get(3) - get(0))
	if count == 7 {
		v += abs(get(4) - get(5) - get(6) + get(7))
	}
	if isLarge {
		v = (v + abs(get(3)-get(count)) + 1) >> 1
	}
	return v
}

// farWeights has the weight of the mean value for each sample in 1/64, and farLimits has the largest change of each sample in half
// of the limit. The index of the lists is (count-3)/2, for the number of samples that change on the side.
var (
	farWeights = [3][7]int32{{53, 32, 11}, {58, 45, 32, 19, 6}, {59, 50, 41, 32, 23, 14, 5}}
	farLimits  = [3][7]int32{{6, 4, 2}, {6, 5, 4, 3, 2}, {6, 5, 4, 3, 2, 1, 1}}
)

// smoothFar filters a line at the edge of a large block. The result is a straight line between the ends and the mean value.
//
// Parameters:
//   - l: the line.
//   - before, after: the number of samples that change on each side.
//   - e: the parameters.
func smoothFar[P sample](l line[P], before, after int, e *edgeFilter) {
	sum := func(first, last int) (v int32) {
		for i := first; i <= last; i++ {
			v += l.get(i)
		}
		return v
	}
	var mean int32
	switch {
	case before == 5 && after == 5:
		mean = (sum(-5, 4) + sum(-3, 2) + 8) >> 4
	case before == after:
		mean = (sum(-7, 6) + sum(-1, 0) + 8) >> 4
	case before+after == 12:
		mean = (sum(-6, 5) + sum(-2, 1) + 8) >> 4
	case before+after == 8:
		mean = (sum(-4, 3) + 4) >> 3
	case after == 7:
		mean = (2*(sum(-3, -1)+l.get(0)) + sum(-2, -1) + sum(1, 6) + 8) >> 4
	default:
		mean = (sum(-7, -2) + 2*sum(-1, 2) + sum(0, 1) + 8) >> 4
	}
	side := func(start, step, count int) {
		end := (l.get(start+count*step) + l.get(start+(count-1)*step) + 1) >> 1
		weights, limits := &farWeights[(count-3)/2], &farLimits[(count-3)/2]
		for i := range count {
			l.change(start+i*step, (mean*weights[i]+end*(64-weights[i])+32)>>6, e.limit*limits[i]>>1)
		}
	}
	if !e.keepsBefore {
		side(-1, -1, before)
	}
	if !e.keepsAfter {
		side(0, 1, after)
	}
}

// smoothNear filters a line at an edge between two flat blocks. Three samples change on each side.
//
// Parameters:
//   - l: the line.
//   - e: the parameters.
func smoothNear[P sample](l line[P], e *edgeFilter) {
	p3, p2, p1, p0 := l.get(-4), l.get(-3), l.get(-2), l.get(-1)
	q0, q1, q2, q3 := l.get(0), l.get(1), l.get(2), l.get(3)
	if !e.keepsBefore {
		l.change(-1, (p2+2*p1+2*p0+2*q0+q1+4)>>3, 3*e.limit)
		l.change(-2, (p2+p1+p0+q0+2)>>2, 2*e.limit)
		l.change(-3, (2*p3+3*p2+p1+p0+q0+4)>>3, e.limit)
	}
	if !e.keepsAfter {
		l.change(0, (p1+2*p0+2*q0+2*q1+q2+4)>>3, 3*e.limit)
		l.change(1, (p0+q0+q1+q2+2)>>2, 2*e.limit)
		l.change(2, (2*q3+3*q2+q1+q0+p0+4)>>3, e.limit)
	}
}

// adjustLine filters a line at an edge between two blocks that are not flat.
//
// Parameters:
//   - l: the line.
//   - e: the parameters.
//   - changesBefore, changesAfter: true to change a second sample on the side.
//   - most: the largest value of a sample.
func adjustLine[P sample](l line[P], e *edgeFilter, changesBefore, changesAfter bool, most int32) {
	p2, p1, p0, q0, q1, q2 := l.get(-3), l.get(-2), l.get(-1), l.get(0), l.get(1), l.get(2)
	change := (9*(q0-p0) - 3*(q1-p1) + 8) >> 4
	if abs(change) >= 10*e.limit {
		return
	}
	change = min(max(change, -e.limit), e.limit)
	half := e.limit >> 1
	put := func(i int, v int32) { l.pix[l.at+i*l.across] = limit[P](v, most) }
	if !e.keepsBefore {
		put(-1, p0+change)
		if changesBefore {
			put(-2, p1+min(max(((p2+p0+1)>>1-p1+change)>>1, -half), half))
		}
	}
	if !e.keepsAfter {
		put(0, q0-change)
		if changesAfter {
			put(1, q1+min(max(((q2+q0+1)>>1-q1-change)>>1, -half), half))
		}
	}
}

// deblockChroma filters the lines of an edge between two blocks of chroma.
//
// Parameters:
//   - pix: the samples.
//   - at: the first sample after the edge.
//   - e: the parameters.
//   - most: the largest value of a sample.
func deblockChroma[P sample](pix []P, at int, e *edgeFilter, most int32) {
	isLong := e.after == 3
	if isLong {
		// Above a coding tree block, the filter reads only two lines.
		first, last := -4, [2]line[P]{{pix, at, e.across}, {pix, at + (e.count-1)*e.along, e.across}}
		if e.before == 1 {
			first = -2
		}
		var bends [2]int32
		for i := range last {
			l := &last[i]
			if bends[i] = l.bend(0, 1); e.before == 1 {
				bends[i] += abs(l.get(-1) - l.get(-2))
			} else {
				bends[i] += l.bend(-1, -1)
			}
		}
		isLong = bends[0]+bends[1] < e.threshold
		for i := range last {
			isLong = isLong && 2*bends[i] < e.threshold>>2 && last[i].isFlat(first, 3, e.threshold>>3, (5*e.limit+1)>>1)
		}
	}
	for i := range e.count {
		l := line[P]{pix, at + i*e.along, e.across}
		switch {
		case !isLong:
			p0, q0 := l.get(-1), l.get(0)
			change := min(max((4*(q0-p0)+l.get(-2)-l.get(1)+4)>>3, -e.limit), e.limit)
			if !e.keepsBefore {
				l.pix[l.at-l.across] = limit[P](p0+change, most)
			}
			if !e.keepsAfter {
				l.pix[l.at] = limit[P](q0-change, most)
			}
		case e.before == 1:
			smoothChroma(l, e, l.get(-2), l.get(-2), true)
		default:
			smoothChroma(l, e, l.get(-4), l.get(-3), false)
		}
	}
}

// smoothChroma filters a line at an edge between two flat blocks of chroma.
//
// Parameters:
//   - l: the line.
//   - e: the parameters.
//   - p3, p2: the fourth and the third sample before the edge, or their substitutes.
//   - isShort: true to change only one sample before the edge.
func smoothChroma[P sample](l line[P], e *edgeFilter, p3, p2 int32, isShort bool) {
	p1, p0, q0, q1, q2, q3 := l.get(-2), l.get(-1), l.get(0), l.get(1), l.get(2), l.get(3)
	if !e.keepsBefore {
		l.change(-1, (p3+p2+p1+2*p0+q0+q1+q2+4)>>3, e.limit)
		if !isShort {
			l.change(-2, (2*p3+p2+2*p1+p0+q0+q1+4)>>3, e.limit)
			l.change(-3, (3*p3+2*p2+p1+p0+q0+4)>>3, e.limit)
		}
	}
	if !e.keepsAfter {
		l.change(0, (p2+p1+p0+2*q0+q1+q2+q3+4)>>3, e.limit)
		l.change(1, (p1+p0+q0+2*q1+q2+2*q3+4)>>3, e.limit)
		l.change(2, (p0+q0+q1+2*q2+3*q3+4)>>3, e.limit)
	}
}

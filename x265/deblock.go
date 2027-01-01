// The filter for the edges of the blocks in the x265 encoder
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

// Ported to Go from common/deblock.cpp and common/loopfilter.cpp in x265 4.2, commit e444744c.

package x265

// These are the directions of the edges. The value is the bit of the z order that changes between the two sides.
const (
	edgeVertical = iota
	edgeHorizontal
)

// intraEdgeOffset is the increase of the quantizer for the edges of blocks with a prediction from the same picture.
const intraEdgeOffset = 2

// edgeThresholds has the largest correction of a pixel for each quantizer.
var edgeThresholds = [54]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 2,
	2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 5, 5, 6, 6, 7, 8, 9, 10, 11, 13, 14, 16, 18, 20, 22, 24,
}

// activityThresholds has the largest activity near an edge that the filter changes, for each quantizer.
var activityThresholds = [52]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17,
	18, 20, 22, 24, 26, 28, 30, 32, 34, 36, 38, 40, 42, 44, 46, 48, 50, 52, 54, 56, 58, 60, 62, 64,
}

// shapeEdges has the position of the edge in a coding unit for each shape, in quarters. The indexes are the shape and
// the direction. For 0, there is no edge.
var shapeEdges = [8][2]int{
	size2NxN: {0, 2}, sizeNx2N: {2, 0}, sizeNxN: {2, 2}, size2NxnU: {0, 1}, size2NxnD: {0, 3}, sizenLx2N: {1, 0}, sizenRx2N: {3, 0},
}

// edgeMap has the strength of the filter for the edge before each unit of a coding tree unit, in the z order.
type edgeMap [maxPartitions]uint8

// unitAt returns the position of a unit in the z order.
//
// Parameters:
//   - part: The position of the first unit of a block.
//   - dir: The direction of the edges.
//   - across, along: The distance from the first unit, across the edge and along the edge.
func unitAt(part, dir, across, along int) int {
	if dir == edgeHorizontal {
		across, along = along, across
	}
	return int(rasterToZscan[int(zscanToRaster[part])+along<<log2RasterSize+across])
}

// mark sets the strength of one edge.
//
// Parameters:
//   - part, dir, across: Refer to unitAt.
//   - value: The strength.
//   - n: The number of units along the edge.
func (e *edgeMap) mark(part, dir, across int, value uint8, n int) {
	for i := range n {
		e[unitAt(part, dir, across, i)] = value
	}
}

// markTransforms sets the strength for the edges of the transforms.
//
// Parameters:
//   - c: The coding tree unit.
//   - part, depth: The position and the depth of the transform.
//   - dir: The direction of the edges.
func (e *edgeMap) markTransforms(c *cuData, part, depth, dir int) {
	log2Size := int(c.log2Size[part]) - depth
	if int(c.tuDepth[part]) > depth {
		for i := range 4 {
			e.markTransforms(c, part+i<<(2*(log2Size-log2UnitSize-1)), depth+1, dir)
		}
		return
	}
	e.mark(part, dir, 0, 2, 1<<(log2Size-log2UnitSize))
}

// markCU finds the strength for the edges of a coding unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - list: The positions of the coding units.
//   - g: The position of the coding unit.
//   - dir: The direction of the edges.
func (e *edgeMap) markCU(c *cuData, list *geometryList, g *geometry, dir int) {
	part := g.part
	if c.predMode[part] == modeNone {
		return
	}
	if int(c.depth[part]) > g.depth {
		for i := range 4 {
			if child := list.part(g, i); child.flags&geometryPresent != 0 {
				e.markCU(c, list, child, dir)
			}
		}
		return
	}
	units := 1 << (g.log2Size - log2UnitSize)
	if at := shapeEdges[c.shape[part]][dir] * units >> 2; at != 0 {
		e.mark(part, dir, at, 1, units)
	}
	e.markTransforms(c, part, 0, dir)
	first := uint8(0)
	if near, _ := c.across(part, dir); near != nil {
		first = 2
	}
	e.mark(part, dir, 0, first, units)
	for i := part; i < part+g.partitions; i++ {
		// The edges are at multiples of 8 pixels.
		if i&(1<<dir) == 0 && e[i] != 0 {
			e[i] = c.edgeStrength(i, dir, e[i] > 1)
		}
	}
}

// across returns the unit at the other side of the edge before a unit.
//
// Parameters:
//   - part: The position of the unit.
//   - dir: The direction of the edge.
func (c *cuData) across(part, dir int) (*cuData, int) {
	if dir == edgeVertical {
		return c.leftOf(part)
	}
	return c.aboveOf(part)
}

// motionOf returns the references and the vectors of a unit.
//
// Parameters:
//   - part: The position of the unit.
func (c *cuData) motionOf(part int) (references [2]*frameData, mv [2]vector) {
	for list := range 1 + toInt(c.slice.isB()) {
		if i := c.ref[list][part]; i >= 0 {
			references[list], mv[list] = c.slice.references[list][i], c.mv[list][part]
		}
	}
	return references, mv
}

// edgeStrength calculates the strength of the filter for an edge.
//
// Parameters:
//   - part: The position of the unit after the edge.
//   - dir: The direction of the edge.
//   - transform: True if the edge is an edge of a transform.
func (c *cuData) edgeStrength(part, dir int, transform bool) uint8 {
	p, partP := c.across(part, dir)
	if p.isIntra(partP) || c.isIntra(part) {
		return 2
	}
	if transform && p.hasCBF(partP, 0, int(p.tuDepth[partP]))|c.hasCBF(part, 0, int(c.tuDepth[part])) != 0 {
		return 1
	}
	refP, mvP := p.motionOf(partP)
	refQ, mvQ := c.motionOf(part)
	far := func(i, j int) bool {
		d := mvQ[i].sub(mvP[j])
		return abs(int(d.x)) >= 4 || abs(int(d.y)) >= 4
	}
	same, swapped := refP == refQ, refP[0] == refQ[1] && refP[1] == refQ[0]
	differs := true
	switch {
	case !same && !swapped:
	case refP[0] == refP[1]:
		differs = (far(0, 0) || far(1, 1)) && (far(1, 0) || far(0, 1))
	case same:
		differs = far(0, 0) || far(1, 1)
	default:
		differs = far(1, 0) || far(0, 1)
	}
	return uint8(toInt(differs))
}

// deblockCTU filters the edges of one direction in a coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - list: The positions of the coding units.
//   - recon: The decoded picture.
//   - dir: The direction of the edges.
func deblockCTU[P sample](c *cuData, list *geometryList, recon *picture[P], dir int) {
	var edges edgeMap
	edges.markCU(c, list, &list[0], dir)
	shiftAcross, shiftAlong := c.shiftX, c.shiftY
	if dir == edgeHorizontal {
		shiftAcross, shiftAlong = shiftAlong, shiftAcross
	}
	for part := range c.count {
		strength := int(edges[part])
		if part&(1<<dir) != 0 || strength == 0 {
			continue
		}
		p, partP := c.across(part, dir)
		keepP, keepQ := p.bypass[partP] != 0, c.bypass[part] != 0
		if keepP && keepQ {
			continue
		}
		x, y := c.x+int(zscanToX[part]), c.y+int(zscanToY[part])
		qp := (int(p.qp[partP]) + int(c.qp[part]) + 1) >> 1
		edge := edgeFilter{depth: c.data.params.BitDepth, qp: qp, strength: strength, keepP: keepP, keepQ: keepQ}
		filterLumaEdge(&edge, c.slice.pps, &recon.planes[0], recon.at(0, x, y), dir)
		across, along := x, y
		if dir == edgeHorizontal {
			across, along = y, x
		}
		// The edges in the color planes are at multiples of 8 pixels of these planes.
		if strength > 1 && c.format != chroma400 && across>>shiftAcross&7 == 0 && along>>shiftAlong&3 == 0 {
			for i := 1; i < 3; i++ {
				filterChromaEdge(&edge, c.slice.pps, i, c.format, &recon.planes[i], recon.at(i, x, y), dir)
			}
		}
	}
}

// edgeFilter has the data for one part of an edge with a length of 4 pixels. P is the side before the edge, and Q is
// the side after the edge.
type edgeFilter struct {
	depth, qp, strength int
	keepP, keepQ        bool // True if the filter must not change the pixels at this side.
}

// steps returns the distance across the edge and along the edge between two pixels.
//
// Parameters:
//   - dir: The direction of the edge.
//   - stride: The distance between two rows.
func steps(dir, stride int) (across, along int) {
	if dir == edgeVertical {
		return 1, stride
	}
	return stride, 1
}

// filterLumaEdge filters the plane of the brightness.
//
// Parameters:
//   - e: The data of the edge.
//   - pps: The parameters of the picture.
//   - to: The plane.
//   - at: The position of the first pixel after the edge.
//   - dir: The direction of the edge.
func filterLumaEdge[P sample](e *edgeFilter, pps *pictureParameterSet, to *plane[P], at, dir int) {
	d, step := steps(dir, to.stride)
	pix, shift := to.pix, e.depth-8
	beta := int32(activityThresholds[clip3(0, qpMaxSpec, e.qp+pps.betaOffset*2)]) << shift
	// bend measures the activity at one side of the edge.
	bend := func(at, d int) int32 { return abs(int32(pix[at]) - 2*int32(pix[at+d]) + int32(pix[at+2*d])) }
	last := at + 3*step
	p0, q0, p3, q3 := bend(at-d, -d), bend(at, d), bend(last-d, -d), bend(last, d)
	if p0+q0+p3+q3 >= beta {
		return
	}
	tc := int32(edgeThresholds[clip3(0, qpMaxSpec+intraEdgeOffset, e.qp+intraEdgeOffset*(e.strength-1)+pps.tcOffset*2)]) << shift
	// isSmooth returns true if the two sides have almost no change and the step at the edge is small.
	isSmooth := func(at int) bool {
		near, before := int32(pix[at]), int32(pix[at-d])
		change := abs(int32(pix[at-4*d])-before) + abs(int32(pix[at+3*d])-near)
		return change < beta>>3 && abs(before-near) < (tc*5+1)>>1
	}
	tcP, tcQ := tc, tc
	if e.keepP {
		tcP = 0
	}
	if e.keepQ {
		tcQ = 0
	}
	if 2*(p0+q0) < beta>>2 && 2*(p3+q3) < beta>>2 && isSmooth(at) && isSmooth(last) {
		filterStrong(pix, at, d, step, 2*tcP, 2*tcQ)
		return
	}
	side := (beta + beta>>1) >> 3
	filterWeak(pix, at, d, step, tc, int32(1)<<e.depth-1, [2]bool{!e.keepP, !e.keepQ}, [2]bool{p0+p3 < side, q0+q3 < side})
}

// filterStrong changes three pixels at each side of an edge.
//
// Parameters:
//   - pix, at: The plane and the position of the first pixel after the edge.
//   - d, step: The distance between two pixels across the edge and along the edge.
//   - tcP, tcQ: The largest change at each side.
func filterStrong[P sample](pix []P, at, d, step int, tcP, tcQ int32) {
	for range 4 {
		m0, m1, m2, m3 := int32(pix[at-4*d]), int32(pix[at-3*d]), int32(pix[at-2*d]), int32(pix[at-d])
		m4, m5, m6, m7 := int32(pix[at]), int32(pix[at+d]), int32(pix[at+2*d]), int32(pix[at+3*d])
		pix[at-3*d] = P(m1 + clip3(-tcP, tcP, (2*m0+3*m1+m2+m3+m4+4)>>3-m1))
		pix[at-2*d] = P(m2 + clip3(-tcP, tcP, (m1+m2+m3+m4+2)>>2-m2))
		pix[at-d] = P(m3 + clip3(-tcP, tcP, (m1+2*m2+2*m3+2*m4+m5+4)>>3-m3))
		pix[at] = P(m4 + clip3(-tcQ, tcQ, (m2+2*m3+2*m4+2*m5+m6+4)>>3-m4))
		pix[at+d] = P(m5 + clip3(-tcQ, tcQ, (m3+m4+m5+m6+2)>>2-m5))
		pix[at+2*d] = P(m6 + clip3(-tcQ, tcQ, (m3+m4+m5+3*m6+2*m7+4)>>3-m6))
		at += step
	}
}

// filterWeak changes one or two pixels at each side of an edge.
//
// Parameters:
//   - pix, at, d, step: Refer to filterStrong.
//   - tc: The largest change.
//   - limit: The largest value of a pixel.
//   - change: True for each side that the filter can change.
//   - second: True for each side where the filter also changes the second pixel.
func filterWeak[P sample](pix []P, at, d, step int, tc, limit int32, change, second [2]bool) {
	for range 4 {
		m1, m2, m3 := int32(pix[at-3*d]), int32(pix[at-2*d]), int32(pix[at-d])
		m4, m5, m6 := int32(pix[at]), int32(pix[at+d]), int32(pix[at+2*d])
		if delta := (9*(m4-m3) - 3*(m5-m2) + 8) >> 4; abs(delta) < tc*10 {
			delta, half := clip3(-tc, tc, delta), tc>>1
			if change[0] {
				pix[at-d] = P(clip3(0, limit, m3+delta))
				if second[0] {
					pix[at-2*d] = P(clip3(0, limit, m2+clip3(-half, half, ((m1+m3+1)>>1-m2+delta)>>1)))
				}
			}
			if change[1] {
				pix[at] = P(clip3(0, limit, m4-delta))
				if second[1] {
					pix[at+d] = P(clip3(0, limit, m5+clip3(-half, half, ((m6+m4+1)>>1-m5-delta)>>1)))
				}
			}
		}
		at += step
	}
}

// filterChromaEdge filters a color plane.
//
// Parameters:
//   - e, pps, to, at, dir: Refer to filterLumaEdge.
//   - i: The number of the plane.
//   - format: The format of the color planes.
func filterChromaEdge[P sample](e *edgeFilter, pps *pictureParameterSet, i, format int, to *plane[P], at, dir int) {
	qp := e.qp + pps.chromaOffset[i-1]
	if qp >= 30 {
		if format == chroma420 {
			qp = int(chromaScale[qp])
		} else {
			qp = min(qp, qpMaxSpec)
		}
	}
	tc := int32(edgeThresholds[clip3(0, qpMaxSpec+intraEdgeOffset, qp+intraEdgeOffset+pps.tcOffset*2)]) << (e.depth - 8)
	d, step := steps(dir, to.stride)
	pix, limit := to.pix, int32(1)<<e.depth-1
	for range 4 {
		m2, m3, m4, m5 := int32(pix[at-2*d]), int32(pix[at-d]), int32(pix[at]), int32(pix[at+d])
		delta := clip3(-tc, tc, ((m4-m3)*4+m2-m5+4)>>3)
		if !e.keepP {
			pix[at-d] = P(clip3(0, limit, m3+delta))
		}
		if !e.keepQ {
			pix[at] = P(clip3(0, limit, m4-delta))
		}
		at += step
	}
}

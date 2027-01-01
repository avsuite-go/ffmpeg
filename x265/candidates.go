// The predictions of the motion vectors in the x265 encoder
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

// Ported to Go from common/cudata.cpp in x265 4.2, commit e444744c.

package x265

// motionField is a vector and the index of its reference, or -1.
type motionField struct {
	mv  vector
	ref int
}

// mergeList has the candidates that a prediction unit can copy.
type mergeList struct {
	fields [5][2]motionField
	dirs   [5]uint8
	count  int
}

// These are the positions of the adjacent units for the prediction of a vector.
const (
	nearLeft = iota
	nearAbove
	nearAboveRight
	nearBelowLeft
	nearAboveLeft
	nearCollocated
)

// neighbor is the motion of an adjacent unit.
type neighbor struct {
	mv        [2]vector
	address   [2]int // The coding tree unit in the collocated picture.
	ref       [2]int // For the collocated picture, bit 4 is the list of the reference.
	available bool
}

// These tables have the corners of the prediction units for each shape. A value is a distance in the z order, in parts
// of 1/16 of the coding unit.
var (
	cornerAboveRight = [8][4]int{{}, {0, 8}, {-4, 0}, {-4, 0, 4, 8}, {0, 2}, {0, 10}, {-5, 0}, {-1, 0}}
	cornerBelowLeft  = [8][4]int{{8}, {0, 8}, {8, 12}, {0, 4, 8, 12}, {-2, 8}, {6, 8}, {8, 9}, {8, 13}}
	cornerBelowRight = [8][4]int{{8}, {0, 8}, {4, 8}, {-4, 0, 4, 8}, {-2, 8}, {6, 8}, {3, 8}, {7, 8}}
)

// corners returns the positions of three corners of a prediction unit in the coding tree unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
func (c *cuData) corners(pu int) (aboveLeft, aboveRight, belowLeft int) {
	shape, raster := c.shape[0], int(zscanToRaster[c.part])
	width := 1 << (c.log2Size[0] - log2UnitSize)
	aboveLeft = c.part + partOffsets[shape][pu]*c.count/16
	aboveRight = int(rasterToZscan[raster+width-1]) + cornerAboveRight[shape][pu]*c.count/16
	belowLeft = int(rasterToZscan[raster+(width>>1-1)<<log2RasterSize]) + cornerBelowLeft[shape][pu]*c.count/16
	return aboveLeft, aboveRight, belowLeft
}

// belowRight returns the position of the corner below and at the right side of a prediction unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
func (c *cuData) belowRight(pu int) int {
	width := 1 << (c.log2Size[0] - log2UnitSize)
	raster := int(zscanToRaster[c.part]) + (width>>1-1)<<log2RasterSize + width - 1
	return int(rasterToZscan[raster]) + cornerBelowRight[c.shape[0]][pu]*c.count/16
}

// center returns the position of the center of a prediction unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
func (c *cuData) center(pu int) int {
	part, width, height := c.partSize(pu)
	const shift = log2UnitSize + 1
	return int(rasterToZscan[int(zscanToRaster[c.part+part])+(height>>shift)<<log2RasterSize+width>>shift])
}

// collocatedPosition returns the coding tree unit and the position of the unit below and at the right side of a
// prediction unit. The address is -1 if the unit is out of the picture or in the next row.
//
// Parameters:
//   - pu: The number of the prediction unit.
//   - part: The position to return if the unit is out of the picture.
func (c *cuData) collocatedPosition(pu, part int) (address, position int) {
	corner := c.belowRight(pu)
	if c.ctu.x+int(zscanToX[corner])+unitSize >= c.slice.sps.width ||
		c.ctu.y+int(zscanToY[corner])+unitSize >= c.slice.sps.height {
		return -1, part
	}
	raster := int(zscanToRaster[corner])
	insideColumn, insideRow := column(raster) < c.side-1, raster>>log2RasterSize < c.side-1
	switch {
	case insideColumn && insideRow:
		return c.address, int(rasterToZscan[raster+rasterSize+1])
	case insideColumn:
		return -1, int(rasterToZscan[(raster+1)&(c.side-1)])
	case insideRow:
		return c.address + 1, int(rasterToZscan[raster+rasterSize-c.side+1])
	}
	return -1, 0
}

// sameMotion returns true if two units have equal vectors and references.
//
// Parameters:
//   - part: The unit in this coding unit.
//   - other: The other coding unit.
//   - at: The unit in the other coding unit.
func (c *cuData) sameMotion(part int, other *cuData, at int) bool {
	dir := c.interDir[part]
	if dir != other.interDir[at] {
		return false
	}
	for list := range 2 {
		if dir&(1<<list) != 0 &&
			(c.mv[list][part] != other.mv[list][at] || c.ref[list][part] != other.ref[list][at]) {
			return false
		}
	}
	return true
}

// add puts the motion of a unit into the list.
//
// Parameters:
//   - cu: The coding unit.
//   - part: The unit.
//   - both: True to use list 1 also.
func (m *mergeList) add(cu *cuData, part int, both bool) {
	field := &m.fields[m.count]
	m.dirs[m.count] = cu.interDir[part]
	field[0] = motionField{cu.mv[0][part], int(cu.ref[0][part])}
	if both {
		field[1] = motionField{cu.mv[1][part], int(cu.ref[1][part])}
	}
	m.count++
}

// mergeCandidates makes the list of the motion that a prediction unit can copy.
//
// Parameters:
//   - part: The position of the prediction unit in this coding unit.
//   - pu: The number of the prediction unit.
//   - m: The list to fill.
func (c *cuData) mergeCandidates(part, pu int, m *mergeList) {
	s := c.slice
	both, limit := s.isB(), s.mergeLimit
	for i := range limit {
		m.fields[i] = [2]motionField{{ref: -1}, {ref: -1}}
	}
	m.count = 0
	c.spatialCandidates(part, pu, limit, both, m)
	if m.count < limit && s.sps.temporalPrediction {
		c.temporalCandidate(part, pu, both, m)
	}
	if m.count < limit && both {
		m.combine(s, limit)
	}

	// Fill the list with vectors of no motion.
	references := s.count[0]
	if both {
		references = min(references, s.count[1])
	}
	for ref, used := 0, 0; references != 0 && m.count < limit; m.count++ {
		m.dirs[m.count] = 1
		m.fields[m.count][0] = motionField{ref: ref}
		if both {
			m.dirs[m.count] = 3
			m.fields[m.count][1] = motionField{ref: ref}
		}
		if used == references-1 {
			ref = 0
		} else {
			ref++
			used++
		}
	}
}

// spatialCandidates adds the motion of the adjacent units in the same picture.
//
// Parameters:
//   - part, pu, m: Refer to mergeCandidates.
//   - limit: The largest number of candidates.
//   - both: True to use list 1 also.
func (c *cuData) spatialCandidates(part, pu, limit int, both bool, m *mergeList) {
	size, shape := 1<<c.log2Size[0], c.shape[0]
	fraction, offset := partSizes[shape][pu][0], partSizes[shape][pu][1]
	width, height := (fraction>>4)*size>>2, (fraction&15)*size>>2
	x, y := (offset>>4)*size>>2, (offset&15)*size>>2
	aboveLeft, aboveRight, belowLeft := c.corners(pu)
	// Units in the same block of 4x4 pixels are one region, and a candidate from the same region is not permitted.
	usable := func(cu *cuData, at, nx, ny int) bool {
		return cu != nil && (nx>>2 != x>>2 || ny>>2 != y>>2) && cu.isInter(at)
	}
	shape = c.shape[part]

	left, leftAt := c.leftOf(belowLeft)
	hasLeft := usable(left, leftAt, x-1, y+height-1) &&
		!(pu == 1 && (shape == sizeNx2N || shape == sizenLx2N || shape == sizenRx2N))
	if hasLeft {
		if m.add(left, leftAt, both); m.count == limit {
			return
		}
	}
	above, aboveAt := c.aboveOf(aboveRight)
	hasAbove := usable(above, aboveAt, x+width-1, y-1) &&
		!(pu == 1 && (shape == size2NxN || shape == size2NxnU || shape == size2NxnD))
	if hasAbove && (!hasLeft || !left.sameMotion(leftAt, above, aboveAt)) {
		if m.add(above, aboveAt, both); m.count == limit {
			return
		}
	}
	cu, at := c.aboveRightOf(aboveRight, 1)
	if usable(cu, at, x+width, y-1) && (!hasAbove || !above.sameMotion(aboveAt, cu, at)) {
		if m.add(cu, at, both); m.count == limit {
			return
		}
	}
	cu, at = c.belowLeftOf(belowLeft, 1)
	if usable(cu, at, x-1, y+height) && (!hasLeft || !left.sameMotion(leftAt, cu, at)) {
		if m.add(cu, at, both); m.count == limit {
			return
		}
	}
	if m.count < 4 {
		cu, at = c.aboveLeftOf(c.part + part)
		if usable(cu, at, x-1, y-1) && (!hasLeft || !left.sameMotion(leftAt, cu, at)) &&
			(!hasAbove || !above.sameMotion(aboveAt, cu, at)) {
			m.add(cu, at, both)
		}
	}
	_ = aboveLeft
}

// temporalCandidate adds the motion of the unit at the same position in a different picture.
//
// Parameters:
//   - part, pu, m: Refer to mergeCandidates.
//   - both: True to use list 1 also.
func (c *cuData) temporalCandidate(part, pu int, both bool, m *mergeList) {
	address, position := c.collocatedPosition(pu, c.part+part)
	dir := uint8(0)
	for list := range 1 + toInt(both) {
		var mv vector
		found := false
		if address >= 0 {
			mv, found = c.collocatedVector(list, 0, address, position)
		}
		if !found {
			mv, found = c.collocatedVector(list, 0, c.address, c.center(pu))
		}
		if found {
			dir |= 1 << list
			m.fields[m.count][list] = motionField{mv: mv}
		}
	}
	if dir != 0 {
		m.dirs[m.count] = dir
		m.count++
	}
}

// combine adds predictions from two lists that use the motion of two different candidates.
//
// Parameters:
//   - s: The slice.
//   - limit: The largest number of candidates.
func (m *mergeList) combine(s *slice, limit int) {
	first, second := uint32(0xEDC984), uint32(0xB73621) // The pairs, with 2 bits for each number.
	for range m.count * (m.count - 1) {
		i, j := first&3, second&3
		first, second = first>>2, second>>2
		if m.dirs[i]&1 == 0 || m.dirs[j]&2 == 0 {
			continue
		}
		a, b := m.fields[i][0], m.fields[j][1]
		if s.orders[0][a.ref] == s.orders[1][b.ref] && a.mv == b.mv {
			continue
		}
		m.fields[m.count] = [2]motionField{a, b}
		m.dirs[m.count] = 3
		if m.count++; m.count == limit {
			return
		}
	}
}

// collocatedPicture returns the picture for the prediction of the vectors in time.
func (s *slice) collocatedPicture() *frameData {
	return s.references[toInt(s.isB() && !s.fromList0)][s.collocated]
}

// collocatedMotion returns the vector and the reference of a unit in the collocated picture. The function returns
// false if the unit has no motion.
//
// Parameters:
//   - list: The list of the current picture.
//   - address: The coding tree unit.
//   - part: The unit in the coding tree unit.
func (c *cuData) collocatedMotion(list, address, part int) (cu *cuData, field motionField, from int, ok bool) {
	cu = &c.slice.collocatedPicture().ctus[address]
	at := part & 0xF0 // The encoder keeps only one vector for each 16x16 pixels.
	if cu.predMode[part] == modeNone || cu.isIntra(at) {
		return nil, motionField{}, 0, false
	}
	from = toInt(c.slice.fromList0)
	if c.slice.lowDelay {
		from = list
	}
	if cu.ref[from][at] < 0 {
		from ^= 1
	}
	return cu, motionField{cu.mv[from][at], int(cu.ref[from][at])}, from, true
}

// collocatedVector returns a vector from the collocated picture for a reference of this picture.
//
// Parameters:
//   - list, ref: The reference.
//   - address, part: The position in the collocated picture.
func (c *cuData) collocatedVector(list, ref, address, part int) (vector, bool) {
	cu, field, from, ok := c.collocatedMotion(list, address, part)
	if !ok || field.ref < 0 {
		return vector{}, false
	}
	return c.scaleTo(field.mv, list, ref, cu.slice.order, cu.slice.orders[from][field.ref]), true
}

// scaleTo changes the length of a vector for the distance between this picture and a reference.
//
// Parameters:
//   - mv: The vector.
//   - list, ref: The reference of this picture.
//   - order: The position of the picture that has the vector.
//   - refOrder: The position of the reference of that picture.
func (c *cuData) scaleTo(mv vector, list, ref, order, refOrder int) vector {
	distance, target := order-refOrder, c.slice.order-c.slice.orders[list][ref]
	if distance == target {
		return mv
	}
	target, distance = clip3(-128, 127, target), clip3(-128, 127, distance)
	x := (0x4000 + abs(distance/2)) / distance
	scale := clip3(-4096, 4095, (target*x+32)>>6)
	return vector{scaleComponent(int(mv.x), scale), scaleComponent(int(mv.y), scale)}
}

// scaleComponent multiplies one component of a vector by a factor with 8 bits for the fraction.
//
// Parameters:
//   - v: The component.
//   - scale: The factor.
func scaleComponent(v, scale int) int32 {
	product := scale * v
	return int32(clip3(-32768, 32767, (product+127+toInt(product < 0))>>8))
}

// neighbors reads the motion of all adjacent units of a prediction unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
//   - part: The position of the prediction unit in this coding unit.
//   - list: The result.
func (c *cuData) neighbors(pu, part int, list *[maxNeighbors]neighbor) {
	list[nearCollocated].ref = [2]int{-1, -1}
	aboveLeft, aboveRight, belowLeft := c.corners(pu)
	list[nearBelowLeft].read(c.belowLeftOf(belowLeft, 1))
	list[nearLeft].read(c.leftOf(belowLeft))
	list[nearAboveRight].read(c.aboveRightOf(aboveRight, 1))
	list[nearAbove].read(c.aboveOf(aboveRight))
	list[nearAboveLeft].read(c.aboveLeftOf(aboveLeft))
	if !c.slice.temporal {
		return
	}
	address, position := c.collocatedPosition(pu, c.part+part)
	if address < 0 || !c.readCollocated(address, position, &list[nearCollocated]) {
		c.readCollocated(c.address, c.center(pu), &list[nearCollocated])
	}
}

// read copies the motion of a unit.
//
// Parameters:
//   - cu: The coding unit, or nil if the unit is not available.
//   - at: The unit.
func (n *neighbor) read(cu *cuData, at int) {
	if cu == nil {
		n.ref, n.available = [2]int{-1, -1}, false
		return
	}
	n.mv = [2]vector{cu.mv[0][at], cu.mv[1][at]}
	n.ref = [2]int{int(cu.ref[0][at]), int(cu.ref[1][at])}
	n.available = cu.isInter(at)
}

// readCollocated copies the motion of a unit in the collocated picture. It returns false if there is no motion.
//
// Parameters:
//   - address, part: The position in the collocated picture.
//   - n: The result.
func (c *cuData) readCollocated(address, part int, n *neighbor) bool {
	for list := range 2 {
		_, field, from, ok := c.collocatedMotion(list, address, part)
		if !ok {
			return false
		}
		n.address[list], n.mv[list] = address, field.mv
		n.ref[list] = field.ref | from<<4
	}
	return n.ref != [2]int{-1, -1}
}

// direct returns the vector of an adjacent unit if the unit uses the same reference picture.
//
// Parameters:
//   - n: The adjacent unit.
//   - list, ref: The reference.
func (c *cuData) direct(n *neighbor, list, ref int) (vector, bool) {
	order := c.slice.orders[list][ref]
	for _, l := range [2]int{list, list ^ 1} {
		if r := n.ref[l]; r >= 0 && order == c.slice.orders[l][r] {
			return n.mv[l], true
		}
	}
	return vector{}, false
}

// indirect returns the vector of an adjacent unit, with the length for a different reference picture.
//
// Parameters:
//   - n: The adjacent unit.
//   - list, ref: The reference.
func (c *cuData) indirect(n *neighbor, list, ref int) (vector, bool) {
	for _, l := range [2]int{list, list ^ 1} {
		if r := n.ref[l]; r >= 0 {
			return c.scaleTo(n.mv[l], list, ref, c.slice.order, c.slice.orders[l][r]), true
		}
	}
	return vector{}, false
}

// predictVector returns the two predictions of a vector that the stream can use. It also writes a list with more
// candidates for the search, and returns their number.
//
// Parameters:
//   - near: The motion of the adjacent units.
//   - list, ref: The reference.
//   - more: The list for the search.
func (c *cuData) predictVector(near *[maxNeighbors]neighbor, list, ref int, more *[maxNeighbors*2 + 1]vector) (best [2]vector, count int) {
	var direct, indirect [nearCollocated]vector
	var isDirect, isIndirect [nearCollocated]bool
	for i := range nearCollocated {
		direct[i], isDirect[i] = c.direct(&near[i], list, ref)
		indirect[i], isIndirect[i] = c.indirect(&near[i], list, ref)
	}
	number := 0
	first := func(candidates *[nearCollocated]vector, valid *[nearCollocated]bool, order ...int) bool {
		for _, i := range order {
			if valid[i] {
				best[number] = candidates[i]
				number++
				return true
			}
		}
		return false
	}
	hasLeft := first(&direct, &isDirect, nearBelowLeft, nearLeft) || first(&indirect, &isIndirect, nearBelowLeft, nearLeft)
	first(&direct, &isDirect, nearAboveRight, nearAbove, nearAboveLeft)
	if !hasLeft {
		first(&indirect, &isIndirect, nearAboveRight, nearAbove, nearAboveLeft)
	}
	for i := range nearCollocated {
		if isDirect[i] && !direct[i].isZero() {
			more[count] = direct[i]
			count++
		}
		if isIndirect[i] && !indirect[i].isZero() {
			more[count] = indirect[i]
			count++
		}
	}
	if number == 2 && best[0] == best[1] {
		number--
	}
	if near := &near[nearCollocated]; number < 2 && c.slice.sps.temporalPrediction && near.ref[list] != -1 {
		cu, r := &c.slice.collocatedPicture().ctus[near.address[list]], near.ref[list]
		mv := c.scaleTo(near.mv[list], list, ref, cu.slice.order, cu.slice.orders[r>>4][r&15])
		best[number], more[count] = mv, mv
		number++
		count++
	}
	for ; number < 2; number++ {
		best[number] = vector{}
	}
	return best, count
}

// clipVector moves a vector so that it points to the picture or to the margin near it.
//
// Parameters:
//   - mv: The vector.
func (c *cuData) clipVector(mv vector) vector {
	const offset = 8
	size := c.data.params.MaxCUSize
	return mv.clipped(
		vector{int32(-(size + offset + c.x - 1) << 2), int32(-(size + offset + c.y - 1) << 2)},
		vector{int32((c.slice.sps.width + offset - c.x - 1) << 2), int32((c.slice.sps.height + offset - c.y - 1) << 2)})
}

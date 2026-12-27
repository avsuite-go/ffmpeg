// Motion of VVC blocks that is not a translation
// Copyright (C) 2023 Nuo Mi
// Copyright (C) 2022 Xu Mu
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

// Ported to Go from libavcodec/vvc/mvs.c in FFmpeg 9.1.

package vvc

// linearMotion gives the vector for each position of a block. The unit of the steps is 1/128 of the unit of the vectors.
type linearMotion struct {
	start          vector
	alongX, alongY vector // The change for each luma sample.
}

// newLinearMotion returns the motion of a block from the vectors of its corners.
//
// Parameters:
//   - corners: the vectors of the corners above to the left, above to the right, and below to the left if there are three.
//   - width, height: the size of the block.
func newLinearMotion(corners []vector, width, height int) linearMotion {
	m := linearMotion{start: corners[0].scaled(7)}
	m.alongX = corners[1].sub(corners[0]).scaled(uint(7 - logarithm(width)))
	if len(corners) == 3 {
		m.alongY = corners[2].sub(corners[0]).scaled(uint(7 - logarithm(height)))
	} else {
		m.alongY = vector{-m.alongX.y, m.alongX.x} // The motion is only a rotation and a change of the size.
	}
	return m
}

// at returns the vector at a position.
//
// Parameters:
//   - x, y: the position in the block.
func (m *linearMotion) at(x, y int) vector {
	horizontal := m.start.x + m.alongX.x*int32(x) + m.alongY.x*int32(y)
	vertical := m.start.y + m.alongX.y*int32(x) + m.alongY.y*int32(y)
	return vector{horizontal, vertical}.rounded(7).limited()
}

// isTooLarge tells if the parts of the block refer to an area that is too large. Then all parts must have the same vector.
//
// Parameters:
//   - isBoth: true if the block has two references.
func (m *linearMotion) isTooLarge(isBoth bool) bool {
	a, b, c, d := 4*(2048+m.alongX.x), 4*m.alongY.x, 4*(2048+m.alongY.y), 4*m.alongX.y
	if isBoth {
		spread := func(a, b int32) int32 { return (max(0, a, b, a+b)-min(0, a, b, a+b))>>11 + 9 }
		return spread(a, b)*spread(c, d) > 225
	}
	size := func(v int32) int32 { return max(v, -v)>>11 + 9 }
	return size(a)*size(d) > 165 || size(b)*size(c) > 165
}

// storeAffine calculates the vector of each part of the current block from the vectors of the corners.
func (t *tree) storeAffine() {
	b := &t.block
	b.columns, b.rows = b.width>>unitBits, b.height>>unitBits
	var motions [2]linearMotion
	var isTooLarge [2]bool
	for i := range motions {
		if b.lists>>i&1 == 0 {
			continue
		}
		corners := &b.corners[i]
		eachRow(t.corners[i], t.cellColumns, &b.rectangle, t.cellBits, func(row [][3]vector) {
			for j := range row {
				copy(row[j][:b.model+1], corners[:])
			}
		})
		motions[i] = newLinearMotion(corners[:b.model+1], b.width, b.height)
		isTooLarge[i] = motions[i].isTooLarge(b.lists == listsBoth)
		hasSlopes := corners[0] != corners[1] || b.model == 2 && corners[0] != corners[2]
		b.usesSlopes[i] = !t.slice.picture.PROFDisabledFlag && !isTooLarge[i] && hasSlopes && !t.reference(i, &b.motion).isScaled
		if b.usesSlopes[i] {
			b.slopes[i] = motions[i].slopes()
		}
	}
	m := motion{references: b.references, lists: b.lists, weight: b.weight, isHalf: b.isHalf}
	for y := range b.rows {
		for x := range b.columns {
			for i := range motions {
				switch {
				case b.lists>>i&1 == 0:
				case isTooLarge[i]:
					m.vectors[i] = motions[i].at(b.width/2, b.height/2)
				default:
					m.vectors[i] = motions[i].at(4*x+2, 4*y+2)
				}
			}
			t.storeMotion(&rectangle{b.x + 4*x, b.y + 4*y, 4, 4}, &m)
		}
	}
}

// slopes returns the difference between the vector of each sample of a part and the vector of the part.
func (m *linearMotion) slopes() (list [2][16]int8) {
	center := m.alongX.add(m.alongY)
	for i := range list[0] {
		x, y := int32(i&3), int32(i>>2)
		v := vector{
			4*(x*m.alongX.x+y*m.alongY.x) - 6*center.x,
			4*(x*m.alongX.y+y*m.alongY.y) - 6*center.y,
		}.rounded(8)
		list[0][i], list[1][i] = int8(min(max(v.x, -31), 31)), int8(min(max(v.y, -31), 31))
	}
	return list
}

// inheritCorners calculates the vectors of the corners of the current block from an adjacent block.
//
// Parameters:
//   - to: the output.
//   - from: the adjacent block.
//   - list: the list of references of the adjacent block.
func (t *tree) inheritCorners(to []vector, from *place, list int) {
	b := &t.block
	x, y, width, height := int(from.x), int(from.y), int(from.width), int(from.height)
	at := func(x, y int) int { return y>>t.cellBits*t.cellColumns + x>>t.cellBits }
	var m linearMotion
	if last := y + height - 1; last+1 == b.y && b.y == t.blockY {
		// The vectors of the parts at the bottom are sufficient for a block in the previous row of coding tree blocks.
		corners := [2]vector{t.motionAt(x, last).vectors[list], t.motionAt(x+width-1, last).vectors[list]}
		m = newLinearMotion(corners[:], width, height)
		y = b.y
	} else {
		first := at(x, y)
		corners := [3]vector{t.corners[list][first][0], t.corners[list][at(x+width-1, y)][1], t.corners[list][at(x, last)][2]}
		m = newLinearMotion(corners[:t.cells[first].motionModel+1], width, height)
	}
	x, y = b.x-x, b.y-y
	for i, p := range [3]side{{x, y}, {x + b.width, y}, {x, y + b.height}} {
		if i < len(to) {
			to[i] = m.at(p.x, p.y)
		}
	}
}

// mergeParts finds the motion of a merged block whose parts have different vectors.
//
// Parameters:
//   - index: the number of the candidate.
func (t *tree) mergeParts(index int) {
	b := &t.block
	a := t.newAdjacent(true)
	if t.SbTMVPEnabledFlag && t.slice.picture.TemporalMVPEnabledFlag && (b.width >= 8 || b.height >= 8) && t.mergeTemporal(&a) {
		if index == 0 {
			return
		}
		index--
	}
	b.isAffine = true
	m := &b.affineMotion
	if !t.AffineEnabledFlag || !t.mergeAffine(m, &a, index) {
		*m = affineMotion{motion: motion{lists: listsFirst}, model: 1}
		if t.slice.SliceType == sliceB {
			m.lists = listsBoth
		}
	}
	t.storeAffine()
}

// mergeTemporal stores the motion from the collocated picture for each part of 8x8 samples of the current block.
//
// Parameters:
//   - a: the adjacent blocks.
//
// The result is false if the collocated picture has no motion for the center of the block.
func (t *tree) mergeTemporal(a *adjacent) bool {
	b, p := &t.block, t.picture.collocated
	if p == nil {
		return false
	}
	var offset vector
	if m := t.motionOf(a, nearLeft); m != nil {
		for i := range m.vectors {
			if m.lists>>i&1 != 0 && t.reference(i, m).order == p.order {
				offset = m.vectors[i]
				break
			}
		}
		offset = offset.rounded(4)
	}
	s := &t.subpictures[t.slice.subpicture]
	lastX, lastY := min(s.x+s.width-1, t.blockX+t.blockSize+3), min(s.y+s.height-1, t.blockY+t.blockSize-1)
	motionAt := func(x, y int) (m motion) {
		x, y = min(max(x+int(offset.x), t.blockX), lastX), min(max(y+int(offset.y), t.blockY), lastY)
		for i := range 1 + boolean(t.slice.SliceType == sliceB) {
			if v, ok := t.collocatedVector(x, y, i, 0, true); ok {
				m.vectors[i] = v
				m.lists |= 1 << i
			}
		}
		return m
	}
	center := motionAt(b.x+b.width/2, b.y+b.height/2)
	if center.lists == listsNone {
		return false
	}
	b.columns, b.rows = b.width>>3, b.height>>3
	for y := b.y; y < b.y+b.height; y += 8 {
		for x := b.x; x < b.x+b.width; x += 8 {
			m := motionAt(x+4, y+4)
			if m.lists == listsNone {
				m = center
			}
			t.storeMotion(&rectangle{x, y, 8, 8}, &m)
		}
	}
	return true
}

// mergeAffine finds a candidate for a motion that is not a translation.
//
// Parameters:
//   - m: the output.
//   - a: the adjacent blocks.
//   - index: the number of the candidate.
//
// The result is false if there are not sufficient candidates.
func (t *tree) mergeAffine(m *affineMotion, a *adjacent, index int) bool {
	for _, group := range [2][]int{groupLeft, groupAbove} {
		for _, which := range group {
			if t.isUsable(a, which) && t.inheritMotion(m, a.positions[which].x, a.positions[which].y) {
				if index == 0 {
					return true
				}
				index--
				break
			}
		}
	}
	// The other candidates use the vectors of adjacent blocks at the corners.
	aboveLeft, aboveRight := t.firstMotion(a, cornerAboveLeft), t.firstMotion(a, cornerAboveRight)
	belowLeft := t.firstMotion(a, cornerBelowLeft)
	try := func(model int, corners [4]*motion) bool {
		if !t.combineCorners(m, model, &corners) {
			return false
		}
		index--
		return index < 0
	}
	if t.SixParamAffineEnabledFlag {
		if try(2, [4]*motion{aboveLeft, aboveRight, belowLeft, nil}) {
			return true
		}
		if last := t.temporalMotion(false); last.lists != listsNone {
			if try(2, [4]*motion{aboveLeft, aboveRight, nil, &last}) || try(2, [4]*motion{aboveLeft, nil, belowLeft, &last}) ||
				try(2, [4]*motion{nil, aboveRight, belowLeft, &last}) {
				return true
			}
		}
	}
	return try(1, [4]*motion{aboveLeft, aboveRight, nil, nil}) || try(1, [4]*motion{aboveLeft, nil, belowLeft, nil})
}

// inheritMotion uses the motion of an adjacent block, if that is not a translation.
//
// Parameters:
//   - m: the output.
//   - x, y: a position in the adjacent block.
func (t *tree) inheritMotion(m *affineMotion, x, y int) bool {
	at := y>>t.cellBits*t.cellColumns + x>>t.cellBits
	model := int(t.cells[at].motionModel)
	if model == 0 {
		return false
	}
	p := &t.places[0][at]
	from := t.motionAt(int(p.x), int(p.y))
	m.model, m.lists, m.weight, m.references = model, from.lists, from.weight, from.references
	for i := range m.corners {
		if m.lists>>i&1 != 0 {
			t.inheritCorners(m.corners[i][:model+1], p, i)
		}
	}
	return true
}

// combineCorners makes a motion from the motions at the corners.
//
// Parameters:
//   - m: the output.
//   - model: the number of the necessary corners less 1.
//   - corners: the motions at the four corners. Those that the function must not use are nil.
//
// The result is false if the necessary number of corners do not have the same reference.
func (t *tree) combineCorners(m *affineMotion, model int, corners *[4]*motion) bool {
	count, b := 0, &t.block
	var first *motion
	for _, c := range corners {
		if c != nil {
			count++
			if first == nil {
				first = c
			}
		}
	}
	if count != model+1 {
		return false
	}
	m.lists = listsNone
	for i := range m.corners {
		isUsable := true
		var v [4]vector
		for j, c := range corners {
			if c != nil {
				isUsable = isUsable && c.lists>>i&1 != 0 && c.references[i] == first.references[i]
				v[j] = c.vectors[i]
			}
		}
		if !isUsable {
			continue
		}
		m.lists |= 1 << i
		m.references[i] = first.references[i]
		switch {
		case model == 1 && corners[1] == nil:
			// The width and the height of the block can be different.
			d := v[2].sub(v[0]).scaled(uint(7 + logarithm(b.width) - logarithm(b.height)))
			v[1] = v[0].scaled(7).add(vector{d.y, -d.x}).rounded(7).limited()
		case model == 1:
		case corners[0] == nil:
			v[0] = v[1].add(v[2]).sub(v[3]).limited()
		case corners[1] == nil:
			v[1] = v[3].add(v[0]).sub(v[2]).limited()
		case corners[2] == nil:
			v[2] = v[3].add(v[0]).sub(v[1]).limited()
		}
		m.corners[i] = [3]vector(v[:3])
	}
	if m.lists == listsNone {
		return false
	}
	m.model, m.weight = model, 0
	if m.lists == listsBoth {
		m.weight = first.weight
	}
	return true
}

// predictCorners makes the prediction of the vectors of the corners.
//
// Parameters:
//   - to: the output.
//   - index: the number of the candidate.
//   - list: the list of references.
//   - precision: the number of the lowest bits that the vectors do not have.
func (t *tree) predictCorners(to []vector, index, list int, precision uint) {
	a := t.newAdjacent(false)
	number := int(t.block.references[list])
	order := t.slice.references.lists[list][number].order
	for _, group := range [2][]int{groupLeft, groupAbove} {
		if t.inheritPrediction(to, &a, group, list, order) {
			if index == 0 {
				for i, v := range to {
					to[i] = v.withPrecision(precision)
				}
				return
			}
			index--
		}
	}
	var corners [3]vector
	var has [3]bool
	for i, group := range [3][]int{cornerAboveLeft, cornerAboveRight, cornerBelowLeft} {
		for _, which := range group {
			if m := t.motionOf(&a, which); m != nil && !has[i] {
				from, v := t.vectorFor(m, list, order)
				corners[i], has[i] = v.withPrecision(precision), from >= 0
			}
		}
	}
	if has[0] && has[1] && (has[2] || len(to) == 2) {
		if index == 0 {
			copy(to, corners[:])
			return
		}
		index--
	}
	for i := 2; i >= 0; i-- {
		if has[i] {
			if index == 0 {
				fill(to, corners[i])
				return
			}
			index--
		}
	}
	if v, ok := t.temporalVector(list, number, true); ok && index == 0 {
		fill(to, v.withPrecision(precision))
		return
	}
	clear(to)
}

// inheritPrediction predicts the vectors of the corners from the first adjacent block with a suitable motion.
//
// Parameters:
//   - to: the output.
//   - a: the adjacent blocks.
//   - group: the numbers of the blocks.
//   - list: the list of references of the current block.
//   - order: the position of the reference in the output sequence.
func (t *tree) inheritPrediction(to []vector, a *adjacent, group []int, list int, order int32) bool {
	for _, which := range group {
		if !t.isUsable(a, which) {
			continue
		}
		at := a.positions[which].y>>t.cellBits*t.cellColumns + a.positions[which].x>>t.cellBits
		if t.cells[at].motionModel == 0 {
			continue
		}
		p := &t.places[0][at]
		if from, _ := t.vectorFor(t.motionAt(int(p.x), int(p.y)), list, order); from >= 0 {
			t.inheritCorners(to, p, from)
			return true
		}
	}
	return false
}

// Prediction of the motion of VVC blocks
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

// mostMerged is the largest number of candidates for the motion of a merged block.
const mostMerged = 6

// These are the adjacent blocks whose motion the current block can use.
const (
	nearBelowLeft  = iota
	nearLeft       // At the bottom of the current block.
	nearLeftStart  // At the top of the current block.
	nearAboveRight //
	nearAbove      // At the right of the current block.
	nearAboveLeft  //
	nearAboveStart // At the left of the current block.
	nearCount
)

// These are the groups of adjacent blocks for the prediction of a vector.
var (
	groupLeft        = []int{nearBelowLeft, nearLeft}
	groupAbove       = []int{nearAboveRight, nearAbove, nearAboveLeft}
	cornerAboveLeft  = []int{nearAboveLeft, nearAboveStart, nearLeftStart}
	cornerAboveRight = []int{nearAbove, nearAboveRight}
	cornerBelowLeft  = []int{nearLeft, nearBelowLeft}
)

// adjacent has the positions of the adjacent blocks.
type adjacent struct {
	positions   [nearCount]struct{ x, y int }
	isAvailable [nearCount]bool
	isMerge     bool // Ignore the blocks of the same region. The encoder can find the motion of the blocks of a region in parallel.
}

// newAdjacent finds the blocks adjacent to the current block.
//
// Parameters:
//   - isMerge: the value of adjacent.isMerge.
func (t *tree) newAdjacent(isMerge bool) adjacent {
	b, n := &t.block, &t.near
	a := adjacent{isMerge: isMerge, isAvailable: [nearCount]bool{
		nearLeft: n.left, nearLeftStart: n.left, nearAboveRight: n.aboveRight, nearAbove: n.above, nearAboveLeft: n.aboveLeft,
		nearAboveStart: n.above,
	}}
	a.isAvailable[nearBelowLeft] = n.left && b.y+b.height < min(t.height, t.blockY+t.blockSize)
	left, right, above, below := b.x-1, b.x+b.width, b.y-1, b.y+b.height
	a.positions = [nearCount]struct{ x, y int }{
		{left, below}, {left, below - 1}, {left, b.y}, {right, above}, {right - 1, above}, {left, above}, {b.x, above},
	}
	return a
}

// isUsable tells if the current block can use the motion of an adjacent block.
//
// Parameters:
//   - a: the adjacent blocks.
//   - which: the number of the block.
func (t *tree) isUsable(a *adjacent, which int) bool {
	b, p := &t.block, a.positions[which]
	if !a.isAvailable[which] || t.EntropyCodingSyncEnabledFlag && p.x>>t.blockBits > b.x>>t.blockBits {
		return false
	}
	if t.places[0][p.y>>t.cellBits*t.cellColumns+p.x>>t.cellBits].width == 0 || t.motionAt(p.x, p.y).mode() != b.mode {
		return false
	}
	n := t.mergeBits
	return !a.isMerge || p.x>>n != b.x>>n || p.y>>n != b.y>>n
}

// motionOf returns the motion of an adjacent block, or nil if the current block cannot use it.
//
// Parameters:
//   - a: the adjacent blocks.
//   - which: the number of the block.
func (t *tree) motionOf(a *adjacent, which int) *motion {
	if !t.isUsable(a, which) {
		return nil
	}
	return t.motionAt(a.positions[which].x, a.positions[which].y)
}

// firstMotion returns the first usable motion of a group of blocks, or nil.
//
// Parameters:
//   - a: the adjacent blocks.
//   - group: the numbers of the blocks.
func (t *tree) firstMotion(a *adjacent, group []int) *motion {
	for _, which := range group {
		if m := t.motionOf(a, which); m != nil {
			return m
		}
	}
	return nil
}

// collocatedVector returns a vector for the current picture from the motion of the collocated picture.
//
// Parameters:
//   - x, y: the position in the collocated picture.
//   - list: the list of references of the vector.
//   - index: the number of the reference.
//   - isPart: true for a part of a block. Then the vector from the same list has priority.
func (t *tree) collocatedVector(x, y, list, index int, isPart bool) (vector, bool) {
	p := t.picture.collocated
	m := &p.motion[y>>3<<1*t.unitColumns+x>>3<<1]
	if m.lists == listsNone || m.lists > listsBoth {
		return vector{}, false
	}
	has := func(list int) bool { return m.lists>>list&1 != 0 }
	from := list
	if isPart {
		if !has(list) {
			if from = 1 - list; !t.onlyPast() {
				return vector{}, false
			}
		}
	} else if m.lists != listsBoth {
		from = int(m.lists) - listsFirst
	} else if !t.onlyPast() {
		from = boolean(t.slice.CollocatedFromL0Flag)
	}
	to := &t.slice.references.lists[list][index]
	other := &p.lists[p.owners[y>>t.blockBits*t.columns+x>>t.blockBits]].lists[from][m.references[from]]
	if to.far != other.far {
		return vector{}, false
	}
	distance, necessary := p.order-other.order, t.picture.order-to.order
	v := m.vectors[from].compressed()
	if to.far || distance == necessary {
		return v.limited(), true
	}
	return v.forDistance(distance, necessary), true
}

// temporalVector returns a vector from the collocated picture for the current block.
//
// Parameters:
//   - list: the list of references of the vector.
//   - index: the number of the reference.
//   - usesCenter: true if the function can use the position in the center of the block.
func (t *tree) temporalVector(list, index int, usesCenter bool) (v vector, ok bool) {
	b := &t.block
	if t.picture.collocated == nil || !t.slice.picture.TemporalMVPEnabledFlag || b.width*b.height <= 32 {
		return vector{}, false
	}
	s := &t.subpictures[t.slice.subpicture]
	x, y := b.x+b.width, b.y+b.height
	if b.y>>t.blockBits == y>>t.blockBits && x < s.x+s.width && y < s.y+s.height {
		if v, ok = t.collocatedVector(x, y, list, index, false); ok {
			return v, true
		}
	}
	if !usesCenter {
		return vector{}, false
	}
	return t.collocatedVector(b.x+b.width/2, b.y+b.height/2, list, index, false)
}

// temporalMotion returns the motion from the collocated picture for the current block. If there is none, the field lists is 0.
//
// Parameters:
//   - usesCenter: refer to temporalVector.
func (t *tree) temporalMotion(usesCenter bool) (m motion) {
	for i := range 1 + boolean(t.slice.SliceType == sliceB) {
		if v, ok := t.temporalVector(i, 0, usesCenter); ok {
			m.vectors[i] = v
			m.lists |= 1 << i
		}
	}
	return m
}

// mergeMotion makes the list of the candidates for the motion of a merged block.
//
// Parameters:
//   - list: the output.
//   - index: the number of the last necessary candidate.
func (t *tree) mergeMotion(list *[mostMerged]motion, index int) {
	a := t.newAdjacent(true)
	count := 0
	add := func(m *motion) bool {
		list[count] = *m
		count++
		return count > index
	}
	// Each block is a candidate if its motion is different from that of a second block.
	above := t.motionOf(&a, nearAbove)
	if above != nil && add(above) {
		return
	}
	left := t.motionOf(&a, nearLeft)
	if left != nil && !left.isSame(above) && add(left) {
		return
	}
	if m := t.motionOf(&a, nearAboveRight); m != nil && !m.isSame(above) && add(m) {
		return
	}
	if m := t.motionOf(&a, nearBelowLeft); m != nil && !m.isSame(left) && add(m) {
		return
	}
	if count < 4 {
		if m := t.motionOf(&a, nearAboveLeft); m != nil && !m.isSame(left) && !m.isSame(above) && add(m) {
			return
		}
	}
	if m := t.temporalMotion(true); m.lists != listsNone && add(&m) {
		return
	}
	for i := t.history.count - 1; i >= 0 && count < t.mostMerge-1; i-- {
		m := &t.history.motions[i]
		if i >= t.history.count-2 && (m.isSame(left) || m.isSame(above)) {
			continue
		}
		if add(m) {
			return
		}
	}
	isBoth := t.slice.SliceType == sliceB
	if count > 1 {
		if m := meanMotion(&list[0], &list[1], isBoth); m.lists != listsNone && add(&m) {
			return
		}
	}
	references := t.slice.refsActive[0]
	if isBoth {
		references = min(references, t.slice.refsActive[1])
	}
	for i := 0; count < t.mostMerge; i++ {
		m := motion{lists: listsFirst + listsSecond*uint8(boolean(isBoth))}
		if i < references {
			m.references = [2]int8{int8(i), int8(i)}
		}
		if add(&m) {
			return
		}
	}
}

// meanMotion returns the mean value of two motions.
//
// Parameters:
//   - a, b: the motions.
//   - isBoth: true if the slice has two lists of references.
func meanMotion(a, b *motion, isBoth bool) (m motion) {
	for i := range 1 + boolean(isBoth) {
		switch isFirst, isSecond := a.lists>>i&1 != 0, b.lists>>i&1 != 0; {
		case isFirst:
			m.vectors[i], m.references[i] = a.vectors[i], a.references[i]
			if isSecond {
				m.vectors[i] = a.vectors[i].add(b.vectors[i]).rounded(1)
			}
		case isSecond:
			m.vectors[i], m.references[i] = b.vectors[i], b.references[i]
		default:
			continue
		}
		m.lists |= 1 << i
	}
	m.isHalf = a.isHalf && b.isHalf
	return m
}

// mergeHalves finds the motions of the two parts of a block with an oblique edge.
//
// Parameters:
//   - first, second: the numbers of the candidates. The second number does not count the first candidate.
func (t *tree) mergeHalves(first, second int) {
	b := &t.block
	if second >= first {
		second++
	}
	var list [mostMerged]motion
	t.mergeMotion(&list, max(first, second))
	for i, index := range [2]int{first, second} {
		from := &list[index]
		j := index & 1
		if from.lists>>j&1 == 0 {
			j = 1 - j
		}
		h := &b.halves[i]
		*h = motion{lists: 1 << j}
		h.references[j], h.vectors[j] = from.references[j], from.vectors[j]
	}
	both := b.halves[1]
	if j := int(b.halves[0].lists - listsFirst); b.halves[0].lists != b.halves[1].lists {
		both.lists = listsBoth
		both.references[j], both.vectors[j] = b.halves[0].references[j], b.halves[0].vectors[j]
	}
	e := newEdge(b.partition, b.width, b.height)
	for y := 0; y < b.height; y += 4 {
		for x := 0; x < b.width; x += 4 {
			m := &both
			if distance := (2*(x+e.x)+5)*e.stepX + (2*(y+e.y)+5)*e.stepY; distance >= 32 || distance <= -32 {
				m = &b.halves[boolean((distance > 0) == e.isFlipped)]
			}
			t.storeMotion(&rectangle{b.x + x, b.y + y, 4, 4}, m)
		}
	}
}

// edge is the position of an oblique edge in a block.
type edge struct {
	x, y         int // The offset for the coordinates.
	stepX, stepY int // The change of the distance from the edge for a step of half a sample.
	isFlipped    bool
}

// edgeAngles has the angles of the edges. Each angle has some positions.
var edgeAngles = [...]int{0, 2, 3, 4, 5, 8, 11, 12, 13, 14, 16, 18, 19, 20, 21, 24, 27, 28, 29, 30}

// edgeSteps has the cosine of each angle.
var edgeSteps = [32]int{8, 8, 8, 8, 4, 4, 2, 1, 0, -1, -2, -4, -4, -8, -8, -8, -8, -8, -8, -8, -4, -4, -2, -1, 0, 1, 2, 4, 4, 8, 8, 8}

// newEdge returns the position of an edge.
//
// Parameters:
//   - number: the number of the edge from the stream.
//   - width, height: the size of the block.
func newEdge(number, width, height int) edge {
	angle, position := 0, 0
	for _, angle = range edgeAngles {
		start, count, step := 0, 4, 1
		if angle&7 == 0 {
			start, count, step = 1, 2, 2 // There are fewer positions for the horizontal and the vertical direction.
		} else if angle > 16 {
			start, count = 1, 3 // The position in the center belongs to the opposite angle.
		}
		if number < count {
			position = start + number*step
			break
		}
		number -= count
	}
	e := edge{x: -width >> 1, y: -height >> 1, stepX: edgeSteps[angle], stepY: edgeSteps[(angle+8)&31], isFlipped: angle >= 13 && angle <= 27}
	sign := 1
	if angle >= 16 {
		sign = -1
	}
	if angle&15 == 8 || angle&15 != 0 && height >= width {
		e.y += sign * (position * height >> 3)
	} else {
		e.x += sign * (position * width >> 3)
	}
	return e
}

// vectorFor returns the vector of an adjacent block that refers to the same picture as the current block.
//
// Parameters:
//   - m: the motion of the block.
//   - list: the list of references of the current block. The other list has a lower priority.
//   - order: the position of the reference in the output sequence.
//
// The first result is the number of the list of the vector, or -1 if there is none.
func (t *tree) vectorFor(m *motion, list int, order int32) (int, vector) {
	for _, i := range [2]int{list, 1 - list} {
		if m.lists>>i&1 != 0 && t.reference(i, m).order == order {
			return i, m.vectors[i]
		}
	}
	return -1, vector{}
}

// predictVector returns the prediction of the vector of the current block.
//
// Parameters:
//   - index: the number of the candidate.
//   - list: the list of references.
//   - precision: the number of the lowest bits that the vector does not have.
func (t *tree) predictVector(index, list int, precision uint) vector {
	a := t.newAdjacent(false)
	number := int(t.block.references[list])
	order := t.slice.references.lists[list][number].order
	find := func(group []int) (vector, bool) {
		for _, which := range group {
			if m := t.motionOf(&a, which); m != nil {
				if i, v := t.vectorFor(m, list, order); i >= 0 {
					return v.withPrecision(precision), true
				}
			}
		}
		return vector{}, false
	}
	left, hasLeft := find(groupLeft)
	if hasLeft {
		if index == 0 {
			return left
		}
		index--
	}
	if above, ok := find(groupAbove); ok && (!hasLeft || above != left) {
		if index == 0 {
			return above
		}
		index--
	}
	if v, ok := t.temporalVector(list, number, true); ok {
		if index == 0 {
			return v.withPrecision(precision)
		}
		index--
	}
	for i := range min(4, t.history.count) {
		m := &t.history.motions[i]
		for _, j := range [2]int{list, 1 - list} {
			if m.lists>>j&1 != 0 && t.reference(j, m).order == order {
				if index == 0 {
					return m.vectors[j].withPrecision(precision)
				}
				index--
			}
		}
	}
	return vector{}
}

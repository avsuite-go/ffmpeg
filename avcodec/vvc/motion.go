// Motion of VVC blocks
// Copyright (C) 2022 Nuo Mi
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

// Ported to Go from libavcodec/vvc/ctu.c and libavcodec/vvc/mvs.c in FFmpeg 9.1.

package vvc

import "math/bits"

// vector is a motion vector. The unit is 1/16 of a luma sample.
type vector struct{ x, y int32 }

// vectorBits is the number of bits in a coordinate of a motion vector.
const vectorBits = 18

// add returns the sum of two vectors.
//
// Parameters:
//   - o: the other vector.
func (v vector) add(o vector) vector { return vector{v.x + o.x, v.y + o.y} }

// sub returns the difference between two vectors.
//
// Parameters:
//   - o: the other vector.
func (v vector) sub(o vector) vector { return vector{v.x - o.x, v.y - o.y} }

// scaled returns the vector with larger coordinates.
//
// Parameters:
//   - n: the logarithm of the factor.
func (v vector) scaled(n uint) vector { return vector{v.x << n, v.y << n} }

// rounded divides the coordinates. It rounds half of the unit in the direction of 0.
//
// Parameters:
//   - n: the logarithm of the divisor.
func (v vector) rounded(n uint) vector {
	if n == 0 {
		return v
	}
	divide := func(c int32) int32 { return (c + 1<<(n-1) - int32(boolean(c >= 0))) >> n }
	return vector{divide(v.x), divide(v.y)}
}

// withPrecision removes the lowest bits of the coordinates.
//
// Parameters:
//   - n: the number of bits.
func (v vector) withPrecision(n uint) vector { return v.rounded(n).scaled(n) }

// limited changes the coordinates to the nearest possible values.
func (v vector) limited() vector {
	const most = 1<<(vectorBits-1) - 1
	return vector{min(max(v.x, -most-1), most), min(max(v.y, -most-1), most)}
}

// wrapped removes the bits of the coordinates after the largest possible number of bits.
func (v vector) wrapped() vector {
	const n = 32 - vectorBits
	return vector{v.x << n >> n, v.y << n >> n}
}

// compressed returns a vector with the precision that the prediction from other pictures has.
func (v vector) compressed() vector {
	compress := func(c int32) int32 {
		size := uint(bits.Len32(uint32(c^c>>17|31))) - 5
		return (c + 1<<size>>2) & (-1 << size >> 1)
	}
	return vector{compress(v.x), compress(v.y)}
}

// forDistance changes the vector for a different distance between the pictures.
//
// Parameters:
//   - from: the distance to which the vector applies.
//   - to: the necessary distance.
func (v vector) forDistance(from, to int32) vector {
	from, to = min(max(from, -128), 127), min(max(to, -128), 127)
	if from == 0 {
		return vector{} // Only damaged pictures have this distance.
	}
	reciprocal := (0x4000 + max(from, -from)>>1) / from
	factor := min(max((to*reciprocal+32)>>6, -4096), 4095)
	scale := func(c int32) int32 {
		c *= factor
		return (c + 127 + int32(boolean(c < 0))) >> 8
	}
	return vector{scale(v.x), scale(v.y)}.limited()
}

// These are the types of the motion of a block. The first two have one bit for each list of references.
const (
	listsNone    = 0
	listsFirst   = 1
	listsSecond  = 2
	listsBoth    = listsFirst | listsSecond
	listsCopy    = listsFirst | 4 // The vector refers to the current picture.
	listsPalette = 8
)

// motion is the motion of a block.
type motion struct {
	vectors    [2]vector // For each list of references.
	references [2]int8
	lists      uint8
	weight     uint8 // The index of the weights of the two predictions.
	isHalf     bool  // The positions between two samples use a smoother filter.
	isCombined bool  // The block also has an intra prediction.
}

// isSame tells if two motions have the same vectors and references.
//
// Parameters:
//   - o: the other motion, or nil.
func (m *motion) isSame(o *motion) bool {
	if o == nil || m.lists != o.lists {
		return false
	}
	for i := range m.vectors {
		if m.lists>>i&1 != 0 && (m.references[i] != o.references[i] || m.vectors[i] != o.vectors[i]) {
			return false
		}
	}
	return true
}

// mode returns the type of prediction of a block with the motion.
func (m *motion) mode() uint8 {
	switch m.lists {
	case listsNone:
		return modeIntra
	case listsCopy:
		return modeCopy
	case listsPalette:
		return modePalette
	}
	return modeInter
}

// affineMotion is a motion that is not a translation. The vectors of the corners give the vector of each part of the block.
type affineMotion struct {
	motion
	corners [2][3]vector
	model   int // The number of corners less 1. For a translation it is 0.
}

// prediction has the properties of the inter prediction of a block.
type prediction struct {
	affineMotion
	columns, rows int  // The number of parts of the block. Each part has its own vector.
	isMerged      bool // The motion comes from another block.
	isSubMerged   bool // The motion of each part comes from another block.
	isAffine      bool
	hasOffset     bool // The stream has an offset for the motion from another block.
	isSymmetric   bool // The differences of the two vectors are opposite.
	refines       bool // The decoder makes the vectors better.
	usesFlow      bool // The decoder uses the optical flow between the two predictions.

	isSplit   bool // Two parts with an oblique edge have different motions.
	partition int  // The position of the edge.
	halves    [2]motion

	usesSlopes [2]bool        // The vector also changes in each part, for the two lists.
	slopes     [2][2][16]int8 // The difference of the vector of each sample of a part: the two lists, and x and y.
}

// mostHistory is the largest number of motions in a history.
const mostHistory = 5

// history has the motions of the last blocks. The last one is the newest.
type history struct {
	motions [mostHistory]motion
	count   int
}

// add adds a motion. It removes an equal motion or the oldest one.
//
// Parameters:
//   - m: the motion.
//   - isSame: compares two motions.
func (h *history) add(m *motion, isSame func(a, b *motion) bool) {
	at := 0
	for at < h.count && !isSame(m, &h.motions[at]) {
		at++
	}
	switch {
	case at < h.count:
	case at == mostHistory:
		at = 0
	default:
		h.motions[at] = *m
		h.count++
		return
	}
	copy(h.motions[at:h.count], h.motions[at+1:h.count])
	h.motions[h.count-1] = *m
}

// motionAt returns the motion of the unit at a position.
//
// Parameters:
//   - x, y: the position in luma samples.
func (t *tree) motionAt(x, y int) *motion { return &t.motion[y>>unitBits*t.unitColumns+x>>unitBits] }

// storeMotion writes the motion of a part of the current block in the table.
//
// Parameters:
//   - r: the part.
//   - m: the motion.
func (t *tree) storeMotion(r *rectangle, m *motion) {
	eachRow(t.motion, t.unitColumns, r, unitBits, func(row []motion) {
		for i := range row {
			row[i] = *m
		}
	})
}

// storeIntraMotion writes that a block does not use other pictures.
//
// Parameters:
//   - lists: the type.
func (t *tree) storeIntraMotion(lists uint8) {
	t.storeMotion(&t.block.rectangle, &motion{lists: lists})
}

// shareMotion gives the motion of the current block to the subsequent pictures.
func (t *tree) shareMotion() {
	r := &t.block.rectangle
	start := r.y>>unitBits*t.unitColumns + r.x>>unitBits
	for range r.height >> unitBits {
		copy(t.picture.motion[start:][:r.width>>unitBits], t.motion[start:])
		start += t.unitColumns
	}
}

// readMotion reads the motion of the current block.
func (t *tree) readMotion() error {
	b := &t.block
	if c := t.picture.collocated; c != nil {
		c.motionRows.Wait(min(t.blockY+t.blockSize, c.layout.height))
	}
	b.isMerged = b.isSkipped || t.flag(contextMerge)
	b.columns, b.rows = 1, 1
	if b.mode == modeCopy {
		if err := t.readCopyVector(); err != nil {
			return err
		}
		if b.width*b.height > 16 {
			t.recent.add(t.motionAt(b.x, b.y), func(a, b *motion) bool { return a.vectors[0] == b.vectors[0] })
		}
		t.shareMotion()
		return nil
	}
	switch {
	case !b.isMerged:
		t.readPredictedMotion()
	default:
		b.isSubMerged = t.slice.picture.mostSubMerge > 0 && b.width >= 8 && b.height >= 8 &&
			t.flag(contextSubMerge+t.affineContext())
		if b.isSubMerged {
			index := 0
			if most := t.slice.picture.mostSubMerge; most > 1 {
				index = t.afterFlag(contextSubMergeNumber, most-1)
			}
			t.mergeParts(index)
		} else {
			t.readMergedMotion()
		}
	}
	if !b.isSplit && !b.isAffine && !b.isSubMerged {
		t.findRefinements()
		n := t.mergeBits
		if (b.x+b.width)>>n > b.x>>n && (b.y+b.height)>>n > b.y>>n {
			t.history.add(t.motionAt(b.x, b.y), (*motion).isSame)
		}
	}
	if !b.refines {
		t.shareMotion()
	}
	return nil
}

// affineContext returns the context for the elements that select a motion that is not a translation.
func (t *tree) affineContext() int {
	at := t.block.y>>t.cellBits*t.cellColumns + t.block.x>>t.cellBits
	context := 0
	if t.near.left {
		c := &t.cells[at-1]
		context = boolean(c.isSubMerged || c.isAffine)
	}
	if t.near.above {
		c := &t.cells[at-t.cellColumns]
		context += boolean(c.isSubMerged) + boolean(c.isAffine)
	}
	return context
}

// readPrecision reads the number of the lowest bits of a motion vector that are not in the stream.
//
// Parameters:
//   - isInStream: false if the precision has its default value.
func (t *tree) readPrecision(isInStream bool) uint {
	b := &t.block
	if !isInStream || b.mode != modeCopy && !t.flag(contextPrecision+boolean(b.isAffine)) {
		return 2
	}
	switch {
	case b.isAffine:
		return 4 * uint(t.symbol(contextPrecisionStep+2))
	case b.mode == modeCopy:
		return 4 + 2*uint(t.symbol(contextPrecisionStep+1))
	case !t.flag(contextPrecisionStep):
		return 3
	case !t.flag(contextPrecisionStep + 1):
		return 4
	}
	return 6
}

// readCopyVector reads the vector of a block that copies a part of the current picture.
func (t *tree) readCopyVector() error {
	b := &t.block
	b.lists = listsCopy
	v := &b.vectors[0]
	if b.isMerged {
		index := 0
		if t.mostCopyMerge > 1 {
			index = t.afterFlag(contextMergeNumber, t.mostCopyMerge-1)
		}
		*v = t.predictCopyVector(index)
	} else {
		difference := t.readDifference()
		index := 0
		if t.mostCopyMerge > 1 {
			index = t.symbol(contextPredictor)
		}
		precision := uint(4)
		if t.AMVREnabledFlag && difference != (vector{}) {
			precision = t.readPrecision(true)
		}
		*v = t.predictCopyVector(index).withPrecision(precision).add(difference.scaled(precision)).wrapped()
	}
	if (b.y+int(v.y>>4))&(t.blockSize-1)+b.height > t.blockSize {
		return invalid("vector to more than one coding tree block")
	}
	t.storeMotion(&b.rectangle, &b.motion)
	return nil
}

// predictCopyVector returns a candidate for the vector of a block that copies a part of the current picture.
//
// Parameters:
//   - index: the number of the candidate.
func (t *tree) predictCopyVector(index int) vector {
	var list [mostHistory + 2]vector
	count, near := 0, 0
	isLarge := t.block.width*t.block.height > 16
	if isLarge {
		a := t.newAdjacent(false)
		if m := t.motionOf(&a, nearLeft); m != nil {
			list[0] = m.vectors[0]
			count++
		}
		if m := t.motionOf(&a, nearAbove); m != nil && (count == 0 || list[0] != m.vectors[0]) {
			list[count] = m.vectors[0]
			count++
		}
		near = count
	}
	for i := t.recent.count - 1; i >= 0 && count <= index; i-- {
		v := t.recent.motions[i].vectors[0]
		if isLarge && i == t.recent.count-1 && (near > 0 && v == list[0] || near > 1 && v == list[1]) {
			continue
		}
		list[count] = v
		count++
	}
	if index < count {
		return list[index]
	}
	return vector{}
}

// readMergedMotion reads which other block supplies the motion of the current block.
func (t *tree) readMergedMotion() {
	b := &t.block
	isSmall := max(b.width, b.height) < mostBlock
	canCombine := t.CIIPEnabledFlag && !b.isSkipped && b.width*b.height >= 64
	canSplit := t.GPMEnabledFlag && t.slice.SliceType == sliceB && min(b.width, b.height) >= 8 &&
		b.width < 8*b.height && b.height < 8*b.width
	readIndex := func(count int) int {
		if count <= 1 {
			return 0
		}
		return t.afterFlag(contextMergeNumber, count-1)
	}
	index := 0
	var offset vector
	if isSmall && (canCombine || canSplit) && !t.flag(contextRegularMerge+boolean(!b.isSkipped)) {
		b.isCombined = canCombine
		if canCombine && canSplit {
			b.isCombined = t.flag(contextCombined)
		}
		if !b.isCombined {
			b.isSplit = true
			b.partition = t.number(6)
			first := readIndex(t.mostSplitMerge)
			second := 0
			if t.mostSplitMerge > 2 {
				second = readIndex(t.mostSplitMerge - 1)
			}
			t.mergeHalves(first, second)
			return
		}
		b.lumaMode, b.chromaMode = intraPlanar, intraPlanar
		index = readIndex(t.mostMerge)
	} else if b.hasOffset = t.MMVDEnabledFlag && t.flag(contextOffsetVector); b.hasOffset {
		if t.mostMerge > 1 {
			index = t.symbol(contextOffsetBase)
		}
		offset = t.readOffset()
	} else {
		index = readIndex(t.mostMerge)
	}
	var list [mostMerged]motion
	t.mergeMotion(&list, index)
	m := &b.motion
	*m = list[index]
	m.isCombined = b.isCombined
	if b.hasOffset {
		t.addOffset(m, offset)
	}
	if m.lists == listsBoth && b.width+b.height == 12 {
		m.lists, m.weight = listsFirst, 0
	}
	t.storeMotion(&b.rectangle, m)
}

// readOffset reads the offset for the motion from another block.
func (t *tree) readOffset() vector {
	shift := 2
	if t.slice.picture.MMVDFullpelOnlyFlag {
		shift = 4
	}
	distance := int32(1) << uint(t.afterFlag(contextOffsetDistance, 7)+shift)
	direction := t.number(2)
	if direction&1 != 0 {
		distance = -distance
	}
	if direction&2 != 0 {
		return vector{0, distance}
	}
	return vector{distance, 0}
}

// addOffset adds the offset from the stream to a motion. If the motion has two vectors, the offset applies to the more distant
// reference.
//
// Parameters:
//   - m: the motion.
//   - offset: the offset.
func (t *tree) addOffset(m *motion, offset vector) {
	if m.lists != listsBoth {
		v := &m.vectors[m.lists-listsFirst]
		*v = v.add(offset).limited()
		return
	}
	var offsets [2]vector
	var distances [2]int32
	isFar := false
	for i := range distances {
		r := t.reference(i, m)
		distances[i] = t.picture.order - r.order
		isFar = isFar || r.far
	}
	if distances[0] == distances[1] {
		offsets = [2]vector{offset, offset}
	} else {
		main := boolean(max(distances[0], -distances[0]) < max(distances[1], -distances[1]))
		other := 1 - main
		offsets[main], offsets[other] = offset, offset
		switch {
		case !isFar:
			offsets[other] = offset.forDistance(distances[main], distances[other])
		case (distances[0] > 0) != (distances[1] > 0):
			offsets[other] = vector{-offset.x, -offset.y}
		}
	}
	for i := range m.vectors {
		m.vectors[i] = m.vectors[i].add(offsets[i]).limited()
	}
}

// reference returns the reference of a motion in a list.
//
// Parameters:
//   - list: the list.
//   - m: the motion.
func (t *tree) reference(list int, m *motion) *reference {
	return &t.slice.references.lists[list][m.references[list]]
}

// readPredictedMotion reads the difference between the motion and its prediction.
func (t *tree) readPredictedMotion() {
	b, h := &t.block, t.slice.picture
	b.lists = t.readLists()
	if t.AffineEnabledFlag && min(b.width, b.height) >= 16 {
		b.isAffine = t.flag(contextAffine + t.affineContext())
		if b.isAffine {
			b.model = 1 + boolean(t.SixParamAffineEnabledFlag && t.flag(contextAffineSix))
		}
	}
	isBoth := b.lists == listsBoth
	b.isSymmetric = t.SMVDEnabledFlag && !h.MVDL1ZeroFlag && isBoth && !b.isAffine && t.slice.symmetric[0] >= 0 &&
		t.slice.symmetric[1] >= 0 && t.flag(contextSymmetric)
	var differences [2][3]vector
	var candidates [2]int
	hasDifference := false
	for i := range differences {
		if b.lists>>i&1 == 0 {
			continue
		}
		if count := t.slice.refsActive[i]; b.isSymmetric {
			b.references[i] = int8(t.slice.symmetric[i])
		} else if count > 1 {
			b.references[i] = int8(t.readReference(count))
		}
		if i == 0 || !isBoth || !h.MVDL1ZeroFlag {
			list := differences[i][:b.model+1]
			if i == 1 && b.isSymmetric {
				list[0] = vector{-differences[0][0].x, -differences[0][0].y}
			} else {
				list[0] = t.readDifference()
			}
			for j := 1; j < len(list); j++ {
				list[j] = t.readDifference().add(list[0])
			}
			for _, v := range list {
				hasDifference = hasDifference || v != vector{}
			}
		}
		candidates[i] = t.symbol(contextPredictor)
	}
	isInStream := t.AMVREnabledFlag
	if b.isAffine {
		isInStream = t.AffineAMVREnabledFlag
	}
	precision := t.readPrecision(isInStream && hasDifference)
	b.isHalf = precision == 3
	if t.BCWEnabledFlag && isBoth && b.width*b.height >= 256 && !t.hasWeights() {
		b.weight = uint8(t.afterFlag(contextWeight, 2+2*boolean(t.onlyPast())))
	}
	for i := range differences {
		if b.lists>>i&1 == 0 {
			continue
		}
		corners := b.corners[i][:b.model+1]
		if b.isAffine {
			t.predictCorners(corners, candidates[i], i, precision)
		} else {
			corners[0] = t.predictVector(candidates[i], i, precision)
		}
		for j := range corners {
			corners[j] = corners[j].add(differences[i][j].scaled(precision)).wrapped()
		}
		b.vectors[i] = corners[0]
	}
	if b.isAffine {
		t.storeAffine()
	} else {
		t.storeMotion(&b.rectangle, &b.motion)
	}
}

// readLists reads which lists of references the block uses.
func (t *tree) readLists() uint8 {
	b := &t.block
	if t.slice.SliceType != sliceB {
		return listsFirst
	}
	if b.width+b.height > 12 && t.flag(contextLists+7-(1+logarithm(b.width)+logarithm(b.height))>>1) {
		return listsBoth
	}
	return listsFirst + uint8(t.symbol(contextLists+5))
}

// hasWeights tells if the slice has weights for a reference of the current block.
func (t *tree) hasWeights() bool {
	b := &t.block
	for i := range b.references {
		if w := &t.slice.weights.lists[i][b.references[i]]; w.changesLuma || w.changesChroma {
			return true
		}
	}
	return false
}

// onlyPast tells if all references of the slice are before the current picture in the output sequence.
func (t *tree) onlyPast() bool {
	for i, count := range t.slice.refsActive {
		for j := range count {
			if t.slice.references.lists[i][j].order > t.picture.order {
				return false
			}
		}
	}
	return true
}

// findRefinements finds which methods the decoder uses to make the prediction from two pictures better.
func (t *tree) findRefinements() {
	b, h := &t.block, t.slice.picture
	if b.lists != listsBoth || b.isCombined || b.weight != 0 || min(b.width, b.height) < 8 || b.width*b.height < 128 {
		return
	}
	first, second := t.reference(0, &b.motion), t.reference(1, &b.motion)
	if order := t.picture.order; order-first.order != second.order-order || first.far || second.far || first.isScaled ||
		second.isScaled || t.hasWeights() {
		return
	}
	b.usesFlow = !h.BDOFDisabledFlag && !b.isSymmetric
	b.refines = !h.DMVRDisabledFlag && b.isMerged && !b.hasOffset
	if b.usesFlow || b.refines {
		b.columns, b.rows = max(1, b.width>>4), max(1, b.height>>4)
	}
}

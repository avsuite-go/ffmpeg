// The evaluation of the predictions from other pictures in the x265 encoder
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

// Ported to Go from encoder/search.cpp in x265 4.2, commit e444744c.

package x265

import "math"

const (
	maxSATD       = math.MaxUint32 // The cost of a prediction that the encoder cannot use.
	maxMotionCost = 1 << 28        // The cost of a vector that the encoder cannot use.
)

// mergeChoice is the best candidate that a prediction unit can copy.
type mergeChoice struct {
	fields [2]motionField
	dir    uint8
	index  int
	bits   uint32
}

// indexBits returns the number of bits for an index in the stream.
//
// Parameters:
//   - index: The index.
//   - count: The number of possible values.
func indexBits(index, count int) uint32 { return uint32(index + toInt(index < count-1)) }

// predictionBits has the number of bits for list 0, for list 1 and for the two lists in a B slice. The indexes are the
// direction of the shape, the prediction unit, and the lists of the prediction unit before it.
var predictionBits = [2][2][3][3]uint32{
	{{{0, 0, 3}}, {{5, 7, 7}, {7, 5, 7}, {6, 6, 6}}},
	{{{0, 2, 3}}, {{5, 7, 7}, {5, 5, 7}, {6, 6, 6}}},
}

// directionBitsOf returns the number of bits for list 0, for list 1 and for the two lists.
//
// Parameters:
//   - shape: The shape of the prediction units.
//   - isP: True for a P slice.
//   - pu: The number of the prediction unit.
//   - last: The lists of the prediction unit before it: 0, 1, or 2 for the two lists.
func directionBitsOf(shape int, isP bool, pu, last int) [3]uint32 {
	switch {
	case shape == size2Nx2N || shape == sizeNxN:
		if isP {
			return [3]uint32{1, 3, 5}
		}
		return [3]uint32{3, 3, 5}
	case isP:
		return [3]uint32{3, 0, 0}
	}
	vertical := shape == sizeNx2N || shape == sizenLx2N || shape == sizenRx2N
	return predictionBits[toInt(vertical)][pu][last]
}

// blockDifference returns the sum of the transformed differences between the source block and a prediction.
//
// Parameters:
//   - b: The prediction.
//   - part: The position of the prediction unit.
func (m *motionSearch[P]) blockDifference(b *block[P], part int) uint32 {
	sum := m.difference(b.from(0, part), b.size, true)
	if m.chroma {
		for i := 1; i < 3; i++ {
			w, h := b.area(i, m.width, m.height)
			sum += fastest[P]().satd(m.source.planes[i], m.source.strides[i], b.from(i, part), b.strides[i], w, h)
		}
	}
	return uint32(sum)
}

// setVectors sets the motion of a full prediction unit.
//
// Parameters:
//   - u: The prediction unit.
//   - pu: The number of the prediction unit.
//   - dir: The lists that the prediction unit uses.
//   - fields: The vectors and the references.
func (c *cuData) setVectors(u *region, pu int, dir uint8, fields *[2]motionField) {
	setPart(c, c.interDir, dir, u.part, pu)
	for list, f := range fields {
		setPart(c, c.mv[list], f.mv, u.part, pu)
		setPart(c, c.ref[list], int8(f.ref), u.part, pu)
	}
}

// fieldDifference returns the sum of the transformed differences for the prediction with two vectors. It changes the motion
// of the first unit of the prediction unit.
//
// Parameters:
//   - c: The coding unit.
//   - u: The prediction unit.
//   - fields: The vectors and the references.
func (s *searcher[P]) fieldDifference(c *cuData, u *region, fields *[2]motionField) uint32 {
	for list, f := range fields {
		c.mv[list][u.part], c.ref[list][u.part] = f.mv, int8(f.ref)
	}
	b := s.layers[c.depth[0]].tempPrediction
	s.predictInter(c, *u, b, true, s.motion.chroma)
	return s.motion.blockDifference(b, u.part)
}

// isVectorReady returns false if a vector uses pixels of a reference that can be incomplete.
//
// Parameters:
//   - c: The coding unit.
//   - fields: The vectors.
func (s *searcher[P]) isVectorReady(c *cuData, fields *[2]motionField) bool {
	if !s.parallel {
		return true
	}
	a, b := fields[0].mv.y, fields[1].mv.y
	if s.params.Slices > 1 && (c.firstRow && (a < 2*4 || b < 2*4) || c.lastRow && (a > -3*4 || b > -3*4)) {
		return false
	}
	return int(max(a, b)) < (s.params.SearchRange+1)*4
}

// selectMerge finds the best candidate that a prediction unit can copy. It returns the cost.
//
// Parameters:
//   - c: The coding unit.
//   - u: The prediction unit.
//   - pu: The number of the prediction unit.
//   - best: The output. It does not change if there is no candidate with a cost.
func (s *searcher[P]) selectMerge(c *cuData, u *region, pu int, best *mergeChoice) uint32 {
	var list mergeList
	c.mergeCandidates(u.part, pu, &list)
	restricted, lowest := c.isBipredRestricted(), uint32(maxSATD)
	for i := range list.count {
		if restricted && list.dirs[i] == 3 {
			list.dirs[i], list.fields[i][1].ref = 1, -1
		}
	}
	for i := range list.count {
		if !s.isVectorReady(c, &list.fields[i]) {
			continue
		}
		bits := indexBits(i, list.count)
		if cost := s.fieldDifference(c, u, &list.fields[i]) + s.rates.bitsCost(bits); cost < lowest {
			lowest, best.index, best.bits = cost, i, bits
		}
	}
	best.fields, best.dir = list.fields[best.index], list.dirs[best.index]
	return lowest
}

// lowVector returns the vector that the lookahead found for the center of a prediction unit, or 0.
//
// Parameters:
//   - u: The prediction unit.
//   - list, ref: The reference.
func (s *searcher[P]) lowVector(u *region, list, ref int) vector {
	distance, low := abs(s.slice.order-s.slice.orders[list][ref]), &s.frame.low
	if distance > s.params.BFrames+1 || !low.searched[list][distance] {
		return vector{}
	}
	x, y := (u.x+u.width/2)>>4, (u.y+u.height/2)>>4
	return low.vectors[list][distance][y*low.columns+x].shl(1)
}

// selectPrediction selects the better of two predictions for a vector. It returns the number of the prediction.
//
// Parameters:
//   - c: The coding unit.
//   - u: The prediction unit.
//   - predicted: The predictions.
//   - list, ref: The reference.
func (s *searcher[P]) selectPrediction(c *cuData, u *region, predicted *[2]vector, list, ref int) int {
	if predicted[0] == predicted[1] {
		return 0
	}
	var costs [2]int
	b := s.layers[c.depth[0]].tempPrediction
	for i, mv := range predicted {
		if s.parallel {
			costs[i] = maxMotionCost
			if int(mv.y) >= (s.params.SearchRange+1)*4 || s.params.Slices > 1 && (mv.y < s.lowestY || mv.y > s.highestY) {
				continue
			}
		}
		s.compensate(b, 0, s.references[list][ref].recon, *u, c.clipVector(mv))
		costs[i] = s.motion.difference(b.from(0, u.part), b.size, false)
	}
	return toInt(costs[0] > costs[1])
}

// searchRange returns the smallest and the largest vector for a search, in full pixels.
//
// Parameters:
//   - c: The coding unit.
//   - center: The vector at the center of the range, in quarters of a pixel.
//   - distance: The largest distance from the center, in full pixels.
func (s *searcher[P]) searchRange(c *cuData, center vector, distance int) (low, high vector) {
	d := vector{int32(distance) << 2, int32(distance) << 2}
	low, high = c.clipVector(center.sub(d)), c.clipVector(center.add(d))
	if s.params.IntraRefresh && s.slice.kind == sliceP {
		// Do not use the area of the reference that does not have the periodic refresh.
		if end := s.slice.references[0][0].refreshEnd; c.x/s.params.MaxCUSize < c.data.refreshStart && end < s.slice.sps.cusInWidth {
			safe := int32(end*s.params.MaxCUSize-3-c.x) * 4
			low.x, high.x = min(low.x, safe), min(high.x, safe)
		}
	}
	if s.params.Slices > 1 && s.parallel {
		low.y, high.y = max(low.y, s.lowestY), min(high.y, s.highestY)
	}
	const longest = 1<<15 - 1
	low = vector{max(low.x, -longest), max(low.y, -longest)}.shr(2)
	high = vector{min(high.x, longest), min(high.y, longest)}.shr(2)
	low.y, high.y = min(low.y, int32(s.reach)), min(high.y, int32(s.reach))
	high.y = max(high.y, low.y)
	return low, high
}

// improvePrediction selects the other prediction of a vector if the vector then uses fewer bits.
//
// Parameters:
//   - m: The result of the search.
//   - predicted: The predictions.
func (s *searcher[P]) improvePrediction(m *motion, predicted *[2]vector) {
	change := bitsOfVector(m.mv, predicted[m.index^1]) - bitsOfVector(m.mv, predicted[m.index])
	if change < 0 {
		m.index ^= 1
		before := m.bits
		m.bits += uint32(change)
		m.cost += s.rates.bitsCost(m.bits) - s.rates.bitsCost(before)
	}
	m.predicted = predicted[m.index]
}

// searchReference finds the best vector of a prediction unit for one reference.
//
// Parameters:
//   - m: The mode.
//   - u: The prediction unit.
//   - list, ref: The reference.
func (s *searcher[P]) searchReference(m *mode[P], u *region, list, ref int) (result motion) {
	c := m.cu
	predicted := &m.predicted[list][ref]
	var more [maxNeighbors*2 + 1]vector
	var count int
	*predicted, count = c.predictVector(&m.near, list, ref, &more)
	result.index, result.ref = s.selectPrediction(c, u, predicted, list, ref), ref
	start := predicted[result.index]
	if low := s.lowVector(u, list, ref); !low.isZero() {
		more[count] = low
		count++
	}
	low, high := s.searchRange(c, start, s.params.SearchRange)
	s.motion.setReference(&s.references[list][ref])
	mv, difference := s.motion.search(low, high, start, more[:count], s.params.SearchRange, s.params.Slices)
	result.mv, result.vectorCost = mv, uint32(s.motion.vectorCost(mv))
	result.bits = s.directionBits[list] + 1 + indexBits(ref, s.slice.count[list]) + uint32(bitsOfVector(mv, start))
	result.cost = uint32(difference) - result.vectorCost + s.rates.bitsCost(result.bits)
	s.improvePrediction(&result, predicted)
	return result
}

// zeroRange returns the range of the predictions for which a prediction from two lists without motion is possible.
//
// Parameters:
//   - c: The coding unit.
func (s *searcher[P]) zeroRange(c *cuData) (low, high vector) {
	low, high = s.searchRange(c, vector{}, max(s.params.Width, s.params.Height))
	high.y += 2 // There are more pixels for the search between the pixels.
	return low.shl(2), high.shl(2)
}

// canTryZero returns true if the encoder can examine a prediction from two lists without motion.
//
// Parameters:
//   - c: The coding unit.
//   - pair: The vectors of the two lists.
func (s *searcher[P]) canTryZero(c *cuData, pair *[2]motion) bool {
	if pair[0].mv.isZero() && pair[1].mv.isZero() {
		return false
	}
	low, high := s.zeroRange(c)
	return pair[0].predicted.inRange(low, high) && pair[1].predicted.inRange(low, high)
}

// zeroDifference returns the sum of the transformed differences for the mean of the blocks without motion in two pictures.
//
// Parameters:
//   - b: The buffer for the prediction.
//   - u: The prediction unit.
//   - pair: The references.
func (s *searcher[P]) zeroDifference(b *block[P], u *region, pair *[2]motion) uint32 {
	p0, p1 := s.references[0][pair[0].ref].planes[0], s.references[1][pair[1].ref].planes[0]
	to := b.from(0, u.part)
	fastest[P]().mean(to, b.size, p0.pix[p0.at(u.x, u.y):], p0.stride, p1.pix[p1.at(u.x, u.y):], p1.stride, u.width, u.height)
	return uint32(s.motion.difference(to, b.size, true))
}

// zeroPair changes the vectors of two lists to 0 and calculates the cost.
//
// Parameters:
//   - m: The mode.
//   - pair: The vectors.
//   - difference: The sum of the transformed differences.
func (s *searcher[P]) zeroPair(m *mode[P], pair *[2]motion, difference uint32) (zero [2]motion, cost uint32) {
	zero, cost = *pair, difference
	for list := range zero {
		z := &zero[list]
		z.bits += uint32(bitsOfVector(vector{}, z.predicted) - bitsOfVector(z.mv, z.predicted))
		z.mv = vector{}
		cost += s.rates.bitsCost(z.bits)
	}
	for list := range zero {
		z := &zero[list]
		z.cost = cost
		s.improvePrediction(z, &m.predicted[list][z.ref])
		cost = z.cost
	}
	return zero, cost
}

// searchPair finds a prediction from the two lists. It returns the vectors, the cost and the number of bits.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - u: The prediction unit.
//   - best: The best vectors for each list.
func (s *searcher[P]) searchPair(m *mode[P], g *geometry, u *region, best *[2]motion) (pair [2]motion, cost, bits uint32) {
	c, layer := m.cu, &s.layers[g.depth]
	pair = *best
	difference := func(pair *[2]motion) uint32 {
		return s.fieldDifference(c, u, &[2]motionField{{pair[0].mv, pair[0].ref}, {pair[1].mv, pair[1].ref}})
	}
	if s.motion.chroma {
		cost = difference(&pair)
	} else {
		one := &layer.unidirectional
		for list := range one {
			s.compensate(one[list], 0, s.references[list][pair[list].ref].recon, *u, pair[list].mv)
		}
		to := layer.tempPrediction
		fastest[P]().mean(to.from(0, u.part), to.size, one[0].from(0, u.part), to.size, one[1].from(0, u.part), to.size, u.width, u.height)
		cost = uint32(s.motion.difference(to.from(0, u.part), to.size, true))
	}
	direction := s.directionBits[2] - s.directionBits[0] - s.directionBits[1]
	bits = best[0].bits + best[1].bits + direction
	cost += s.rates.bitsCost(bits)
	if !s.canTryZero(c, best) {
		return pair, cost, bits
	}
	zero := *best
	zero[0].mv, zero[1].mv = vector{}, vector{}
	var d uint32
	if s.motion.chroma {
		d = difference(&zero)
	} else {
		d = s.zeroDifference(layer.tempPrediction, u, best)
	}
	if zero, zeroCost := s.zeroPair(m, best, d); zeroCost < cost {
		return zero, zeroCost, zero[0].bits + zero[1].bits + direction
	}
	return pair, cost, bits
}

// searchInter finds the best motion for each prediction unit of a mode, and makes the prediction.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - chroma: True to make the prediction of the color planes.
//   - masks: The references that the search uses for each prediction unit. The bits for list 1 start at bit 16. The value 0
//     is for all references.
func (s *searcher[P]) searchInter(m *mode[P], g *geometry, chroma bool, masks [2]uint32) {
	c, last := m.cu, 0
	count, lists := c.partsInter(0), 1+toInt(s.slice.isB())
	var merge mergeChoice
	for pu := range count {
		u, best := c.regionOf(pu), &m.best[pu]
		s.motion.setSource(m.source, u, s.params.Search, s.params.Subpel, chroma)
		mergeCost := uint32(maxSATD)
		if count > 1 {
			mergeCost = s.selectMerge(c, &u, pu, &merge)
		}
		best[0], best[1] = motion{ref: -1, cost: maxSATD}, motion{ref: -1, cost: maxSATD}
		s.directionBits = directionBitsOf(int(c.shape[0]), lists == 1, pu, last)
		c.neighbors(pu, u.part, &m.near)
		mask := masks[pu]
		if mask == 0 {
			mask = math.MaxUint32
		}
		for list := range lists {
			for ref := range s.slice.count[list] {
				if mask>>ref&1 == 0 {
					continue
				}
				if result := s.searchReference(m, &u, list, ref); result.cost < best[list].cost {
					best[list] = result
				}
			}
			mask >>= 16
		}
		var pair [2]motion
		pairCost, pairBits := uint32(maxSATD), uint32(0)
		if lists == 2 && !c.isBipredRestricted() && c.shape[0] != size2Nx2N && best[0].cost != maxSATD && best[1].cost != maxSATD {
			pair, pairCost, pairBits = s.searchPair(m, g, &u, best)
		}
		if mergeCost < min(pairCost, best[0].cost, best[1].cost) {
			c.merge[u.part], c.mvpIndex[0][u.part] = 1, uint8(merge.index)
			c.setVectors(&u, pu, merge.dir, &merge.fields)
			m.sa8dBits += merge.bits
		} else {
			c.merge[u.part] = 0
			bits, dir, fields := pairBits, uint8(3), [2]motionField{{ref: -1}, {ref: -1}}
			if last = 2; pairCost >= min(best[0].cost, best[1].cost) {
				last = toInt(best[0].cost > best[1].cost)
				pair, bits, dir = *best, best[last].bits, uint8(1+last)
			}
			for list := range fields {
				if p := &pair[list]; dir>>list&1 != 0 {
					fields[list] = motionField{p.mv, p.ref}
					c.mvd[list][u.part], c.mvpIndex[list][u.part] = p.mv.sub(p.predicted), uint8(p.index)
				}
			}
			c.setVectors(&u, pu, dir, &fields)
			m.sa8dBits += bits
		}
		s.predictInter(c, u, m.prediction, true, chroma)
	}
}

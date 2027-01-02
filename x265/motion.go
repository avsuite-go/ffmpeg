// The search of vectors in the x265 encoder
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

// Ported to Go from encoder/motion.cpp, encoder/bitcost.cpp and common/lowres.h in x265 4.2, commit e444744c.

package x265

// refinement tells how much work the search at the positions between the pixels does.
type refinement struct {
	halfSteps, halfDirections       int
	quarterSteps, quarterDirections int
	hadamard                        bool // The search at half positions uses a transform of the differences.
}

// refinements has the work for each level of the option "subme".
var refinements = [8]refinement{
	{1, 4, 0, 4, false}, {1, 4, 1, 4, false}, {1, 4, 1, 4, true}, {2, 4, 1, 4, true},
	{2, 4, 2, 4, true}, {1, 8, 1, 8, true}, {2, 8, 1, 8, true}, {2, 8, 2, 8, true},
}

// halfIterations returns the number of pixels that a vector can change after the search at full positions.
//
// Parameters:
//   - subpel: The level of the option "subme".
func halfIterations(subpel int) int {
	return refinements[subpel].halfSteps + refinements[subpel].quarterSteps/2
}

// square has the eight positions around a position. The position 0 is the center.
var square = [9]vector{{0, 0}, {0, -1}, {0, 1}, {-1, 0}, {1, 0}, {-1, -1}, {-1, 1}, {1, -1}, {1, 1}}

// hexagon has the positions of a hexagon. The first positions occur again at the end to make a ring.
var hexagon = [8]vector{{-1, -2}, {-2, 0}, {-1, 2}, {1, 2}, {2, 0}, {1, -2}, {-1, -2}, {-2, 0}}

// hexagonGrid has the 16 positions for each step of the uneven search.
var hexagonGrid = [16]vector{
	{0, -4}, {0, 4}, {-2, -3}, {2, -3}, {-4, -2}, {4, -2}, {-4, -1}, {4, -1},
	{-4, 0}, {4, 0}, {-4, 1}, {4, 1}, {-4, 2}, {4, 2}, {-2, 3}, {2, 3},
}

// starPoint is a position in a pattern of the star search.
type starPoint struct {
	offset vector
	point  int  // The number of the direction, or 0.
	half   bool // The point is at half the distance.
}

// starNear, starMiddle and starFar are the patterns of the star search. The offsets of starMiddle are halves of the distance,
// and the offsets of starFar are quarters of the distance.
var (
	starNear = []starPoint{
		{offset: vector{0, -1}, point: 2}, {offset: vector{-1, 0}, point: 4},
		{offset: vector{1, 0}, point: 5}, {offset: vector{0, 1}, point: 7},
	}
	starMiddle = []starPoint{
		{offset: vector{0, -2}, point: 2}, {vector{-1, -1}, 1, true}, {vector{1, -1}, 3, true}, {offset: vector{-2, 0}, point: 4},
		{offset: vector{2, 0}, point: 5}, {vector{-1, 1}, 6, true}, {vector{1, 1}, 8, true}, {offset: vector{0, 2}, point: 7},
	}
	starFar = func() (points []starPoint) {
		add := func(offsets ...vector) {
			for _, o := range offsets {
				points = append(points, starPoint{offset: o})
			}
		}
		add(vector{0, -4}, vector{-4, 0}, vector{4, 0}, vector{0, 4})
		for i := int32(1); i < 4; i++ {
			add(vector{-i, i - 4}, vector{i, i - 4}, vector{-i, 4 - i}, vector{i, 4 - i})
		}
		return points
	}()
)

// starMissing has the two positions near each point of starMiddle that the pattern does not examine.
var starMissing = [9][2]vector{
	1: {{-1, 0}, {0, -1}}, 2: {{-1, -1}, {1, -1}}, 3: {{-1, 0}, {1, 0}}, 4: {{-1, 1}, {-1, -1}},
	5: {{1, -1}, {1, 1}}, 6: {{-1, 0}, {0, 1}}, 7: {{-1, 1}, {1, 1}}, 8: {{1, 0}, {0, 1}},
}

// motionSearch finds the vector for a block. It is for the analysis and also for the lookahead.
type motionSearch[P sample] struct {
	source        *block[P] // A copy of the source block. Its first pixel is at the position 0.
	width, height int
	at            int  // The position of the block in the plane of the reference.
	x, y          int  // The position of the block in the picture, in pixels.
	method        int  // Refer to searchDiamond.
	subpel        int  // The level of the option "subme".
	chroma        bool // The refinement also uses the color planes.
	depth         int

	// These are the values for the current reference.
	planes [3]*plane[P]
	low    *[4]plane[P] // The four planes with half positions, if the search is for the lookahead.

	costs     []uint16 // The costs of the differences for the quantizer. Refer to costTables.vectorCosts.
	predicted vector
	low0      vector // The smallest and the largest vector, in full pixels.
	high0     vector
	best      vector
	bestCost  int
	point     int // The last direction and distance of the star search.
	distance  int
	memory    interpolationMemory
	pixels    [maxCUSize * maxCUSize]P

	places, results [4]int // The parameters of the function sadMany.
}

// initialize allocates the buffers.
//
// Parameters:
//   - format: The format of the color planes.
//   - depth: The number of bits of a pixel.
func (m *motionSearch[P]) initialize(format, depth int) {
	m.source, m.depth = newBlock[P](maxCUSize, format), depth
}

// setQP selects the costs for a quantizer.
//
// Parameters:
//   - tables: The costs for all quantizers.
//   - qp: The quantizer.
func (m *motionSearch[P]) setQP(tables *costTables, qp int) { m.costs = tables.vectorCosts(qp) }

// setLowSource selects a block of the picture of half the size.
//
// Parameters:
//   - source: The plane with the block.
//   - x, y: The position of the block.
//   - method, subpel: The method of the search and the level of the refinement.
func (m *motionSearch[P]) setLowSource(source *plane[P], x, y, method, subpel int) {
	m.width, m.height, m.at = lowResCUSize, lowResCUSize, source.at(x, y)
	m.method, m.subpel, m.chroma = method, subpel, false
	copyBlock(m.source.planes[0], maxCUSize, source.pix[m.at:], source.stride, lowResCUSize, lowResCUSize)
}

// setSource selects a prediction unit.
//
// Parameters:
//   - source: The coding unit.
//   - u: The prediction unit.
//   - method, subpel: The method of the search and the level of the refinement.
//   - chroma: True if the refinement can use the color planes.
func (m *motionSearch[P]) setSource(source *block[P], u region, method, subpel int, chroma bool) {
	m.width, m.height, m.x, m.y, m.low = u.width, u.height, u.x, u.y, nil
	m.method, m.subpel = method, subpel
	wc, hc := source.area(1, u.width, u.height)
	m.chroma = chroma && subpel > 2 && source.count > 1 && (wc|hc)&3 == 0
	count := 1
	if m.chroma {
		count = 3
	}
	for i := range count {
		w, h := source.area(i, u.width, u.height)
		copyBlock(m.source.planes[i], m.source.strides[i], source.from(i, u.part), source.strides[i], w, h)
	}
}

// setReference selects the picture for the next search.
//
// Parameters:
//   - r: The reference.
func (m *motionSearch[P]) setReference(r *reference[P]) {
	m.planes, m.low = r.planes, nil
	m.at = r.planes[0].at(m.x, m.y)
}

// setLowReference selects a picture of half the size for the next search.
//
// Parameters:
//   - planes: The picture and its half positions.
func (m *motionSearch[P]) setLowReference(planes *[4]plane[P]) {
	m.planes[0], m.low = &planes[0], planes
}

// setPrediction sets the vector from which the differences start.
//
// Parameters:
//   - mv: The prediction, in quarters of a pixel.
func (m *motionSearch[P]) setPrediction(mv vector) { m.predicted = mv }

// vectorCost returns the cost of the difference between a vector and its prediction.
//
// Parameters:
//   - mv: The vector, in quarters of a pixel.
func (m *motionSearch[P]) vectorCost(mv vector) int {
	return int(m.costs[vectorCenter+mv.x-m.predicted.x] + m.costs[vectorCenter+mv.y-m.predicted.y])
}

// difference returns the difference between the source block and a different block.
//
// Parameters:
//   - other, stride: The other block and the distance between its rows.
//   - hadamard: True for the sum of the transformed differences, false for the sum of the absolute differences.
func (m *motionSearch[P]) difference(other []P, stride int, hadamard bool) int {
	if hadamard {
		return fastest[P]().satd(m.source.planes[0], maxCUSize, other, stride, m.width, m.height)
	}
	return fastest[P]().sad(m.source.planes[0], maxCUSize, other, stride, m.width, m.height)
}

// fullDifference returns the difference for a vector in full pixels, without the cost of the vector.
//
// Parameters:
//   - mv: The vector.
func (m *motionSearch[P]) fullDifference(mv vector) int {
	p := m.planes[0]
	return m.difference(p.pix[m.at+int(mv.y)*p.stride+int(mv.x):], p.stride, false)
}

// fullCost returns the difference and the cost for a vector in full pixels.
//
// Parameters:
//   - mv: The vector.
func (m *motionSearch[P]) fullCost(mv vector) int {
	return m.fullDifference(mv) + m.vectorCost(mv.toQuarter())
}

// fullCosts returns the costs of up to four vectors in full pixels.
//
// Parameters:
//   - origin: The position from which the offsets start.
//   - offsets: The vectors.
func (m *motionSearch[P]) fullCosts(origin vector, offsets []vector) (costs [4]int) {
	p := m.planes[0]
	base := m.at + int(origin.y)*p.stride + int(origin.x)
	for i, o := range offsets {
		m.places[i] = base + int(o.y)*p.stride + int(o.x)
	}
	fastest[P]().sadMany(m.source.planes[0], p.pix, p.stride, &m.places, len(offsets), m.width, m.height, &m.results)
	costs = m.results
	for i, o := range offsets {
		costs[i] += m.vectorCost(origin.add(o).toQuarter())
	}
	return costs
}

// try compares a vector in full pixels with the best one.
//
// Parameters:
//   - mv: The vector.
func (m *motionSearch[P]) try(mv vector) {
	if cost := m.fullCost(mv); cost < m.bestCost {
		m.bestCost, m.best = cost, mv
	}
}

// rowInRange returns true if the vertical part of a vector in full pixels is in the range of the search.
//
// Parameters:
//   - y: The vertical part.
func (m *motionSearch[P]) rowInRange(y int32) bool { return y >= m.low0.y && y <= m.high0.y }

// tryAround compares vectors in full pixels with the best one.
//
// Parameters:
//   - origin: The position from which the offsets start.
//   - offsets: The vectors. Their number is a multiple of 4.
func (m *motionSearch[P]) tryAround(origin vector, offsets ...vector) {
	for ; len(offsets) >= 4; offsets = offsets[4:] {
		costs := m.fullCosts(origin, offsets[:4])
		for i, o := range offsets[:4] {
			if mv := origin.add(o); m.rowInRange(mv.y) && costs[i] < m.bestCost {
				m.bestCost, m.best = costs[i], mv
			}
		}
	}
}

// step finds the best of a number of positions around the best vector, without a change of the vector. It returns the index of
// the position, or -1.
//
// Parameters:
//   - offsets: The positions.
func (m *motionSearch[P]) step(offsets []vector) int {
	found, n := -1, 4
	if len(offsets)%3 == 0 {
		n = 3
	}
	for first := 0; first < len(offsets); first += n {
		costs := m.fullCosts(m.best, offsets[first:first+n])
		for i, o := range offsets[first : first+n] {
			// A position in the same row as the best vector is not out of the range.
			if (o.y == 0 && n == 4 || m.rowInRange(m.best.y+o.y)) && costs[i] < m.bestCost {
				m.bestCost, found = costs[i], first+i
			}
		}
	}
	return found
}

// refineSquare examines the eight positions around the best vector.
func (m *motionSearch[P]) refineSquare() {
	if i := m.step(square[1:]); i >= 0 {
		m.best = m.best.add(square[i+1])
	}
}

// searchDiamondShape moves the best vector to an adjacent position until no position is better.
//
// Parameters:
//   - distance: The largest number of steps.
func (m *motionSearch[P]) searchDiamondShape(distance int) {
	for {
		i := m.step(square[1:5])
		if i < 0 {
			return
		}
		m.best = m.best.add(square[i+1])
		if distance--; distance == 0 || !m.best.inRange(m.low0, m.high0) {
			return
		}
	}
}

// searchHexagonShape moves the best vector on a hexagon until no position is better.
//
// Parameters:
//   - distance: The largest distance, in pixels.
func (m *motionSearch[P]) searchHexagonShape(distance int) {
	// The first positions are in the order of hexagon[1:7].
	if direction := m.step(hexagon[1:7]); direction >= 0 {
		m.best = m.best.add(hexagon[direction+1])
		for i := distance>>1 - 1; i > 0 && m.best.inRange(m.low0, m.high0); i-- {
			// Three of the positions are new.
			next := m.step(hexagon[direction : direction+3])
			if next < 0 {
				break
			}
			direction = (direction + next + 5) % 6
			m.best = m.best.add(hexagon[direction+1])
		}
	}
	m.refineSquare()
}

// allowed returns true if a move does not go over the limit in its direction.
//
// Parameters:
//   - origin: The start position.
//   - move: The move.
func (m *motionSearch[P]) allowed(origin, move vector) bool {
	x, y := origin.x+move.x, origin.y+move.y
	return !(move.x < 0 && x < m.low0.x || move.x > 0 && x > m.high0.x || move.y < 0 && y < m.low0.y || move.y > 0 && y > m.high0.y)
}

// tryStar compares the points of a pattern with the best vector.
//
// Parameters:
//   - origin: The center of the pattern.
//   - points: The pattern.
//   - unit: The factor for the offsets of the pattern.
//   - distance: The distance of the pattern.
func (m *motionSearch[P]) tryStar(origin vector, points []starPoint, unit int32, distance int) {
	var moves [4]vector
	var chosen [4]*starPoint
	n := 0
	for i := range points {
		p := &points[i]
		if move := (vector{p.offset.x * unit, p.offset.y * unit}); m.allowed(origin, move) {
			moves[n], chosen[n] = move, p
			n++
		}
		if n == 0 || n < 4 && i < len(points)-1 {
			continue
		}
		costs := m.fullCosts(origin, moves[:n])
		for k := range n {
			if costs[k] < m.bestCost {
				m.bestCost, m.best, m.point, m.distance = costs[k], origin.add(moves[k]), chosen[k].point, distance
				if chosen[k].half {
					m.distance = distance >> 1
				}
			}
		}
		n = 0
	}
}

// starPattern examines patterns with larger and larger distances around the best vector.
//
// Parameters:
//   - patience: The number of patterns without a better vector that stops the search.
//   - distance: The largest distance, in pixels.
func (m *motionSearch[P]) starPattern(patience, distance int) {
	origin, rounds := m.best, 0
	for d := 1; d <= 8 || d <= distance; d <<= 1 {
		before := m.bestCost
		switch {
		case d == 1:
			m.tryStar(origin, starNear, 1, d)
		case d <= 8:
			m.tryStar(origin, starMiddle, int32(d>>1), d)
		default:
			m.tryStar(origin, starFar, int32(d>>2), d)
		}
		if m.bestCost < before {
			rounds = 0
		} else if rounds++; rounds >= patience {
			return
		}
	}
}

// tryMissing examines the two positions near the best vector that the pattern of the star search does not have.
func (m *motionSearch[P]) tryMissing() {
	best := m.best
	for _, o := range starMissing[m.point] {
		if mv := best.add(o); mv.inRange(m.low0, m.high0) {
			m.try(mv)
		}
	}
}

// searchStarShape does the star search.
//
// Parameters:
//   - distance: The largest distance, in pixels.
func (m *motionSearch[P]) searchStarShape(distance int) {
	m.point, m.distance = 0, 0
	m.starPattern(3, distance)
	if m.distance == 1 {
		if m.point == 0 {
			return
		}
		before := m.bestCost
		if m.tryMissing(); m.bestCost == before {
			return
		}
	}
	if m.distance > 5 {
		m.searchRaster()
	}
	for m.distance > 0 {
		m.point, m.distance = 0, 0
		m.starPattern(32, distance)
		if m.distance == 1 {
			if m.point != 0 {
				m.tryMissing()
			}
			return
		}
	}
}

// searchRaster examines each fifth position of the range.
func (m *motionSearch[P]) searchRaster() {
	const step = 5
	offsets := [4]vector{{}, {step, 0}, {2 * step, 0}, {3 * step, 0}}
	for y := m.low0.y; y <= m.high0.y; y += step {
		x := m.low0.x
		for ; x+3*step <= m.high0.x; x += 4 * step {
			origin := vector{x, y}
			costs := m.fullCosts(origin, offsets[:])
			// The original encoder uses a vector that is two times too large for the cost of the last position.
			last := origin.add(offsets[3])
			costs[3] += m.vectorCost(last.shl(3)) - m.vectorCost(last.toQuarter())
			for i, cost := range costs {
				if cost < m.bestCost {
					m.bestCost, m.best = cost, origin.add(offsets[i])
				}
			}
		}
		for ; x <= m.high0.x; x += step {
			m.try(vector{x, y})
		}
	}
}

// searchAll examines all positions of the range.
func (m *motionSearch[P]) searchAll() {
	offsets := [4]vector{{}, {1, 0}, {2, 0}, {3, 0}}
	for y := m.low0.y; y <= m.high0.y; y++ {
		x := m.low0.x
		for ; x+3 <= m.high0.x; x += 4 {
			m.tryAround(vector{x, y}, offsets[:]...)
		}
		for ; x <= m.high0.x; x++ {
			m.try(vector{x, y})
		}
	}
}

// searchCross examines positions on a horizontal line and a vertical line.
//
// Parameters:
//   - origin: The center.
//   - start: The distance of the first position.
//   - width, height: The largest distances.
func (m *motionSearch[P]) searchCross(origin vector, start, width, height int32) {
	line := func(unit vector, limit, before, after int32) {
		scaled := func(n int32) vector { return vector{unit.x * n, unit.y * n} }
		i := start
		if limit <= min(after, before) {
			for ; i < limit-2; i += 4 {
				m.tryAround(origin, scaled(i), scaled(-i), scaled(i+2), scaled(-i-2))
			}
		}
		for ; i < limit; i += 2 {
			if i <= after {
				m.try(origin.add(scaled(i)))
			}
			if i <= before {
				m.try(origin.add(scaled(-i)))
			}
		}
	}
	line(vector{1, 0}, width, origin.x-m.low0.x, m.high0.x-origin.x)
	line(vector{0, 1}, height, origin.y-m.low0.y, m.high0.y-origin.y)
}

// isCostBelow returns true if the best cost is small for the size of the block.
//
// Parameters:
//   - limit: The limit for a block of 16x16 pixels.
func (m *motionSearch[P]) isCostBelow(limit int) bool {
	return m.bestCost < limit>>4*(m.height*m.height>>4)
}

// rangeFactors has the factors for the distance of the uneven search. The first index is for the differences between the
// candidates, and the second index is for the cost.
var rangeFactors = [4][4]int{{3, 3, 4, 4}, {3, 4, 4, 4}, {4, 4, 4, 5}, {4, 4, 5, 6}}

// adaptRange changes the distance of the uneven search to agree with the differences between the candidates.
//
// Parameters:
//   - distance: The distance, in pixels.
//   - predicted: The prediction of the vector.
//   - candidates: The candidates.
func (m *motionSearch[P]) adaptRange(distance int, predicted vector, candidates []vector) int {
	spread := func(a, b vector) int { return int(abs(a.x-b.x) + abs(a.y-b.y)) }
	largest := m.width == maxCUSize && m.height == maxCUSize
	sum, count := 0, len(candidates)-1
	switch {
	case count == 0 && largest:
		// The candidate is probably the same as the prediction.
		sum, count = 25, 1
	case !largest:
		sum = spread(predicted, candidates[0])
		count++
	}
	for i := range len(candidates) - 1 {
		sum += spread(candidates[i], candidates[i+1])
	}
	level := func(below ...bool) int {
		for i, b := range below {
			if b {
				return i
			}
		}
		return len(below)
	}
	byCost := level(m.isCostBelow(1000), m.isCostBelow(2000), m.isCostBelow(4000))
	bySpread := level(sum < 10*count, sum < 20*count, sum < 40*count)
	return distance * rangeFactors[bySpread][byCost] >> 2
}

// searchUneven does the uneven search with many hexagons.
//
// Parameters:
//   - distance: The largest distance, in pixels.
//   - start: The prediction of the vector, in full pixels.
//   - predicted: The prediction of the vector, in quarters of a pixel.
//   - candidates: The other candidates.
func (m *motionSearch[P]) searchUneven(distance int, start, predicted vector, candidates []vector) {
	diamond := square[1:5]
	first, crossStart := m.bestCost, int32(1)
	m.tryAround(start, diamond...)
	if !start.isZero() {
		m.tryAround(vector{}, diamond...)
	}
	second := m.bestCost
	if !m.best.isZero() && m.best != start {
		m.tryAround(m.best, diamond...)
	}
	if m.bestCost == second {
		crossStart = 3
	}
	origin := m.best
	if m.bestCost == second && m.isCostBelow(2000) {
		m.tryAround(origin, vector{0, -2}, vector{-1, -1}, vector{1, -1}, vector{-2, 0},
			vector{2, 0}, vector{-1, 1}, vector{1, 1}, vector{0, 2})
		if m.bestCost == first && m.isCostBelow(500) {
			return
		}
		if m.bestCost == second {
			reach := int32(distance>>1 | 1)
			m.searchCross(origin, 3, reach, reach)
			m.tryAround(origin, vector{-1, -2}, vector{1, -2}, vector{-2, -1}, vector{2, -1},
				vector{-2, 1}, vector{2, 1}, vector{-1, 2}, vector{1, 2})
			if m.bestCost == second {
				return
			}
			crossStart = reach + 2
		}
	}
	if len(candidates) != 0 {
		distance = m.adaptRange(distance, predicted, candidates)
	}
	m.searchCross(origin, crossStart, int32(distance), int32(distance>>1))
	m.tryAround(origin, vector{-2, -2}, vector{-2, 2}, vector{2, -2}, vector{2, 2})
	m.searchGrid(distance)
	if m.best.inRange(m.low0, m.high0) {
		m.searchHexagonShape(distance)
	}
}

// searchGrid examines hexagons with 16 points at larger and larger distances.
//
// Parameters:
//   - distance: The largest distance, in pixels.
func (m *motionSearch[P]) searchGrid(distance int) {
	origin := m.best
	room := min(m.high0.x-origin.x, origin.x-m.low0.x, m.high0.y-origin.y, origin.y-m.low0.y)
	for i := int32(1); ; i++ {
		var points [16]vector
		for k, o := range hexagonGrid {
			points[k] = vector{o.x * i, o.y * i}
		}
		if 4*i <= room {
			m.tryGrid(origin, points[:], i)
		} else {
			for _, o := range points {
				if mv := origin.add(o); mv.inRange(m.low0, m.high0) {
					m.try(mv)
				}
			}
		}
		if int(i) >= distance>>2 {
			return
		}
	}
}

// tryGrid compares the points of one hexagon with the best vector.
//
// Parameters:
//   - origin: The center.
//   - points: The points.
//   - scale: The factor for the points of hexagonGrid.
func (m *motionSearch[P]) tryGrid(origin vector, points []vector, scale int32) {
	for first := 0; first < len(points); first += 4 {
		costs := m.fullCosts(origin, points[first:first+4])
		for k, cost := range costs {
			// The original encoder examines the range with the points before they have a factor.
			if m.rowInRange(origin.y+hexagonGrid[first+k].y) && cost < m.bestCost {
				m.bestCost, m.best = cost, origin.add(points[first+k])
			}
		}
	}
}

// compare returns the difference for a vector in quarters of a pixel, without the cost of the vector.
//
// Parameters:
//   - mv: The vector.
//   - hadamard: Refer to difference.
func (m *motionSearch[P]) compare(mv vector, hadamard bool) int {
	if m.low != nil {
		return m.compareLow(mv, hadamard)
	}
	p := m.planes[0]
	across, down, x, y := motionFilters(0, 0, 0, mv)
	at, cost := m.at+y*p.stride+x, 0
	if across == nil && down == nil {
		cost = m.difference(p.pix[at:], p.stride, hadamard)
	} else {
		fastest[P]().interpolate(m.pixels[:], m.width, p.pix, at, p.stride, across, down, m.width, m.height, m.depth, &m.memory)
		cost = m.difference(m.pixels[:], m.width, hadamard)
	}
	if !m.chroma {
		return cost
	}
	shiftX, shiftY := m.source.shiftX, m.source.shiftY
	across, down, x, y = motionFilters(1, shiftX, shiftY, mv)
	w, h := m.source.area(1, m.width, m.height)
	for i := 1; i < 3; i++ {
		p := m.planes[i]
		at, source := p.at(m.x>>shiftX+x, m.y>>shiftY+y), m.source.planes[i]
		if across == nil && down == nil {
			cost += fastest[P]().satd(source, m.source.strides[i], p.pix[at:], p.stride, w, h)
			continue
		}
		fastest[P]().interpolate(m.pixels[:], w, p.pix, at, p.stride, across, down, w, h, m.depth, &m.memory)
		cost += fastest[P]().satd(source, m.source.strides[i], m.pixels[:], w, w, h)
	}
	return cost
}

// compareLow is a version of compare for a picture of half the size. It uses the planes with the half positions.
//
// Parameters:
//   - mv, hadamard: Refer to compare.
func (m *motionSearch[P]) compareLow(mv vector, hadamard bool) int {
	at := func(mv vector) []P {
		p := &m.low[mv.y&2|mv.x&2>>1]
		return p.pix[m.at+int(mv.y>>2)*p.stride+int(mv.x>>2):]
	}
	stride := m.low[0].stride
	if (mv.x|mv.y)&1 == 0 {
		return m.difference(at(mv), stride, hadamard)
	}
	fastest[P]().mean(m.pixels[:], lowResCUSize, at(mv), stride, at(vector{mv.x + mv.x&1, mv.y + mv.y&1}), stride, lowResCUSize, lowResCUSize)
	return m.difference(m.pixels[:], lowResCUSize, hadamard)
}

// refineAround examines positions around the best vector, and returns true if one of them is better.
//
// Parameters:
//   - scale: The distance, in quarters of a pixel.
//   - directions: The number of positions.
//   - low, high: The smallest and the largest vector.
//   - hadamard: Refer to difference.
func (m *motionSearch[P]) refineAround(scale int32, directions int, low, high vector, hadamard bool) bool {
	found := 0
	for i := 1; i <= directions; i++ {
		mv := vector{m.best.x + square[i].x*scale, m.best.y + square[i].y*scale}
		if mv.y < low.y || mv.y > high.y {
			continue
		}
		if cost := m.compare(mv, hadamard) + m.vectorCost(mv); cost < m.bestCost {
			m.bestCost, found = cost, i
		}
	}
	m.best = vector{m.best.x + square[found].x*scale, m.best.y + square[found].y*scale}
	return found != 0
}

// search finds the best vector for the block in one picture. It returns the vector in quarters of a pixel and its cost.
//
// Parameters:
//   - low, high: The smallest and the largest vector, in full pixels.
//   - predicted: The prediction of the vector, in quarters of a pixel.
//   - candidates: Other vectors, in quarters of a pixel.
//   - distance: The largest distance of the search, in pixels.
//   - slices: The number of slices.
func (m *motionSearch[P]) search(low, high, predicted vector, candidates []vector, distance, slices int) (vector, int) {
	m.low0, m.high0 = low, high
	m.setPrediction(predicted)
	lowQ, highQ := low.toQuarter(), high.toQuarter()

	// Examine the prediction, the same position without a fraction, and the vector 0.
	start := predicted.clipped(lowQ, highQ)
	before, beforeCost := start, m.compare(start, false)
	m.best, m.bestCost = start.roundToFull(), beforeCost
	if start.isSubpel() {
		m.bestCost = m.fullCost(m.best)
	}
	if !start.isZero() {
		if cost := m.fullDifference(vector{}) + m.vectorCost(vector{}); cost < m.bestCost {
			m.bestCost, m.best = cost, vector{0, max(min(0, high.y), low.y)}
		}
	}
	for _, c := range candidates {
		if mv := c.clipped(lowQ, highQ); !mv.isZero() && mv != start && mv != before {
			if cost := m.compare(mv, false) + m.vectorCost(mv); cost < beforeCost {
				beforeCost, before = cost, mv
			}
		}
	}

	switch m.method {
	case searchDiamond:
		m.searchDiamondShape(distance)
	case searchHexagon:
		m.searchHexagonShape(distance)
	case searchUMH:
		m.searchUneven(distance, start.roundToFull(), predicted, candidates)
	case searchStar:
		m.searchStarShape(distance)
	case searchFull:
		m.searchAll()
	}
	if beforeCost < m.bestCost {
		m.best, m.bestCost = before, beforeCost
	} else {
		m.best = m.best.toQuarter()
	}

	work := &refinements[m.subpel]
	if slices > 1 && (m.best.y < lowQ.y || m.best.y > highQ.y) {
		m.best.y = min(max(m.best.y, lowQ.y), highQ.y)
		m.bestCost = m.compare(m.best, true) + m.vectorCost(m.best)
	}
	switch {
	case m.bestCost == 0:
		m.bestCost = m.vectorCost(m.best)
	case m.low != nil:
		m.refineAround(2, work.halfDirections, lowQ, highQ, false)
		m.bestCost = m.compare(m.best, true) + m.vectorCost(m.best)
		m.refineAround(1, work.quarterDirections, lowQ, highQ, true)
	default:
		m.refine(work, lowQ, highQ)
	}
	if !m.best.isZero() && m.compare(vector{}, true)+m.vectorCost(vector{}) <= m.bestCost {
		m.best = vector{}
	}
	return m.best, m.bestCost
}

// refine examines the positions between the pixels around the best vector.
//
// Parameters:
//   - work: The number of positions.
//   - low, high: The smallest and the largest vector.
func (m *motionSearch[P]) refine(work *refinement, low, high vector) {
	if work.hadamard {
		m.bestCost = m.compare(m.best, true) + m.vectorCost(m.best)
	}
	for range work.halfSteps {
		if !m.refineAround(2, work.halfDirections, low, high, work.hadamard) {
			break
		}
	}
	if !work.hadamard {
		m.bestCost = m.compare(m.best, true) + m.vectorCost(m.best)
	}
	for range work.quarterSteps {
		if !m.refineAround(1, work.quarterDirections, low, high, true) {
			break
		}
	}
}

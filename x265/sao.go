// The sample adaptive offset filter of the x265 encoder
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

// Ported to Go from encoder/sao.h and encoder/sao.cpp in x265 4.2, commit e444744c.

package x265

import "math"

// These are the types of the filter for a coding tree unit.
const (
	saoOff      = iota - 1
	saoEdge0    // The offset depends on the pixels at the left side and at the right side.
	saoEdge90   // The offset depends on the pixels above and below.
	saoEdge135  // The offset depends on the pixels above left and below right.
	saoEdge45   // The offset depends on the pixels above right and below left.
	saoBand     // The offset depends on the value of the pixel.
	saoTypes    = iota - 1
	saoClasses  = 32 // The number of ranges of pixel values.
	saoBandBits = 5
)

// These are the sources of the parameters of a coding tree unit.
const (
	saoMergeNone = iota
	saoMergeLeft
	saoMergeUp
)

// saoEdgeClasses has the class for the sum of the two comparisons plus 2. Class 0 has no offset.
var saoEdgeClasses = [5]int{1, 2, 0, 3, 4}

// saoUnit has the parameters for one plane of a coding tree unit.
type saoUnit struct {
	kind    int // Refer to saoOff.
	band    int // The first range of pixel values.
	offsets [4]int
	merge   int // Refer to saoMergeNone.
}

// saoParameters has the parameters for a picture.
type saoParameters struct {
	enabled [2]bool // For the brightness and for the color planes.
	units   [3][]saoUnit
}

// saoStatistics has the numbers of a coding tree unit for each plane, type and class.
type saoStatistics struct {
	counts [3][saoTypes][saoClasses]int32
	sums   [3][saoTypes][saoClasses]int32 // The sums of the differences between the source and the decoded pixels.
}

// saoArea is a part of a plane of a coding tree unit.
type saoArea struct {
	x, y, width, height int
	first, last         bool // The area is at the left side or at the right side of the picture.
	top, bottom         bool // The area is at the top or at the bottom of the slice.
}

// areaOf returns the part of a plane that a coding tree unit has.
//
// Parameters:
//   - c: The coding tree unit.
//   - plane: The number of the plane.
func areaOf(c *cuData, plane int) saoArea {
	p, size := c.data.params, c.data.params.MaxCUSize
	a := saoArea{x: c.x, y: c.y, width: min(size, p.Width-c.x), height: min(size, p.Height-c.y)}
	a.first, a.last, a.top, a.bottom = c.x == 0, c.x+size >= p.Width, c.firstRow, c.lastRow
	if plane != 0 {
		a.x, a.width, a.y, a.height = a.x>>c.shiftX, a.width>>c.shiftX, a.y>>c.shiftY, a.height>>c.shiftY
	}
	return a
}

// saoFilter selects and applies the offsets.
type saoFilter[P sample] struct {
	params    *Parameters
	columns   int
	source    *picture[P]
	recon     *picture[P]
	data      *frameData
	coder     entropyCoder
	current   entropyCoder // The state after the last coding tree unit.
	best      entropyCoder
	numbers   saoStatistics
	offsets   [3][saoTypes][saoClasses]int32
	early     []saoStatistics // The numbers from the pixels before the filter for the edges, or nil.
	lambda    [2]int64
	above     [2][3][]P // The row above the current row of units and above the next row, before the offsets.
	left      [3][]P    // The column at the left side of the current unit, before the offsets.
	nextLeft  [3][]P
	upSigns   []int8
	nextSigns []int8
}

// newSAOFilter returns a filter with its buffers.
//
// Parameters:
//   - p: The settings.
func newSAOFilter[P sample](p *Parameters) *saoFilter[P] {
	size := p.MaxCUSize
	f := &saoFilter[P]{params: p, columns: (p.Width + size - 1) / size}
	for i := range 3 {
		f.above[0][i], f.above[1][i] = make([]P, (f.columns+1)*size+2), make([]P, (f.columns+1)*size+2)
		f.left[i], f.nextLeft[i] = make([]P, size+1), make([]P, size+1)
	}
	f.upSigns, f.nextSigns = make([]int8, size+2), make([]int8, size+2)
	if p.SAONonDeblocked {
		f.early = make([]saoStatistics, f.columns*((p.Height+size-1)/size))
	}
	return f
}

// start prepares the filter for a frame.
//
// Parameters:
//   - f: The frame.
func (s *saoFilter[P]) start(f *frame[P]) {
	s.source, s.recon, s.data = f.source, f.recon, f.data
	if s.data.sao == nil {
		s.data.sao = new(saoParameters)
		for i := range f.recon.planeCount() {
			s.data.sao.units[i] = make([]saoUnit, len(s.data.ctus))
		}
	}
	s.data.sao.enabled = [2]bool{true, f.recon.planeCount() > 1}
}

// startRow prepares the filter for a row of coding tree units.
//
// Parameters:
//   - contexts: The state of the entropy coder at the start of the slice.
func (s *saoFilter[P]) startRow(contexts *entropyCoder) {
	s.current.load(contexts)
	s.above[0], s.above[1] = s.above[1], s.above[0]
}

// saveAbove keeps the row above a coding tree unit, before the filter changes it.
//
// Parameters:
//   - c: The coding tree unit.
func (s *saoFilter[P]) saveAbove(c *cuData) {
	for i := range s.recon.planeCount() {
		x, y, width := c.x, c.y, s.params.MaxCUSize
		if i != 0 {
			x, y, width = x>>c.shiftX, y>>c.shiftY, width>>c.shiftX
		}
		from := &s.recon.planes[i]
		copy(s.above[1][i][x:][:width], from.pix[from.at(x, y-toInt(!c.firstRow)):])
	}
}

// edgeSteps returns the distance to the next pixel in the direction of a type.
//
// Parameters:
//   - kind: The type.
//   - stride: The distance between two rows.
func edgeSteps(kind, stride int) int { return [4]int{1, stride, stride + 1, stride - 1}[kind] }

// compare returns -1, 0 or 1 for the order of two pixels.
//
// Parameters:
//   - a, b: The pixels.
func compare[P sample](a, b P) int8 {
	r := int8(0)
	if a < b {
		r = -1
	}
	if a > b {
		r = 1
	}
	return r
}

// countEdges adds the pixels of a rectangle to the numbers for one direction.
//
// Parameters:
//   - source, strideS: The source and the distance between its rows.
//   - recon, at, strideR: The decoded plane, the position of the first pixel, and the distance between its rows.
//   - d: The distance to the next pixel in the direction.
//   - width, height: The size of the rectangle.
//   - counts, sums: The output.
func countEdges[P sample](source []P, strideS int, recon []P, at, strideR, d, width, height int, counts, sums *[saoClasses]int32) {
	if width <= 0 {
		return
	}
	var number, total [8]int32
	for y := range height {
		from, row := source[y*strideS:][:width], at+y*strideR
		here, before, after := recon[row:][:width], recon[row-d:][:width], recon[row+d:][:width]
		for x, v := range here {
			class := (compare(v, before[x]) + compare(v, after[x]) + 2) & 7
			number[class]++
			total[class] += int32(from[x]) - int32(v)
		}
	}
	for i, class := range saoEdgeClasses {
		counts[class] += number[i]
		sums[class] += total[i]
	}
}

// countBands adds the pixels of a rectangle to the numbers for the ranges of pixel values.
//
// Parameters:
//   - source, strideS, recon, at, strideR, width, height, counts, sums: Refer to countEdges.
//   - shift: The number of bits to remove from a pixel to get its range.
func countBands[P sample](source []P, strideS int, recon []P, at, strideR, shift, width, height int, counts, sums *[saoClasses]int32) {
	if width <= 0 {
		return
	}
	for y := range height {
		from, here := source[y*strideS:][:width], recon[at+y*strideR:][:width]
		for x, v := range here {
			class := v >> shift & (saoClasses - 1)
			counts[class]++
			sums[class] += int32(from[x]) - int32(v)
		}
	}
}

// count adds a rectangle of a coding tree unit to the numbers of one type.
//
// Parameters:
//   - to: The numbers.
//   - plane, kind: The number of the plane, and the type.
//   - x, y: The position of the first pixel in the plane.
//   - width, height: The size of the rectangle.
func (s *saoFilter[P]) count(to *saoStatistics, plane, kind, x, y, width, height int) {
	source, recon := &s.source.planes[plane], &s.recon.planes[plane]
	from, at := source.pix[source.at(x, y):], recon.at(x, y)
	counts, sums := &to.counts[plane][kind], &to.sums[plane][kind]
	if kind == saoBand {
		countBands(from, source.stride, recon.pix, at, recon.stride, s.params.BitDepth-saoBandBits, width, height, counts, sums)
		return
	}
	countEdges(from, source.stride, recon.pix, at, recon.stride, edgeSteps(kind, recon.stride), width, height, counts, sums)
}

// saoSkipped has the number of columns and rows at the right side and at the bottom that the filter for the edges can
// change after the analysis. The first index is the setting "sao-non-deblock", and the second index is the type.
var saoSkipped = [2][saoTypes][2]int{
	{{5, 4}, {5, 4}, {5, 4}, {5, 4}, {5, 4}},
	{{5, 3}, {4, 4}, {5, 4}, {5, 4}, {4, 3}},
}

// saoBounds returns the start and the end of the pixels that a type uses, relative to the area.
//
// Parameters:
//   - a: The area.
//   - kind: The type.
//   - skipX, skipY: The number of columns and rows that are not ready, if the area is not at the end of the picture.
//   - border: The number of columns and rows that need pixels out of the area, if the area is at the end of the picture.
func saoBounds(a *saoArea, kind, skipX, skipY int) (x0, y0, x1, y1 int) {
	across, down := toInt(kind != saoBand && kind != saoEdge90), toInt(kind != saoBand && kind != saoEdge0)
	x0, x1 = across&toInt(a.first), a.width-skipX
	if a.last {
		x1 = a.width - across
	}
	y0, y1 = down&toInt(a.top), a.height-skipY
	if a.bottom {
		y1 = a.height - down
	}
	return x0, y0, x1, y1
}

// countUnit calculates the numbers of a plane of a coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - plane: The number of the plane.
func (s *saoFilter[P]) countUnit(c *cuData, plane int) {
	a := areaOf(c, plane)
	for kind := range saoTypes {
		if s.params.LimitSAO && c.slice.isB() && (kind == saoEdge135 || kind == saoEdge45) {
			continue
		}
		skip := saoSkipped[toInt(s.early != nil)][kind]
		if plane != 0 {
			skip[0], skip[1] = skip[0]-2, skip[1]-2
		}
		x0, y0, x1, y1 := saoBounds(&a, kind, skip[0], skip[1])
		if kind == saoEdge0 && a.bottom {
			y1 = a.height - skip[1] // The C program also skips the last rows of the picture here.
		}
		s.count(&s.numbers, plane, kind, a.x+x0, a.y+y0, x1-x0, y1-y0)
	}
}

// countEarly calculates the numbers of the pixels near the right side and the bottom of a coding tree unit, before the
// filter for the edges changes the pixels.
//
// Parameters:
//   - c: The coding tree unit.
func (s *saoFilter[P]) countEarly(c *cuData) {
	to := &s.early[c.address]
	*to = saoStatistics{}
	for plane := range s.recon.planeCount() {
		a := areaOf(c, plane)
		for kind := range saoTypes {
			skip := saoSkipped[1][kind]
			if plane != 0 {
				skip[0], skip[1] = skip[0]-2, skip[1]-2
			}
			x0, y0, startX, startY := saoBounds(&a, kind, skip[0], skip[1])
			// The pixels of the next units are not available.
			next := a
			next.last, next.bottom = true, true
			_, _, x1, y1 := saoBounds(&next, kind, 0, 0)
			s.count(to, plane, kind, a.x+startX, a.y+y0, x1-startX, min(startY, y1)-y0)
			s.count(to, plane, kind, a.x+x0, a.y+startY, x1-x0, y1-startY)
		}
	}
}

// roundedMean returns the mean of differences, in steps of the offsets.
//
// Parameters:
//   - sum: The sum of the differences.
//   - count: The number of the differences.
func roundedMean(sum, count int32) int32 {
	if sum >= 0 {
		return (sum*2 + count) / (count * 2)
	}
	return -((-sum*2 + count) / (count * 2))
}

// selectOffsets selects the offset with the lowest cost for each class of a type.
//
// Parameters:
//   - plane, kind: The number of the plane, and the type.
//   - first, last: The range of classes, which includes the last class.
//   - distortions, costs: The output for each class.
func (s *saoFilter[P]) selectOffsets(plane, kind, first, last int, distortions *[saoClasses]int32, costs *[saoClasses]int64) {
	depth := s.params.BitDepth
	shift, limit, lambda := max(depth-10, 0), int32(1)<<min(depth-5, 5)-1, s.lambda[toInt(plane != 0)]
	for class := first; class <= last; class++ {
		count, sum, offset := s.numbers.counts[plane][kind][class], s.numbers.sums[plane][kind][class], int32(0)
		if count != 0 {
			offset = clip3(-limit, limit, roundedMean(sum, count<<shift))
			if kind != saoBand {
				if class < 3 {
					offset = max(offset, 0)
				} else {
					offset = min(offset, 0)
				}
			}
		}
		best, lowest, distortion := int32(0), saoCost(0, 1, lambda), int32(0)
		for ; offset != 0; offset -= int32(signOf(int(offset))) {
			size := abs(int(offset))
			rate := size + 1 + toInt(kind == saoBand) - toInt(size == int(limit))
			d := saoDistortion(count, offset<<shift, sum)
			if cost := saoCost(int64(d), rate, lambda); cost < lowest {
				lowest, best, distortion = cost, offset, d
			}
		}
		s.offsets[plane][kind][class], distortions[class], costs[class] = best, distortion, lowest
	}
}

// saoDistortion returns the change of the squared error for an offset.
//
// Parameters:
//   - count: The number of pixels.
//   - offset: The offset.
//   - sum: The sum of the differences.
func saoDistortion(count, offset, sum int32) int32 { return (count*offset - sum*2) * offset }

// saoCost returns the cost of a number of bits and a change of the squared error.
//
// Parameters:
//   - distortion: The change.
//   - bits: The number of bits.
//   - lambda: The cost of a bit, with 8 bits for the fraction.
func saoCost(distortion int64, bits int, lambda int64) int64 {
	return distortion + (int64(bits)*lambda+128)>>8
}

// trial prepares the entropy coder to count the bits of a selection.
func (s *saoFilter[P]) trial() *entropyCoder {
	s.coder.load(&s.best)
	s.coder.resetBits()
	return &s.coder
}

// selectType selects the best type for the brightness or for the two color planes. It returns the change of the error.
//
// Parameters:
//   - c: The coding tree unit.
//   - first, last: The range of planes, which includes the last plane.
func (s *saoFilter[P]) selectType(c *cuData, first, last int) int64 {
	lambda, depth := s.lambda[first], s.params.BitDepth
	s.trial().codeSAO(&saoUnit{kind: saoOff}, first, depth)
	lowest, bestDistortion := saoCost(0, s.coder.counted(), lambda), int64(0)
	units := &s.data.sao.units
	// evaluate compares the offsets of a type with the best type.
	evaluate := func(candidate *[3]saoUnit, distortion int64) {
		e := s.trial()
		for i := first; i <= last; i++ {
			e.codeSAO(&candidate[i], i, depth)
		}
		if cost := saoCost(distortion, e.counted(), lambda); cost < lowest {
			lowest, bestDistortion = cost, distortion
			for i := first; i <= last; i++ {
				units[i][c.address] = candidate[i]
			}
		}
	}
	types := saoBand
	if s.params.LimitSAO && (c.slice.isB() || c.slice.kind == sliceP && c.isSkipped(0)) {
		types = saoEdge135
	}
	var distortions [saoClasses]int32
	var costs [saoClasses]int64
	for kind := range types {
		var candidate [3]saoUnit
		total := int64(0)
		for i := first; i <= last; i++ {
			s.selectOffsets(i, kind, 1, 4, &distortions, &costs)
			candidate[i] = s.unitOf(i, kind, 0, 1)
			total += sumOf(distortions[1:5])
		}
		evaluate(&candidate, total)
	}
	var candidate [3]saoUnit
	total := int64(0)
	for i := first; i <= last; i++ {
		s.selectOffsets(i, saoBand, 0, saoClasses-1, &distortions, &costs)
		band, best := 0, int64(math.MaxInt64)
		for k := range saoClasses - 3 {
			if sum := costs[k] + costs[k+1] + costs[k+2] + costs[k+3]; sum < best {
				band, best = k, sum
			}
		}
		candidate[i] = s.unitOf(i, saoBand, band, band)
		total += sumOf(distortions[band : band+4])
	}
	evaluate(&candidate, total)
	s.coder.load(&s.best)
	for i := first; i <= last; i++ {
		s.coder.codeSAO(&units[i][c.address], i, depth)
	}
	s.best.load(&s.coder)
	return bestDistortion << 8 / lambda
}

// sumOf returns the sum of numbers.
//
// Parameters:
//   - values: The numbers.
func sumOf(values []int32) (sum int64) {
	for _, v := range values {
		sum += int64(v)
	}
	return sum
}

// unitOf returns the parameters for the selected offsets of a type.
//
// Parameters:
//   - plane, kind: The number of the plane, and the type.
//   - band: The first range of pixel values.
//   - first: The first class.
func (s *saoFilter[P]) unitOf(plane, kind, band, first int) saoUnit {
	u := saoUnit{kind: kind, band: band}
	for i := range u.offsets {
		u.offsets[i] = int(s.offsets[plane][kind][first+i])
	}
	return u
}

// setLambda calculates the cost of a bit for a coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
func (s *saoFilter[P]) setLambda(c *cuData) {
	p, qp := s.params, int(c.qp[0])
	chroma := qp + c.slice.pps.chromaOffset[0] + c.slice.chromaOffset[0]
	if p.ColorSpace == chroma420 {
		chroma = int(chromaScale[clip3(qpMin, maxQPMax, chroma)])
	}
	chroma = clip3(p.Rate.QPMin, p.Rate.QPMax, chroma)
	s.lambda = [2]int64{int64(math.Floor(256 * p.costs.lambda2[qp])), int64(math.Floor(256 * p.costs.lambda2[chroma]))}
}

// selectUnit selects the parameters of a coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
func (s *saoFilter[P]) selectUnit(c *cuData) {
	sao, planes := s.data.sao, s.recon.planeCount()
	s.setLambda(c)
	if s.early != nil {
		s.numbers = s.early[c.address]
	} else {
		s.numbers = saoStatistics{}
	}
	for i := range planes {
		sao.units[i][c.address] = saoUnit{kind: saoOff}
	}
	type neighbor struct{ address, merge int }
	var neighbors []neighbor
	if c.left != nil {
		neighbors = append(neighbors, neighbor{c.address - 1, saoMergeLeft})
	}
	if !c.firstRow {
		neighbors = append(neighbors, neighbor{c.address - s.columns, saoMergeUp})
	}
	s.best.load(&s.current)
	e := s.trial()
	off := true // True if the filter is off for all adjacent units.
	for _, n := range neighbors {
		e.code(0, contextSAOMerge)
		off = off && sao.units[0][n.address].kind == saoOff
	}
	s.best.load(e)
	skip := s.params.LimitSAO && c.slice.isB() && (c.isSkipped(0) || off)
	distortion, lowest := int64(0), int64(0)
	if sao.enabled[0] && !skip {
		s.countUnit(c, 0)
		distortion = s.selectType(c, 0, 0)
		if planes == 1 {
			lowest = distortion + int64(s.coder.counted())
		}
	}
	if sao.enabled[1] && !skip && (!s.params.LimitSAO || sao.units[0][c.address].kind != saoOff) {
		s.countUnit(c, 1)
		s.countUnit(c, 2)
		distortion += s.selectType(c, 1, 2)
		lowest = distortion + int64(s.coder.counted())
	}
	for _, n := range neighbors {
		distortion := int64(0)
		for i := range planes {
			distortion += s.mergeDistortion(i, &sao.units[i][n.address]) << 8 / s.lambda[toInt(i != 0)]
		}
		s.coder.load(&s.current)
		s.coder.resetBits()
		if c.left != nil {
			s.coder.codeFlag(n.merge == saoMergeLeft, contextSAOMerge)
		}
		if n.merge == saoMergeUp {
			s.coder.code(1, contextSAOMerge)
		}
		cost := distortion + int64(s.coder.counted())
		if cost >= lowest {
			continue
		}
		lowest = cost
		s.best.load(&s.coder)
		for i := range planes {
			if sao.enabled[toInt(i != 0)] {
				sao.units[i][c.address] = sao.units[i][n.address]
				sao.units[i][c.address].merge = n.merge
			}
		}
	}
	s.current.load(&s.best)
}

// mergeDistortion returns the change of the squared error for the parameters of an adjacent unit.
//
// Parameters:
//   - plane: The number of the plane.
//   - u: The parameters.
func (s *saoFilter[P]) mergeDistortion(plane int, u *saoUnit) (sum int64) {
	if u.kind == saoOff {
		return 0
	}
	first := 1
	if u.kind == saoBand {
		first = u.band
	}
	for i, offset := range u.offsets {
		count, total := s.numbers.counts[plane][u.kind][first+i], s.numbers.sums[plane][u.kind][first+i]
		sum += int64(saoDistortion(count, int32(offset), total))
	}
	return sum
}

// codeUnit writes the parameters of a coding tree unit.
//
// Parameters:
//   - e: The entropy coder.
//   - c: The coding tree unit.
func (s *saoParameters) codeUnit(e *entropyCoder, c *cuData) {
	if !s.enabled[0] && !s.enabled[1] {
		return
	}
	merge, depth := s.units[0][c.address].merge, c.data.params.BitDepth
	if c.left != nil {
		e.codeFlag(merge == saoMergeLeft, contextSAOMerge)
		if merge == saoMergeLeft {
			return
		}
	}
	if !c.firstRow {
		e.codeFlag(merge == saoMergeUp, contextSAOMerge)
		if merge == saoMergeUp {
			return
		}
	}
	for i := range s.units {
		if s.enabled[toInt(i != 0)] {
			e.codeSAO(&s.units[i][c.address], i, depth)
		}
	}
}

// applyUnit adds the offsets to the pixels of a coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - above: The rows above the coding tree unit before the filter.
func (s *saoFilter[P]) applyUnit(c *cuData, above *[3][]P) {
	sao := s.data.sao
	for i := range s.recon.planeCount() {
		if !sao.enabled[toInt(i != 0)] {
			continue
		}
		size, rows := s.params.MaxCUSize, s.params.MaxCUSize
		if i != 0 {
			size, rows = size>>c.shiftX, rows>>c.shiftY
		}
		to, a := &s.recon.planes[i], areaOf(c, i)
		for y := range rows + 1 {
			row := to.at(a.x, a.y+y)
			if a.first {
				s.left[i][y] = to.pix[row]
			}
			if !a.last {
				s.nextLeft[i][y] = to.pix[row+size-1]
			}
		}
		if u := &sao.units[i][c.address]; u.kind != saoOff {
			s.applyPlane(to, &a, u, s.left[i], above[i])
		}
		s.left[i], s.nextLeft[i] = s.nextLeft[i], s.left[i]
	}
}

// applyPlane adds the offsets to one plane of a coding tree unit.
//
// Parameters:
//   - to: The plane.
//   - a: The area of the coding tree unit.
//   - u: The parameters.
//   - left: The column at the left side, before the filter.
//   - above: The row above the picture area, before the filter.
func (s *saoFilter[P]) applyPlane(to *plane[P], a *saoArea, u *saoUnit, left, above []P) {
	depth := s.params.BitDepth
	shift, limit := max(depth-10, 0), int32(1)<<depth-1
	if u.kind == saoBand {
		var table [saoClasses]int32
		for i, offset := range u.offsets {
			table[(u.band+i)%saoClasses] = int32(offset) << shift
		}
		for y := range a.height {
			row := to.pix[to.at(a.x, a.y+y):][:a.width]
			for x, v := range row {
				row[x] = P(clip3(0, limit, int32(v)+table[v>>(depth-saoBandBits)&(saoClasses-1)]))
			}
		}
		return
	}
	var table [8]int32
	for i, class := range saoEdgeClasses {
		if class != 0 {
			table[i] = int32(u.offsets[class-1]) << shift
		}
	}
	x0, y0, x1, y1 := saoBounds(a, u.kind, 0, 0)
	width := x1 - x0
	if u.kind == saoEdge0 {
		for y := range y1 {
			at := to.at(a.x+x0, a.y+y)
			row, last := to.pix[at:][:width+1], compare(to.pix[at], left[y])
			for x, v := range row[:width] {
				next := compare(v, row[x+1])
				row[x] = P(clip3(0, limit, int32(v)+table[(next+last+2)&7]))
				last = -next
			}
		}
		return
	}
	// drift is the column of the pixel below, relative to the current pixel.
	drift := [...]int{saoEdge90: 0, saoEdge135: 1, saoEdge45: -1}[u.kind]
	signs, next, first := s.upSigns, s.nextSigns, a.x+x0
	for x, v := range to.pix[to.at(first, a.y+y0):][:width] {
		signs[x+1] = compare(v, above[first+x-drift])
	}
	for y := y0; y < y1; y++ {
		at := to.at(a.x+x0, a.y+y)
		row, below := to.pix[at:][:width+1], to.pix[at+to.stride:][:width+1]
		// Each row gives the comparisons for the row below. One of them uses a pixel out of this range.
		switch drift {
		case 1:
			next[1] = compare(below[0], left[y])
		case -1:
			next[width] = compare(below[width-1], row[width])
		}
		for x, v := range row[:width] {
			other := P(0)
			if x+drift < 0 {
				other = left[y+1]
			} else {
				other = below[x+drift]
			}
			sign := compare(v, other)
			value := P(clip3(0, limit, int32(v)+table[(sign+signs[x+1]+2)&7]))
			next[x+1+drift] = -sign
			row[x] = value
		}
		signs, next = next, signs
	}
}

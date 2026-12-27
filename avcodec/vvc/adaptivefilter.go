// Adaptive filter of VVC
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

// These are the sizes of the parts of a block for the adaptive filter.
const (
	adaptiveSize   = 4 // Each part of luma has its own filter.
	gradientStep   = 2
	gradientBorder = 2
	mostGradients  = (mostBlock + 2*gradientBorder) / gradientStep
)

// These are the numbers of the directions of the gradients.
const (
	gradientVertical = iota
	gradientHorizontal
	gradientFalling
	gradientRising
	gradientCount
)

// gradientRow has the changes of the brightness in each direction for a row of areas of 2x2 samples. There are some more elements
// for the vector code.
type gradientRow [gradientCount][mostGradients + 6]int32

// lumaFilter has the coefficients of a filter for luma, and the limits of the differences between two samples.
type lumaFilter struct {
	coefficients, limits [lumaCoefficients]int16
}

// adaptiveState has the temporary memory of the adaptive filter.
type adaptiveState struct {
	gradients [mostGradients]gradientRow
	kinds     [(mostBlock / adaptiveSize) * (mostBlock / adaptiveSize)]uint8 // For each part: 4 times the class, and the turn.

	// This is the last set of filters, for each class and each turn.
	luma    [lumaClasses * 4]lumaFilter
	set     int              // The number of the set.
	filters *adaptiveFilters // The set from the stream. It is not nil if luma is valid.
}

// fixedSets marks the sets of filters that are constants.
var fixedSets = new(adaptiveFilters)

// lumaTurns has the sequence of the coefficients for each direction of the largest change.
var lumaTurns = [4][lumaCoefficients]uint8{
	{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	{9, 4, 10, 8, 1, 5, 11, 7, 3, 0, 2, 6},
	{0, 3, 2, 1, 8, 7, 6, 5, 4, 9, 10, 11},
	{9, 8, 10, 4, 3, 7, 11, 5, 1, 0, 2, 6},
}

// clipLimit returns the largest difference between two samples that has an effect.
//
// Parameters:
//   - number: the number of the limit.
//   - depth: the number of bits in a sample.
func clipLimit(number uint8, depth int) int16 {
	return int16(1) << uint(depth-[4]int{0, 3, 5, 7}[number])
}

// selectLuma prepares the filters for luma.
//
// Parameters:
//   - s: the slice.
//   - set: the number of the set.
//   - depth: the number of bits in a sample.
func (a *adaptiveState) selectLuma(s *slice, set, depth int) {
	from := fixedSets
	if set >= 16 {
		from = s.lumaFilters[set-16]
	}
	if a.filters == from && a.set == set {
		return
	}
	a.filters, a.set = from, set
	for class := range lumaClasses {
		for turn, order := range lumaTurns {
			to := &a.luma[4*class+turn]
			for i, j := range order {
				if from == fixedSets {
					to.coefficients[i] = int16(constants.fixedFilters[constants.fixedClasses[set][class]][j])
					to.limits[i] = clipLimit(0, depth)
				} else {
					to.coefficients[i], to.limits[i] = from.luma[class][j], clipLimit(from.lumaClips[class][j], depth)
				}
			}
		}
	}
}

// adaptRow applies the adaptive filter to a row of coding tree blocks.
//
// Parameters:
//   - t: the tree of the picture.
//   - row: the row. The function does nothing if it is negative.
func (p *samplePainter[P]) adaptRow(t *tree, row int) {
	if row < 0 {
		return
	}
	blocks := t.blocks[row*t.columns:][:t.columns]
	var isUsed [3]bool
	for i := range blocks {
		b := &blocks[i]
		hasCross := b.cross != [2]uint8{}
		isUsed[planeY] = isUsed[planeY] || b.isFiltered[planeY] || hasCross
		for plane := planeCb; plane <= planeCr; plane++ {
			isUsed[plane] = isUsed[plane] || b.isFiltered[plane] || b.cross[plane-1] != 0
		}
	}
	for plane := range t.planes {
		if isUsed[plane] {
			width, height := t.planeSize(plane)
			p.filters.adjusted[plane].load(&p.planes[plane], width, height, row, t.blockSize>>t.shiftY[plane])
		}
	}
	for column := range blocks {
		if b := &blocks[column]; b.isFiltered != [3]bool{} || b.cross != [2]uint8{} {
			p.adaptBlock(t, b, column, row)
		}
	}
}

// adaptBlock applies the adaptive filter to a coding tree block.
//
// Parameters:
//   - t: the tree of the picture.
//   - b: the parameters of the block.
//   - column, row: the position of the block.
func (p *samplePainter[P]) adaptBlock(t *tree, b *treeBlock, column, row int) {
	s := t.slices[t.picture.owners[row*t.columns+column]]
	// The picture has its own border in the window.
	isPictureSide := [4]bool{column == 0, row == 0, column == t.columns-1, row == t.rows-1}
	var closed [4]bool
	for i := range closed {
		closed[i] = !isPictureSide[i] && (t.isClosed(s, column, row, i) || !t.canCross(column, row, sides[i]))
	}
	full := rectangle{column << t.blockBits, row << t.blockBits, 0, 0}
	full.width, full.height = min(t.blockSize, t.width-full.x), min(t.blockSize, t.height-full.y)
	// A boundary divides the block.
	splits := func(list []int, start, size int) []int {
		for _, v := range list {
			if v > start && v < start+t.blockSize {
				return []int{start, v, start + size}
			}
		}
		return []int{start, start + size}
	}
	if len(s.picture.columns) == 0 && len(s.picture.rows) == 0 {
		p.adaptPart(t, s, b, &full, closed)
		return
	}
	columns, rows := splits(s.picture.columns, full.x, full.width), splits(s.picture.rows, full.y, full.height)
	for i := range len(rows) - 1 {
		for j := range len(columns) - 1 {
			part := closed
			part[sideLeft], part[sideRight] = closed[sideLeft] || j > 0, closed[sideRight] || j < len(columns)-2
			part[sideTop], part[sideBottom] = closed[sideTop] || i > 0, closed[sideBottom] || i < len(rows)-2
			p.adaptPart(t, s, b, &rectangle{columns[j], rows[i], columns[j+1] - columns[j], rows[i+1] - rows[i]}, part)
		}
	}
}

// adaptPart applies the adaptive filter to a part of a coding tree block.
//
// Parameters:
//   - t: the tree of the picture.
//   - s: the slice.
//   - b: the parameters of the block.
//   - r: the part.
//   - closed: the sides after which the filter must not use the samples.
func (p *samplePainter[P]) adaptPart(t *tree, s *slice, b *treeBlock, r *rectangle, closed [4]bool) {
	// Near this row, the filter does not use the samples on the other side of it. Thus a decoder can filter the coding tree
	// blocks before their adjacent blocks are available.
	end := (r.y>>t.blockBits+1)<<t.blockBits - r.y
	source := func(plane int) area[P] {
		w := &p.filters.adjusted[plane]
		from := w.block(r.x>>t.shiftX[plane], r.y&(t.blockSize-1)>>t.shiftY[plane])
		if closed == [4]bool{} {
			return from
		}
		return p.isolate(from, r.width>>t.shiftX[plane], r.height>>t.shiftY[plane], closed)
	}
	target := func(plane int) area[P] {
		return area[P]{p.planes[plane].at(r.x>>t.shiftX[plane], r.y>>t.shiftY[plane]), p.planes[plane].stride}
	}
	for plane := planeCb; plane < t.planes; plane++ {
		if !b.isFiltered[plane] {
			continue
		}
		number := b.alternative[plane-1]
		var limits [chromaCoefficients]int16
		for i, v := range s.chromaFilters.chromaClips[number] {
			limits[i] = clipLimit(v, t.depth)
		}
		p.kernels.adaptChroma(target(plane), source(plane), r.width>>t.shiftX[plane], r.height>>t.shiftY[plane],
			&s.chromaFilters.chroma[number], &limits, end>>t.shiftY[plane]-2, p.most)
	}
	hasCross := b.cross != [2]uint8{}
	if !b.isFiltered[planeY] && !hasCross {
		return
	}
	luma := source(planeY)
	for i, number := range b.cross {
		if plane := planeCb + i; number != 0 {
			adaptCross(target(plane), luma, r.width>>t.shiftX[plane], r.height>>t.shiftY[plane], t.shiftX[plane], t.shiftY[plane],
				&s.crossFilters[i].cross[i][number-1], end-4, p.most)
		}
	}
	if b.isFiltered[planeY] {
		a := &p.filters.adaptive
		a.selectLuma(s, b.lumaSet, t.depth)
		p.classify(a, luma, r.width, r.height, end-4, uint(t.depth))
		p.kernels.adaptLuma(target(planeY), luma, r.width, r.height, a, end-4, p.most)
	}
}

// isolate copies a block. The samples after the closed sides get the values of the nearest samples in the block.
//
// Parameters:
//   - from: the block with its border.
//   - width, height: the size.
//   - closed: the sides.
func (p *samplePainter[P]) isolate(from area[P], width, height int, closed [4]bool) area[P] {
	const border = filterBorder
	to := area[P]{p.filters.isolated[:], mostBlock + 2*border}
	first, end := 0, height+2*border
	if closed[sideTop] {
		first = border
	}
	if closed[sideBottom] {
		end = height + border
	}
	for y := range height + 2*border {
		src := from.at(0, min(max(y, first), end-1))
		row := to.at(0, y)[:width+2*border]
		copy(row, src)
		if closed[sideLeft] {
			fill(row[:border], src[border])
		}
		if closed[sideRight] {
			fill(row[border+width:], src[border+width-1])
		}
	}
	return to
}

// reachAt returns the largest distance to the rows above and below that the adaptive filter can use.
//
// Parameters:
//   - y: the row.
//   - boundary: the first row after the boundary.
func reachAt(y, boundary int) int {
	if y < boundary {
		return boundary - 1 - y
	}
	return y - boundary
}

// classify finds the filter for each part of a block of luma. It depends on the changes of the brightness.
//
// Parameters:
//   - a: the state. The function writes the field kinds.
//   - from: the block with its border.
//   - width, height: the size.
//   - boundary: the row whose samples above and below are independent.
//   - depth: the number of bits in a sample.
func (p *samplePainter[P]) classify(a *adaptiveState, from area[P], width, height, boundary int, depth uint) {
	columns := (width + 2*gradientBorder) / gradientStep
	for i := range (height + 2*gradientBorder) / gradientStep {
		y := i * gradientStep // The index of the row in from, minus the difference of the borders.
		above, first, second, below := from.at(0, y), from.at(0, y+1), from.at(0, y+2), from.at(0, y+3)
		if y == boundary {
			below = second
		} else if y == boundary+gradientBorder {
			above = first
		}
		p.kernels.findGradients(&a.gradients[i], columns, above, first, second, below)
	}
	variances := [16]uint8{0, 1, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 3, 4}
	for y := 0; y < height; y += adaptiveSize {
		start, end, factor := y/gradientStep, y/gradientStep+4, int32(2)
		if y+adaptiveSize == boundary {
			end, factor = end-1, 3
		} else if y == boundary {
			start, factor = start+1, 3
		}
		kinds := a.kinds[y/adaptiveSize*(mostBlock/adaptiveSize):][:width/adaptiveSize]
		for x := range kinds {
			var sum gradientSum
			for i := start; i < end; i++ {
				row := &a.gradients[i]
				for j := range sum {
					g := (*[4]int32)(row[j][2*x:])
					sum[j] += g[0] + g[1] + g[2] + g[3]
				}
			}
			direction, turn := sum.direction()
			activity := min((sum[gradientVertical]+sum[gradientHorizontal])*factor>>(depth-1), 15)
			kinds[x] = 4*(variances[activity]+5*direction) + turn
		}
	}
}

// findGradientRow calculates the gradients of two samples in each area of 2x2 samples.
//
// Parameters:
//   - to: the output.
//   - count: the number of areas.
//   - above, first, second, below: four rows. The areas are in the second and in the third row, after the first sample.
func findGradientRow[P sample](to *gradientRow, count int, above, first, second, below []P) {
	for i := range count {
		x := 2 * i
		a, b, c := above[x:x+3], first[x:x+4], second[x:x+4]
		d := below[x : x+4]
		v, w := 2*int32(b[1]), 2*int32(c[2])
		to[gradientVertical][i] = abs(v-int32(a[1])-int32(c[1])) + abs(w-int32(b[2])-int32(d[2]))
		to[gradientHorizontal][i] = abs(v-int32(b[0])-int32(b[2])) + abs(w-int32(c[1])-int32(c[3]))
		to[gradientFalling][i] = abs(v-int32(a[0])-int32(c[2])) + abs(w-int32(b[1])-int32(d[3]))
		to[gradientRising][i] = abs(v-int32(a[2])-int32(c[0])) + abs(w-int32(b[3])-int32(d[1]))
	}
}

// gradientSum has the sum of the gradients of a part of a block for each direction.
type gradientSum [gradientCount]int32

// direction finds the direction of the largest change.
//
// The results are the number of the direction, which is 0 if no direction is clear, and the turn of the filter.
func (g *gradientSum) direction() (direction, turn uint8) {
	vertical, horizontal, falling, rising := g[gradientVertical], g[gradientHorizontal], g[gradientFalling], g[gradientRising]
	straight, straightLess := max(vertical, horizontal), min(vertical, horizontal)
	oblique, obliqueLess := max(falling, rising), min(falling, rising)
	most, least := oblique, obliqueLess
	if uint64(oblique)*uint64(straightLess) <= uint64(straight)*uint64(obliqueLess) {
		most, least, direction = straight, straightLess, 2
	}
	switch {
	case 2*most > 9*least:
		direction += 2
	case most > 2*least:
		direction++
	default:
		direction = 0
	}
	return direction, uint8(2*boolean(falling <= rising) + boolean(vertical <= horizontal))
}

// clipped returns the sum of the differences between a sample and two others. Each difference has a limit.
//
// Parameters:
//   - center: the sample.
//   - a, b: the other samples.
//   - most: the limit.
func clipped[P sample](center int32, a, b P, most int16) int32 {
	return min(max(int32(a)-center, -int32(most)), int32(most)) + min(max(int32(b)-center, -int32(most)), int32(most))
}

// adaptiveRound changes the sum of a filter to the change of a sample.
//
// Parameters:
//   - sum: the sum.
//   - reach: refer to [reachAt]. The filter has a smaller effect if this is 0.
func adaptiveRound(sum int32, reach int) int32 {
	shift := uint(7)
	if reach == 0 {
		shift = 10
	}
	return (sum + 1<<(shift-1)) >> shift
}

// adaptLuma filters a block of luma.
//
// Parameters:
//   - to: the output.
//   - from: the block with its border.
//   - width, height: the size.
//   - a: the filters, and the filter of each part.
//   - boundary: the row whose samples above and below are independent.
//   - most: the largest value of a sample.
func adaptLuma[P sample](to, from area[P], width, height int, a *adaptiveState, boundary int, most int32) {
	const border = filterBorder
	for y := range height {
		reach := reachAt(y, boundary)
		kinds := a.kinds[y/adaptiveSize*(mostBlock/adaptiveSize):][:width/adaptiveSize]
		line := func(distance int) []P {
			return from.at(0, y+border+max(min(distance, reach), -reach))[:width+2*border]
		}
		p0, p1, p2, p3, p4, p5, p6 := line(0), line(1), line(-1), line(2), line(-2), line(3), line(-3)
		out := to.at(0, y)[:width]
		for part, kind := range kinds {
			f := &a.luma[kind]
			c, l := &f.coefficients, &f.limits
			for x := part*adaptiveSize + border; x < (part+1)*adaptiveSize+border; x++ {
				v := int32(p0[x])
				sum := int32(c[0])*clipped(v, p5[x], p6[x], l[0]) +
					int32(c[1])*clipped(v, p3[x+1], p4[x-1], l[1]) +
					int32(c[2])*clipped(v, p3[x], p4[x], l[2]) +
					int32(c[3])*clipped(v, p3[x-1], p4[x+1], l[3]) +
					int32(c[4])*clipped(v, p1[x+2], p2[x-2], l[4]) +
					int32(c[5])*clipped(v, p1[x+1], p2[x-1], l[5]) +
					int32(c[6])*clipped(v, p1[x], p2[x], l[6]) +
					int32(c[7])*clipped(v, p1[x-1], p2[x+1], l[7]) +
					int32(c[8])*clipped(v, p1[x-2], p2[x+2], l[8]) +
					int32(c[9])*clipped(v, p0[x+3], p0[x-3], l[9]) +
					int32(c[10])*clipped(v, p0[x+2], p0[x-2], l[10]) +
					int32(c[11])*clipped(v, p0[x+1], p0[x-1], l[11])
				out[x-border] = limit[P](v+adaptiveRound(sum, reach), most)
			}
		}
	}
}

// adaptChroma filters a block of chroma.
//
// Parameters:
//   - to: the output.
//   - from: the block with its border.
//   - width, height: the size.
//   - c, l: the coefficients and the limits of the differences.
//   - boundary: the row whose samples above and below are independent.
//   - most: the largest value of a sample.
func adaptChroma[P sample](to, from area[P], width, height int, c, l *[chromaCoefficients]int16, boundary int, most int32) {
	const border = filterBorder
	for y := range height {
		reach := reachAt(y, boundary)
		line := func(distance int) []P {
			return from.at(0, y+border+max(min(distance, reach), -reach))[:width+2*border]
		}
		p0, p1, p2, p3, p4 := line(0), line(1), line(-1), line(2), line(-2)
		out := to.at(0, y)[:width]
		for i := range out {
			x := i + border
			v := int32(p0[x])
			sum := int32(c[0])*clipped(v, p3[x], p4[x], l[0]) +
				int32(c[1])*clipped(v, p1[x+1], p2[x-1], l[1]) +
				int32(c[2])*clipped(v, p1[x], p2[x], l[2]) +
				int32(c[3])*clipped(v, p1[x-1], p2[x+1], l[3]) +
				int32(c[4])*clipped(v, p0[x+2], p0[x-2], l[4]) +
				int32(c[5])*clipped(v, p0[x+1], p0[x-1], l[5])
			out[i] = limit[P](v+adaptiveRound(sum, reach), most)
		}
	}
}

// adaptCross changes a block of chroma with the differences between the samples of luma.
//
// Parameters:
//   - to: the block of chroma.
//   - luma: the block of luma with its border.
//   - width, height: the size of the block of chroma.
//   - shiftX, shiftY: the logarithm of the number of luma samples for each sample of chroma.
//   - c: the coefficients.
//   - boundary: the row of luma whose samples above and below are independent.
//   - most: the largest value of a sample.
func adaptCross[P sample](to, luma area[P], width, height int, shiftX, shiftY uint, c *[crossCoefficients]int16, boundary int, most int32) {
	const border = filterBorder
	half := (most + 1) >> 1
	for y := range height {
		lumaY := y << shiftY
		if shiftY == 0 && (lumaY == boundary || lumaY == boundary+1) {
			continue
		}
		reach := reachAt(lumaY, boundary)
		line := func(distance int) []P { return luma.at(0, lumaY+border+max(min(distance, reach), -reach)) }
		above, here, below, second := line(-1), line(0), line(1), line(2)
		out := to.at(0, y)[:width]
		for i := range out {
			x := i<<shiftX + border
			v := int32(here[x])
			sum := int32(c[0])*(int32(above[x])-v) + int32(c[1])*(int32(here[x-1])-v) + int32(c[2])*(int32(here[x+1])-v) +
				int32(c[3])*(int32(below[x-1])-v) + int32(c[4])*(int32(below[x])-v) + int32(c[5])*(int32(below[x+1])-v) +
				int32(c[6])*(int32(second[x])-v)
			out[i] = limit[P](int32(out[i])+min(max((sum+64)>>7, -half), half-1), most)
		}
	}
}

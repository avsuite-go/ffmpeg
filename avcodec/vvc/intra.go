// Intra prediction of VVC
// Copyright (C) 2021-2023 Nuomi
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/intra_template.c and libavcodec/vvc/intra_utils.c in FFmpeg 9.1.

package vvc

import "math/bits"

// The rows of adjacent samples start at this element of their memory. The elements before it are for the samples above or to the
// left, and for the samples of the other side in the directions between the horizontal and the vertical one.
const edgeOrigin = 64 + 4

// edgeSize is the size of the memory for a row of adjacent samples.
const edgeSize = edgeOrigin + 128 + 40

// edges has the samples to the left of a block and above it.
type edges[P sample] struct {
	left, above, smoothLeft, smoothAbove [edgeSize]P
}

// angles has the distance in 1/32 samples between two rows for each distance of a mode from the vertical or the horizontal mode.
var angles = [31]int{0, 1, 2, 3, 4, 6, 8, 10, 12, 14, 16, 18, 20, 23, 26, 29, 32, 35, 39, 45, 51, 57, 64, 73, 86, 102, 128, 171, 256, 341, 512}

// angleOf returns the distance in 1/32 samples between two rows for a mode.
//
// Parameters:
//   - mode: the mode.
func angleOf(mode int) int {
	index := intraHorizontal - mode
	if mode > intraDiagonal {
		index = mode - intraVertical
	} else if mode <= 0 {
		index -= 2
	}
	if index < 0 {
		return -angles[-index]
	}
	return angles[index]
}

// inverseAngle returns the reciprocal of an angle, with 9 bits after the point.
//
// Parameters:
//   - angle: the angle.
func inverseAngle(angle int) int {
	if angle < 0 {
		return -inverseAngle(-angle)
	}
	return (32*512 + angle/2) / angle
}

// wideAngle returns the mode for a transform block. The modes of blocks that are not square have a different range of angles.
//
// Parameters:
//   - width, height: the size of the transform block.
//   - plane: the plane.
//   - mode: the mode from the stream.
func (b *block) wideAngle(width, height, plane, mode int) int {
	if b.parts != partsNone && plane == planeY {
		width, height = b.width, b.height
	}
	extra := 0
	if ratio := logarithm(width) - logarithm(height); ratio > 1 || ratio < -1 {
		extra = 2 * max(ratio, -ratio)
	}
	switch {
	case width > height && mode >= 2 && mode < 8+extra:
		return mode + 65
	case height > width && mode <= intraLastDiagonal && mode > 60-extra:
		return mode - 67
	}
	return mode
}

// isSmoothed returns true if the prediction for luma uses a filter on the adjacent samples.
//
// Parameters:
//   - mode: the mode.
func isSmoothed(mode int) bool {
	switch mode {
	case -14, -12, -10, -6, intraPlanar, 2, intraDiagonal, intraLastDiagonal, 72, 76, 78, 80:
		return true
	}
	return false
}

// cornerScale returns the logarithm of the size of the area in which the samples of the other side have an effect. The result is
// negative if there is no such area.
//
// Parameters:
//   - width, height: the size of the block.
//   - mode: the mode.
func cornerScale(width, height, mode int) int {
	switch {
	case mode <= intraDC || mode == intraHorizontal || mode == intraVertical:
		if mode >= 0 {
			return (logarithm(width) + logarithm(height) - 2) >> 2
		}
	case mode > intraHorizontal && mode < intraVertical:
		return -1
	}
	side := width
	if mode > intraVertical {
		side = height
	}
	return min(2, logarithm(side)-logarithm(3*inverseAngle(angleOf(mode))-2)+8)
}

// markDone records that the samples of an area of the current coding tree block are complete.
//
// Parameters:
//   - channel: 0 for luma or 1 for chroma.
//   - r: the area in the luma plane.
func (t *tree) markDone(channel int, r *rectangle) {
	x, y := (r.x-t.blockX)>>unitBits, (r.y-t.blockY)>>unitBits
	endX, endY := (r.x-t.blockX+r.width+3)>>unitBits, (r.y-t.blockY+r.height+3)>>unitBits
	inRow, inColumn := uint32(1<<uint(endX)-1<<uint(x)), uint32(1<<uint(endY)-1<<uint(y))
	for i := y; i < endY; i++ {
		t.doneRows[channel][i] |= inRow
	}
	for i := x; i < endX; i++ {
		t.doneColumns[channel][i] |= inColumn
	}
}

// availableAbove returns the number of complete samples above a position.
//
// Parameters:
//   - x, y: the position in the plane.
//   - size: the number of necessary samples.
//   - plane: the plane.
func (t *tree) availableAbove(x, y, size, plane int) int {
	shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
	end := t.blockX + t.blockSize
	if y<<shiftY == t.blockY {
		if !t.hasAbove {
			return 0
		}
		last := t.tileRight
		if t.EntropyCodingSyncEnabledFlag {
			last = min(last, end)
		}
		return min(size, last>>shiftX-x)
	}
	size = min(size, min(t.width, end)>>shiftX-x)
	row := t.doneRows[boolean(plane > 0)][((y-1)<<shiftY-t.blockY)>>unitBits]
	return max(0, min(size, doneAfter(row, x<<shiftX-t.blockX)>>shiftX))
}

// doneAfter returns the number of complete samples from a position.
//
// Parameters:
//   - units: a bit for each unit.
//   - at: the position in the coding tree block.
func doneAfter(units uint32, at int) int {
	first := at >> unitBits
	return (first+bits.TrailingZeros32(^(units>>uint(first))))<<unitBits - at
}

// availableLeft returns the number of complete samples to the left of a position.
//
// Parameters:
//   - x, y: the position in the plane.
//   - size: the number of necessary samples.
//   - plane: the plane.
func (t *tree) availableLeft(x, y, size, plane int) int {
	shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
	isStart := x<<shiftX == t.blockX
	if isStart && !t.hasLeft {
		return 0
	}
	size = max(0, min(size, min(t.height, t.blockY+t.blockSize)>>shiftY-y))
	if isStart {
		return size
	}
	column := t.doneColumns[boolean(plane > 0)][((x-1)<<shiftX-t.blockX)>>unitBits]
	return min(size, doneAfter(column, y<<shiftY-t.blockY)>>shiftY)
}

// intraBlock is a block for the intra prediction in one plane.
type intraBlock struct {
	x, y, width, height int // In samples of the plane.
	plane               int
	mode                int // The mode after wideAngle.
	line                int // The distance of the row of adjacent samples.
	isMatrix            bool
	usesCorner          bool // The samples of the other side have an effect.
	isSmooth            bool // The interpolation uses the smooth filter.
	angle, inverse      int
}

// predictIntra makes the intra prediction of a block in one plane.
//
// Parameters:
//   - t: the tree with the current coding block.
//   - r: the area in the luma plane.
//   - plane: the plane.
func (p *samplePainter[P]) predictIntra(t *tree, r *rectangle, plane int) {
	c := &t.block
	b := intraBlock{
		x: r.x >> t.shiftX[plane], y: r.y >> t.shiftY[plane], width: r.width >> t.shiftX[plane], height: r.height >> t.shiftY[plane],
		plane: plane, mode: c.lumaMode, line: c.line, isMatrix: c.isMatrix,
	}
	if plane != planeY {
		b.mode, b.line, b.isMatrix = c.chromaMode, 0, c.isChromaMatrix
	}
	pix, stride := p.planes[plane].at(b.x, b.y), p.planes[plane].stride
	if b.isMatrix {
		left, above := p.readEdges(t, &b, c)
		p.predictMatrix(pix, stride, left, above, b.width, b.height, c.matrix, c.isMatrixTransposed)
		return
	}
	b.mode = c.wideAngle(b.width, b.height, plane, b.mode)
	b.usesCorner = b.width >= 4 && b.height >= 4 && b.line == 0 && !c.isDirect[plane] && cornerScale(b.width, b.height, b.mode) >= 0
	left, above := p.readEdges(t, &b, c)
	switch b.mode {
	case intraPlanar:
		predictPlanar(pix, stride, left, above, b.width, b.height)
	case intraDC:
		value := averageEdges(left, above, b.width, b.height)
		for y := range b.height {
			fill(pix[y*stride:][:b.width], value)
		}
	case intraVertical:
		for y := range b.height {
			copy(pix[y*stride:][:b.width], above[edgeOrigin:])
		}
	case intraHorizontal:
		for y := range b.height {
			fill(pix[y*stride:][:b.width], left[edgeOrigin+y])
		}
	default:
		p.predictAngle(pix, stride, left, above, &b)
		return
	}
	if b.usesCorner {
		p.addCorner(pix, stride, left, above, &b)
	}
}

// readEdges reads the adjacent samples of a block. The samples that are not available get the value of the nearest one.
//
// Parameters:
//   - t: the tree.
//   - b: the block.
//   - c: the coding block.
func (p *samplePainter[P]) readEdges(t *tree, b *intraBlock, c *block) (left, above *[edgeSize]P) {
	const o = edgeOrigin
	e := &p.edges
	width, height := b.width, b.height
	isWhole := c.parts == partsNone || b.plane != planeY
	usesFilter := !b.isMatrix && isSmoothed(b.mode)
	smooths := usesFilter && b.line == 0 && width*height > 32 && b.plane == planeY && isWhole
	leftSize, aboveSize := height, width
	leftRead, aboveRead := leftSize, aboveSize // The filter needs one more sample.
	isAngle := false
	switch {
	case b.isMatrix || b.mode == intraPlanar:
		leftSize, aboveSize = height+1, width+1
		leftRead, aboveRead = leftSize+boolean(smooths), aboveSize+boolean(smooths)
	case b.mode == intraDC:
	case b.mode == intraVertical:
		if !b.usesCorner {
			leftRead = 1
		}
	case b.mode == intraHorizontal:
		if !b.usesCorner {
			aboveRead = 1
		}
	default:
		isAngle = true
		leftSize, aboveSize = 2*height, 2*width
		if !isWhole {
			leftSize, aboveSize = c.height+height, c.width+width
		}
		leftRead, aboveRead = leftSize, aboveSize
		b.angle = angleOf(b.mode)
		b.inverse = inverseAngle(b.angle)
	}
	plane := &p.planes[b.plane]
	stride := plane.stride
	x, y := b.x-1-b.line, b.y-1-b.line // The column and the row of the adjacent samples.
	leftCount := t.availableLeft(b.x, b.y, leftRead, b.plane)
	aboveCount := t.availableAbove(b.x, b.y, aboveRead, b.plane)
	left, above = &e.left, &e.above
	if leftCount > 0 {
		from := plane.pix[b.y*stride+x:]
		for i := range leftCount {
			left[o+i] = from[i*stride]
		}
	}
	if aboveCount > 0 {
		copy(above[o:o+aboveCount], plane.pix[y*stride+b.x:])
	}
	corner := P(1) << uint(t.depth-1)
	hasCorner := t.findNeighbors(&rectangle{b.x << t.shiftX[b.plane], b.y << t.shiftY[b.plane], 0, 0}).aboveLeft
	if leftCount > 0 {
		corner = left[o]
	} else if aboveCount > 0 {
		corner = above[o]
	}
	for i := 1; i <= 1+b.line; i++ {
		left[o-i], above[o-i] = corner, corner
		if hasCorner {
			left[o-i], above[o-i] = plane.pix[(b.y-i)*stride+x], plane.pix[y*stride+b.x-i]
		}
	}
	fill(above[o+aboveCount:o+max(aboveRead, aboveCount)], above[o+aboveCount-1])
	fill(left[o+leftCount:o+max(leftRead, leftCount)], left[o+leftCount-1])
	if smooths {
		keepsLast := leftSize == leftRead
		value := P((uint32(left[o]) + 2*uint32(left[o-1]) + uint32(above[o]) + 2) >> 2)
		smoothEdge(&e.smoothLeft, left, leftRead, keepsLast)
		smoothEdge(&e.smoothAbove, above, aboveRead, keepsLast)
		left, above = &e.smoothLeft, &e.smoothAbove
		left[o-1], above[o-1] = value, value
	}
	if !isAngle {
		return left, above
	}
	if !usesFilter && b.line == 0 && isWhole && b.plane == planeY {
		distance := min(abs(b.mode-intraVertical), abs(b.mode-intraHorizontal))
		b.isSmooth = distance > [5]int{24, 14, 2, 0, 0}[(logarithm(width)+logarithm(height))>>1-2]
	}
	if b.mode >= intraDiagonal {
		extendEdge(above, left, b, aboveSize, width, height)
	} else {
		extendEdge(left, above, b, leftSize, height, width)
	}
	return left, above
}

// abs returns the absolute value.
//
// Parameters:
//   - v: the value.
func abs[T int | int32](v T) T { return max(v, -v) }

// smoothEdge applies a filter to the adjacent samples of one side.
//
// Parameters:
//   - to: the output.
//   - from: the samples.
//   - size: the number of samples.
//   - keepsLast: true if the last sample does not change.
func smoothEdge[P sample](to, from *[edgeSize]P, size int, keepsLast bool) {
	in := from[edgeOrigin-1:][:size+2]
	out := to[edgeOrigin:][:size]
	for i := range out {
		out[i] = P((uint32(in[i]) + 2*uint32(in[i+1]) + uint32(in[i+2]) + 2) >> 2)
	}
	if keepsLast {
		out[size-1] = in[size]
	}
}

// extendEdge adds the samples that the directions need before the first adjacent sample or after the last one.
//
// Parameters:
//   - main: the samples of the side that the directions use.
//   - other: the samples of the other side.
//   - b: the block.
//   - size: the number of samples in main.
//   - along: the size of the block along main.
//   - across: the size of the block along the other side.
func extendEdge[P sample](main, other *[edgeSize]P, b *intraBlock, size, along, across int) {
	if b.angle >= 0 {
		start := edgeOrigin + size
		fill(main[start:start+max(1, along/across)*b.line+2], main[start-1])
		return
	}
	start := edgeOrigin - 1 - b.line
	for x := -across; x < 0; x++ {
		main[start+x] = other[start+min((x*b.inverse+256)>>9, across)]
	}
}

// predictPlanar makes a prediction that changes linearly in the two directions.
//
// Parameters:
//   - pix, stride: the output.
//   - left, above: the adjacent samples.
//   - width, height: the size of the block.
func predictPlanar[P sample](pix []P, stride int, left, above *[edgeSize]P, width, height int) {
	const o = edgeOrigin
	widthBits, heightBits := uint(logarithm(width)), uint(logarithm(height))
	shift := widthBits + heightBits + 1
	bottom, right := int32(left[o+height]), int32(above[o+width])
	top := above[o:][:width]
	for y := range height {
		row := pix[y*stride:][:width]
		first := int32(left[o+y])
		down, base := int32(height-1-y), int32(y+1)*bottom
		for x, v := range top {
			vertical := (down*int32(v) + base) << widthBits
			horizontal := (int32(width-1-x)*first + int32(x+1)*right) << heightBits
			row[x] = P((vertical + horizontal + int32(width*height)) >> shift)
		}
	}
}

// averageEdges returns the mean value of the adjacent samples of the longer side, or of the two sides of a square block.
//
// Parameters:
//   - left, above: the adjacent samples.
//   - width, height: the size of the block.
func averageEdges[P sample](left, above *[edgeSize]P, width, height int) P {
	sum, count := uint32(0), 0
	if width >= height {
		for _, v := range above[edgeOrigin:][:width] {
			sum += uint32(v)
		}
		count = width
	}
	if width <= height {
		for _, v := range left[edgeOrigin:][:height] {
			sum += uint32(v)
		}
		count += height
	}
	return P((sum + uint32(count/2)) >> uint(logarithm(count)))
}

// addCorner changes the samples near the edges of a block without a direction, or with the vertical or horizontal direction.
//
// Parameters:
//   - pix, stride: the prediction.
//   - left, above: the adjacent samples.
//   - b: the block.
func (p *samplePainter[P]) addCorner(pix []P, stride int, left, above *[edgeSize]P, b *intraBlock) {
	const o = edgeOrigin
	scale := uint(cornerScale(b.width, b.height, b.mode))
	// The weight becomes 0 after six steps.
	width, height := min(b.width, 3<<scale), min(b.height, 3<<scale)
	corner := int32(above[o-1])
	switch b.mode {
	case intraVertical:
		for y := range b.height {
			difference := int32(left[o+y]) - int32(left[o-1])
			for x, v := range pix[y*stride:][:width] {
				pix[y*stride+x] = limit[P](int32(v)+((32>>(uint(x)<<1>>scale)*difference+32)>>6), p.most)
			}
		}
	case intraHorizontal:
		for y := range height {
			weight := int32(32) >> (uint(y) << 1 >> scale)
			row := pix[y*stride:][:b.width]
			for x, v := range row {
				row[x] = limit[P](int32(v)+((weight*(int32(above[o+x])-corner)+32)>>6), p.most)
			}
		}
	default:
		for y := range b.height {
			weight := int32(32) >> min(uint(y)<<1>>scale, 31)
			row := pix[y*stride:][:b.width]
			if y >= height {
				row = row[:width]
			}
			for x, v := range row {
				v, side := int32(v), int32(32)>>min(uint(x)<<1>>scale, 31)
				row[x] = limit[P](v+((side*(int32(left[o+y])-v)+weight*(int32(above[o+x])-v)+32)>>6), p.most)
			}
		}
	}
}

// predictAngle makes a prediction with a direction.
//
// Parameters:
//   - pix, stride: the output.
//   - left, above: the adjacent samples.
//   - b: the block.
func (p *samplePainter[P]) predictAngle(pix []P, stride int, left, above *[edgeSize]P, b *intraBlock) {
	scale := -1
	if b.usesCorner {
		scale = cornerScale(b.width, b.height, b.mode)
	}
	if b.mode >= intraDiagonal {
		p.predictRows(pix, stride, above, left, b, b.width, b.height, scale)
		return
	}
	// The modes near the horizontal direction are the same as the others if the rows become columns.
	p.predictRows(p.turned[:], b.height, left, above, b, b.height, b.width, scale)
	for y := range b.height {
		row := pix[y*stride:][:b.width]
		for x := range row {
			row[x] = p.turned[x*b.height+y]
		}
	}
}

// predictRows makes a prediction with a direction near the vertical one.
//
// Parameters:
//   - pix, stride: the output.
//   - main: the samples that the direction uses.
//   - other: the samples of the other side.
//   - b: the block.
//   - width, height: the size of the output.
//   - scale: the logarithm of the size of the area in which the other side has an effect, or -1.
func (p *samplePainter[P]) predictRows(pix []P, stride int, main, other *[edgeSize]P, b *intraBlock, width, height, scale int) {
	position := (1 + b.line) * b.angle
	for y := range height {
		row := pix[y*stride:][:width]
		from := main[edgeOrigin-1+position>>5:][:width+3]
		fraction := position & 31
		position += b.angle
		switch {
		case fraction == 0 && !b.isSmooth:
			copy(row, from[1:])
		case b.plane == planeY:
			f := constants.chroma[0][fraction]
			if b.isSmooth {
				half := int8(fraction >> 1)
				f = [4]int8{16 - half, 32 - half, 16 + half, half}
			}
			f0, f1, f2, f3 := int32(f[0]), int32(f[1]), int32(f[2]), int32(f[3])
			for x := range row {
				in := from[x : x+4 : x+4]
				row[x] = limit[P]((int32(in[0])*f0+int32(in[1])*f1+int32(in[2])*f2+int32(in[3])*f3+32)>>6, p.most)
			}
		default:
			for x := range row {
				row[x] = P((uint32(32-fraction)*uint32(from[x+1]) + uint32(fraction)*uint32(from[x+2]) + 16) >> 5)
			}
		}
		if scale < 0 {
			continue
		}
		for x := range min(width, 3<<uint(scale)) {
			v := int32(row[x])
			side := int32(other[edgeOrigin+y+(256+(x+1)*b.inverse)>>9])
			row[x] = limit[P](v+(((side-v)*(32>>(uint(x)<<1>>uint(scale)))+32)>>6), p.most)
		}
	}
}

// predictMatrix makes a prediction from the product of the adjacent samples and a matrix.
//
// Parameters:
//   - pix, stride: the output.
//   - left, above: the adjacent samples.
//   - width, height: the size of the block.
//   - number: the number of the matrix.
//   - isTransposed: true if the rows of the matrix are the columns of the block.
func (p *samplePainter[P]) predictMatrix(pix []P, stride int, left, above *[edgeSize]P, width, height, number int, isTransposed bool) {
	inputs, size, count := 4, 4, 8 // The samples of each side, the size of the small prediction, and the number of factors.
	var matrix []uint8
	switch {
	case width == 4 && height == 4:
		inputs, count = 2, 4
		matrix = constants.matrix4[min(number, 15)][:]
	case width == 4 || height == 4 || width == 8 && height == 8:
		matrix = constants.matrix8[min(number, 7)][:]
	default:
		size, count = 8, 7
		matrix = constants.matrix16[min(number, 5)][:]
	}
	var in [9]int32
	first, second := above[edgeOrigin:][:width], left[edgeOrigin:][:height]
	if isTransposed {
		first, second = second, first
	}
	averageGroups(in[:inputs], first)
	averageGroups(in[inputs:2*inputs], second)
	base := in[0]
	if size == 8 {
		copy(in[:], in[1:])
		in[0] -= base
	} else {
		in[0] = (p.most+1)/2 - base
	}
	sum := in[0]
	for i := 1; i < count; i++ {
		in[i] -= base
		sum += in[i]
	}
	offset := 32 - 32*sum
	stepX, stepY := width/size, height/size
	for y := range size {
		for x := range size {
			v := offset
			for i, f := range matrix[:count] {
				v += in[i] * int32(f)
			}
			matrix = matrix[count:]
			atX, atY := x, y
			if isTransposed {
				atX, atY = y, x
			}
			pix[((atY+1)*stepY-1)*stride+(atX+1)*stepX-1] = limit[P](v>>6+base, p.most)
		}
	}
	// The other samples are between the samples of the small prediction.
	if stepX > 1 {
		for y := stepY - 1; y < height; y += stepY {
			spread(pix[y*stride:], 1, left[edgeOrigin+y], stepX, size)
		}
	}
	if stepY > 1 {
		for x := range width {
			spread(pix[x:], stride, above[edgeOrigin+x], stepY, size)
		}
	}
}

// averageGroups calculates the mean value of each group of samples.
//
// Parameters:
//   - to: the output. Its size is the number of groups.
//   - from: the samples.
func averageGroups[P sample](to []int32, from []P) {
	size := len(from) / len(to)
	for i := range to {
		sum := int32(size / 2)
		for _, v := range from[i*size:][:size] {
			sum += int32(v)
		}
		to[i] = sum >> uint(logarithm(size))
	}
}

// spread calculates the samples between those of a small prediction.
//
// Parameters:
//   - pix: the row or the column.
//   - step: the distance between two samples.
//   - before: the adjacent sample.
//   - factor: the distance between two samples of the small prediction.
//   - count: the number of samples of the small prediction.
func spread[P sample](pix []P, step int, before P, factor, count int) {
	bits := uint(logarithm(factor))
	for i := range count {
		start := i * factor * step
		after := pix[start+(factor-1)*step]
		for k := 1; k < factor; k++ {
			pix[start+(k-1)*step] = P((int32(factor-k)*int32(before) + int32(k)*int32(after) + int32(factor/2)) >> bits)
		}
		before = after
	}
}

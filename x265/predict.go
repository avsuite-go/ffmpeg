// The predictions in the x265 encoder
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

// Ported to Go from common/predict.cpp and common/predict.h in x265 4.2, commit e444744c.

package x265

import "github.com/avsuite-go/kernels/ffmpeg/h26x"

// predictor makes the predictions of the coding units.
type predictor[P sample] struct {
	depth      int
	limit      int                                 // The largest value of a pixel.
	recon      *picture[P]                         // The decoded pixels of the current picture.
	references *[2][maxReferences + 1]reference[P] // The pictures for the predictions.
	memory     interpolationMemory                 // The predictions with more bits than a pixel.
	edge       [2][maxEdge]P                       // The samples at the edge of a block, and the same samples after a filter.
	line       [5 * maxCUSize]P
	intra      intraMemory[P]
}

// initialize allocates the buffers.
//
// Parameters:
//   - p: The settings.
func (r *predictor[P]) initialize(p *Parameters) {
	r.depth, r.limit = p.BitDepth, 1<<p.BitDepth-1
}

// region is the position and the size of a prediction unit.
type region struct {
	x, y          int // The position in the picture.
	part          int // The position in the coding unit.
	width, height int
}

// regionOf returns the position and the size of a prediction unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
func (c *cuData) regionOf(pu int) region {
	part, width, height := c.partSize(pu)
	return region{c.x + int(zscanToX[part]), c.y + int(zscanToY[part]), part, width, height}
}

// predictInter makes the prediction of a prediction unit from other pictures.
//
// Parameters:
//   - c: The coding unit.
//   - u: The prediction unit.
//   - dst: The output.
//   - luma, chroma: True to make the planes for the brightness and for the colors.
func (r *predictor[P]) predictInter(c *cuData, u region, dst *block[P], luma, chroma bool) {
	first, last := toInt(!luma), 1
	if chroma {
		last = dst.count
	}
	s := c.slice
	weighted := s.hasWeights()
	var used [2]*[3]weight
	var from [2]*picture[P]
	var mv [2]vector
	for list := range 2 {
		ref := int(c.ref[list][u.part])
		if ref < 0 || list == 1 && !s.isB() {
			continue
		}
		mv[list] = c.clipVector(c.mv[list][u.part])
		used[list], from[list] = &s.weights[list][ref], r.references[list][ref].recon
	}
	if from[0] != nil && from[1] != nil {
		weighted = weighted && (used[0][0].present || used[1][0].present)
		for i := first; i < last; i++ {
			for list := range 2 {
				r.compensatePrecise(list, i, from[list], u, mv[list])
			}
			var sum *h26x.Weights
			if weighted {
				wa, wb := &used[0][i], &used[1][i]
				shift := wa.log2Denominator + interpolationPrecision - r.depth + 1
				round := (1 + (wa.offset+wb.offset)<<(r.depth-8)) << (shift - 1)
				sum = &h26x.Weights{First: int32(wa.scale), Second: int32(wb.scale), Offset: int32(round), Shift: uint(shift)}
			}
			r.finish(dst, i, u, sum)
		}
		return
	}
	list := toInt(from[0] == nil)
	for i := first; i < last; i++ {
		if !weighted || !used[list][0].present {
			r.compensate(dst, i, from[list], u, mv[list])
			continue
		}
		r.compensatePrecise(0, i, from[list], u, mv[list])
		weight := &used[list][i]
		shift := weight.log2Denominator + interpolationPrecision - r.depth
		offset := 1<<(shift-1) + weight.offset<<(r.depth-8+shift)
		r.finish(dst, i, u, &h26x.Weights{First: int32(weight.scale), Offset: int32(offset), Shift: uint(shift)})
	}
}

// finish makes the pixels of a prediction from the two precise predictions.
//
// Parameters:
//   - dst: The output.
//   - i: The number of the plane.
//   - u: The prediction unit.
//   - sum: The factors for the two predictions, or nil for the mean.
func (r *predictor[P]) finish(dst *block[P], i int, u region, sum *h26x.Weights) {
	w, h := dst.area(i, u.width, u.height)
	to, a, b := h26x.Block[P]{Pix: dst.from(i, u.part), Stride: dst.strides[i]}, r.memory.block(0), r.memory.block(1)
	if sum == nil {
		h26x.Best[P]().Average(to, a, b, w, h, uint(interpolationPrecision+1-r.depth), int32(r.limit))
		return
	}
	h26x.Best[P]().MixWeighted(to, a, b, w, h, *sum, int32(r.limit))
}

// motionFilters selects the filters for a vector.
//
// Parameters:
//   - plane: The number of the plane.
//   - shiftX, shiftY: The logarithm of the size of a pixel in the color planes.
//   - mv: The vector.
//
// The function returns the filters, or nil for a full position, and the vector in full pixels.
func motionFilters(plane, shiftX, shiftY int, mv vector) (across, down *interpolationFilter, x, y int) {
	if plane == 0 {
		if f := mv.x & 3; f != 0 {
			across = &lumaFilters[f]
		}
		if f := mv.y & 3; f != 0 {
			down = &lumaFilters[f]
		}
		return across, down, int(mv.x >> 2), int(mv.y >> 2)
	}
	mx, my := mv.x<<(1-shiftX), mv.y<<(1-shiftY)
	if f := mx & 7; f != 0 {
		across = &chromaFilters[f]
	}
	if f := my & 7; f != 0 {
		down = &chromaFilters[f]
	}
	return across, down, int(mx >> 3), int(my >> 3)
}

// compensate makes a prediction from one picture.
//
// Parameters:
//   - dst: The output.
//   - i: The number of the plane.
//   - src: The picture.
//   - u: The prediction unit.
//   - mv: The vector.
func (r *predictor[P]) compensate(dst *block[P], i int, src *picture[P], u region, mv vector) {
	across, down, x, y := motionFilters(i, src.shiftX, src.shiftY, mv)
	w, h := dst.area(i, u.width, u.height)
	from := &src.planes[i]
	fastest[P]().interpolate(dst.from(i, u.part), dst.strides[i], from.pix, src.at(i, u.x, u.y)+y*from.stride+x, from.stride,
		across, down, w, h, r.depth, &r.memory)
}

// compensatePrecise makes a prediction from one picture with more bits than a pixel.
//
// Parameters:
//   - list: The number of the output in the memory.
//   - i, src, u, mv: Refer to compensate.
func (r *predictor[P]) compensatePrecise(list, i int, src *picture[P], u region, mv vector) {
	across, down, x, y := motionFilters(i, src.shiftX, src.shiftY, mv)
	from := &src.planes[i]
	w, h := u.width, u.height
	if i != 0 {
		w, h = w>>src.shiftX, h>>src.shiftY
	}
	fastest[P]().precise(list, from.pix, src.at(i, u.x, u.y)+y*from.stride+x, from.stride, across, down, w, h, r.depth, &r.memory)
}

// intraNeighbors tells which samples at the edge of a block are available.
type intraNeighbors struct {
	count         int // The number of available units.
	above, left   int // The number of units above and at the left side.
	width, height int // The size of a unit in the plane.
	size          int // The size of the block.
	// The flags start with the lowest unit at the left side. The unit at the corner has the index "left".
	available [4*rasterSize + 1]bool
}

// findNeighbors finds the samples that are available at the edge of a block.
//
// Parameters:
//   - c: The coding unit.
//   - part: The position of the block in the coding unit.
//   - depth: The depth of the transform.
//   - luma: True for the plane of the brightness.
//   - n: The output.
func findNeighbors(c *cuData, part, depth int, luma bool, n *intraNeighbors) {
	log2Size := int(c.log2Size[0]) - depth
	n.width, n.height = unitSize, unitSize
	if !luma {
		log2Size -= c.shiftX
		n.width, n.height = unitSize>>c.shiftX, unitSize>>c.shiftY
	}
	n.size = 1 << log2Size
	columns, rows := n.size/n.width, n.size/n.height
	n.above, n.left = 2*columns, 2*rows

	first := c.part + part
	raster := int(zscanToRaster[first])
	constrained := !c.slice.isIntra() && c.slice.pps.constrainedIntra
	n.count = 0
	set := func(index int, cu *cuData, at int) {
		ok := cu != nil && (!constrained || cu.isIntra(at))
		n.available[index] = ok
		n.count += toInt(ok)
	}
	cu, at := c.aboveLeftOf(first)
	set(n.left, cu, at)
	for i := range columns {
		cu, at = c.aboveOf(int(rasterToZscan[raster+i]))
		set(n.left+1+i, cu, at)
	}
	corner := int(rasterToZscan[raster+columns-1])
	for i := range columns {
		cu, at = c.aboveRightOf(corner, i+1)
		set(n.left+1+columns+i, cu, at)
	}
	for i := range rows {
		cu, at = c.leftOf(int(rasterToZscan[raster+i*rasterSize]))
		set(n.left-1-i, cu, at)
	}
	corner = int(rasterToZscan[raster+(rows-1)*rasterSize])
	for i := range rows {
		cu, at = c.belowLeftOf(corner, i+1)
		set(rows-1-i, cu, at)
	}
}

// loadEdge reads the samples at the edge of a block.
//
// Parameters:
//   - from: The plane of the decoded picture.
//   - origin: The position of the first pixel of the block.
//   - n: The available samples.
func (r *predictor[P]) loadEdge(from *plane[P], origin int, n *intraNeighbors) {
	dst, pix, stride, size := r.edge[0][:4*n.size+1], from.pix, from.stride, 2*n.size
	switch n.count {
	case 0:
		fill(dst, P(1<<(r.depth-1)))
		return
	case n.above + n.left + 1:
		copy(dst, pix[origin-stride-1:][:size+1])
		for i := range size {
			dst[size+1+i] = pix[origin-1+i*stride]
		}
		return
	}
	// The line starts with the lowest sample at the left side. The corner has the width of one unit.
	line, column := r.line[:], n.left*n.height
	for i := range column {
		line[column-1-i] = pix[origin-1+i*stride]
	}
	fill(line[column:column+n.width], pix[origin-stride-1])
	copy(line[column+n.width:], pix[origin-stride:][:n.above*n.width])

	// Each unit that is not available gets the last sample of the unit before it.
	units := n.left + n.above + 1
	position := func(unit int) int {
		if unit < n.left {
			return unit * n.height
		}
		return column + (unit-n.left)*n.width
	}
	first := 0
	for !n.available[first] {
		first++
	}
	fill(line[:position(first)], line[position(first)])
	for i := first + 1; i < units; i++ {
		if !n.available[i] {
			at := position(i)
			fill(line[at:position(i+1)], line[at-1])
		}
	}
	copy(dst, line[column+n.width-1:][:size+1])
	for i := range size {
		dst[size+1+i] = line[column-1-i]
	}
}

// prepareLuma reads the samples at the edge of a block of the brightness, and applies the filter if a mode needs it.
//
// Parameters:
//   - c: The coding unit.
//   - part: The position of the block in the coding unit.
//   - n: The available samples.
//   - mode: The mode, or -1 for all modes.
func (r *predictor[P]) prepareLuma(c *cuData, part int, n *intraNeighbors, mode int) {
	at := r.recon.at(0, c.x+int(zscanToX[part]), c.y+int(zscanToY[part]))
	r.loadEdge(&r.recon.planes[0], at, n)
	if mode >= 0 && int(intraFilterFlags[mode])&n.size == 0 || mode < 0 && (n.size == 4 || n.size == maxCUSize) {
		return
	}
	r.smooth(n.size, c.slice.sps.strongIntra)
}

// smooth applies the filter to the samples at the edge of a block.
//
// Parameters:
//   - size: The size of the block.
//   - strong: True to use straight lines for large blocks that are almost flat.
func (r *predictor[P]) smooth(size int, strong bool) {
	edge, out, n := &r.edge[0], &r.edge[1], 2*size
	if strong && size == 32 {
		threshold := 1 << (r.depth - 5)
		corner, top, left := int(edge[0]), int(edge[n]), int(edge[2*n])
		if abs(corner+top-int(edge[32])*2) < threshold && abs(corner+left-int(edge[n+32])*2) < threshold {
			start := corner<<6 + size
			out[0], out[n], out[2*n] = edge[0], edge[n], edge[2*n]
			for i := 1; i < n; i++ {
				out[i] = P((start + (top-corner)*i) >> 6)
				out[n+i] = P((start + (left-corner)*i) >> 6)
			}
			return
		}
	}
	smoothEdge(out[:], edge[:], size)
}

// prepareChroma reads the samples at the edge of a block of a color plane.
//
// Parameters:
//   - c, part, n: Refer to prepareLuma.
//   - plane: The number of the plane.
func (r *predictor[P]) prepareChroma(c *cuData, part int, n *intraNeighbors, plane int) {
	at := r.recon.at(plane, c.x+int(zscanToX[part]), c.y+int(zscanToY[part]))
	r.loadEdge(&r.recon.planes[plane], at, n)
	if c.format == chroma444 {
		smoothEdge(r.edge[1][:], r.edge[0][:], n.size)
	}
}

// predictLuma makes a prediction of the brightness from the samples at the edge.
//
// Parameters:
//   - mode: The mode.
//   - dst, stride: The output and the distance between its rows.
//   - size: The size of the block.
func (r *predictor[P]) predictLuma(mode int, dst []P, stride, size int) {
	filter := toInt(int(intraFilterFlags[mode])&size != 0)
	predictIntra(dst, stride, r.edge[filter][:], size, mode, size <= 16, r.limit, &r.intra)
}

// predictChroma makes a prediction of a color plane from the samples at the edge.
//
// Parameters:
//   - mode, dst, stride, size: Refer to predictLuma.
//   - full: True if the color planes have the size of the plane for the brightness.
func (r *predictor[P]) predictChroma(mode int, dst []P, stride, size int, full bool) {
	filter := toInt(full && int(intraFilterFlags[mode])&size != 0)
	predictIntra(dst, stride, r.edge[filter][:], size, mode, false, r.limit, &r.intra)
}

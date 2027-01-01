// The adaptive quantizer in the lookahead of the x265 encoder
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

// Ported to Go from encoder/slicetype.cpp and common/common.cpp in x265 4.2, commit e444744c.

package x265

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// inverseSteps has the fraction of a quantizer step for 64 parts of an octave.
var inverseSteps = [64]uint8{
	0, 3, 6, 8, 11, 14, 17, 20, 23, 26, 29, 32, 36, 39, 42, 45,
	48, 52, 55, 58, 62, 65, 69, 72, 76, 80, 83, 87, 91, 94, 98, 102,
	106, 110, 114, 118, 122, 126, 130, 135, 139, 143, 147, 152, 156, 161, 165, 170,
	175, 179, 184, 189, 194, 198, 203, 208, 214, 219, 224, 229, 234, 240, 245, 250,
}

// inverseStep returns the inverse of the quantizer step for a change of the quantizer, with 8 bits for the fraction.
//
// Parameters:
//   - change: The change of the quantizer.
func inverseStep(change float64) int32 {
	i := int(float64(change*float64(float32(-64)/float32(6))) + 512.5)
	switch {
	case i < 0:
		return 0
	case i > 1023:
		return 0xffff
	}
	return (int32(inverseSteps[i&63]) + 256) << (i >> 6) >> 8
}

// forBlocks calls a function for the position of each block in a picture.
//
// Parameters:
//   - width, height: The size of the picture.
//   - unit: The size of a block.
//   - do: This function gets the number and the position of a block.
func forBlocks(width, height, unit int, do func(block, x, y int)) {
	block := 0
	for y := 0; y < height; y += unit {
		for x := 0; x < width; x += unit {
			do(block, x, y)
			block++
		}
	}
}

// energyOf returns the energy of a block without its mean value. It also adds the sums of the block to the sums of the
// plane.
//
// Parameters:
//   - plane: The number of the plane.
//   - pix, stride: The pixels and the distance between two rows.
//   - size: The size of the block.
func energyOf[P sample](low *lowResolution, plane int, pix []P, stride, size int) uint32 {
	sum, squares := variance(pix, stride, size)
	low.sums[plane] += uint64(sum)
	low.squares[plane] += uint64(squares)
	return squares - uint32(uint64(sum)*uint64(sum)>>(2*log2(size)))
}

// blockEnergy returns the energy of a block in all planes.
//
// Parameters:
//   - x, y: The position of the block.
//   - unit: The size of the block.
func (f *frame[P]) blockEnergy(x, y, unit int) (energy uint32) {
	for i := range f.source.planeCount() {
		size := unit
		if i != 0 && f.source.format != chroma444 {
			size /= 2
		}
		plane := &f.source.planes[i]
		energy += energyOf(&f.low, i, plane.pix[f.source.at(i, x, y):], plane.stride, size)
	}
	return energy
}

// quantUnit returns the size of a block with its own quantizer. The results of the lookahead use this size.
func (p *Parameters) quantUnit() int {
	if p.Rate.QuantGroupSize == 8 {
		return 8
	}
	return 16
}

// usesSavedTree returns true if the changes of the quantizer for a frame come from the file of an earlier pass.
func (f *frameInfo) usesSavedTree() bool {
	return f.params.Rate.StatRead && f.params.Rate.CUTree && f.low.kind != typeB
}

// adaptQuantizer calculates the changes of the quantizer for the blocks of a frame.
//
// Parameters:
//   - f: The frame.
func (w *lookaheadWorker[P]) adaptQuantizer(f *frame[P]) {
	p, low := f.params, &f.low
	low.sums, low.squares = [3]uint64{}, [3]uint64{}
	width, height, unit := p.Width, p.Height, p.quantUnit()
	weights := p.WeightedP || p.WeightedB
	measure := func() {
		forBlocks(width, height, unit, func(_, x, y int) { f.blockEnergy(x, y, unit) })
	}
	switch {
	case f.usesSavedTree():
		if weights {
			measure()
		}
	case p.Rate.AQMode == aqNone || p.Rate.AQStrength == 0:
		if p.Rate.AQMode != aqNone {
			f.copyOffsets()
		}
		if weights {
			measure()
		}
	case p.Rate.HEVCAQ:
		f.adaptLayers()
	default:
		w.adaptBlocks(f)
	}
	if unit == 8 && !f.usesSavedTree() {
		f.joinScales()
	}
	if weights {
		width, height = (width+8)&^15, (height+8)&^15
		for i := range low.squares {
			count := uint64(width>>f.source.shiftX) * uint64(height>>f.source.shiftY)
			if i == 0 {
				count = uint64(width * height)
			}
			if count != 0 {
				low.squares[i] -= (low.sums[i]*low.sums[i] + count/2) / count
			}
		}
	}
	if p.Fades {
		low.variance = 0
		// The original encoder does not set this sum to 0 for each row.
		sum := uint64(0)
		for y := 0; y < height; y += unit {
			for x := 0; x < width; x += unit {
				sum += uint64(f.blockEnergy(x, y, unit))
			}
			low.variance += float64(sum / uint64(width))
		}
		low.variance /= float64(height)
	}
}

// joinScales calculates the mean factors for the groups of four small blocks.
func (f *frame[P]) joinScales() {
	low := &f.low
	for y := range low.rows {
		for x := range low.columns {
			at := x*2 + y*low.columns*4
			from, below := low.inverseScales[at:], low.inverseScales[at+low.columns*2:]
			low.halfScales[y*low.columns+x] = (from[0] + from[1] + below[0] + below[1]) / 4
		}
	}
}

// copyOffsets sets the changes of the quantizer to the values from the caller.
func (f *frame[P]) copyOffsets() {
	for i := range f.low.aqOffsets {
		offset := 0.0
		if f.quantOffsets != nil {
			offset = float64(f.quantOffsets[i])
		}
		f.low.aqOffsets[i], f.low.treeOffsets[i], f.low.inverseScales[i] = offset, offset, inverseStep(offset)
	}
}

// adaptBlocks calculates the changes of the quantizer from the energy of each block.
//
// Parameters:
//   - f: The frame.
func (w *lookaheadWorker[P]) adaptBlocks(f *frame[P]) {
	p, low, unit := f.params, &f.low, f.params.quantUnit()
	first, second := float32(14.427), 11.0 // The mean energy for the two types of methods.
	if unit == 8 {
		first, second = 11.427, 8
	}
	mode := p.Rate.AQMode
	mean, strength := 0.0, float64(p.Rate.AQStrength*float64(float32(1.0397)))
	if mode != aqVariance {
		if mode == aqEdge {
			w.findEdges(f)
		}
		squares := 0.0
		correction := 1 / float64(int(1)<<(2*(p.BitDepth-8)))
		forBlocks(p.Width, p.Height, unit, func(block, x, y int) {
			energy := f.blockEnergy(x, y, unit)
			if mode == aqEdge {
				density, angle := w.edgeDensity(f, x, y, unit)
				low.edgeInclined[block] = 0
				if density != 0 {
					energy = density
					// The blocks with an edge near 45 or 135 degrees get a larger quantizer.
					low.edgeInclined[block] = int32(toInt(angle >= 30 && angle <= 60 || angle >= 120 && angle <= 150))
				}
			}
			v := libm.Pow(float64(float64(energy)*correction)+1, 0.1)
			low.treeOffsets[block] = v
			mean += v
			squares += float64(v * v)
		})
		count := float64(len(low.treeOffsets))
		mean /= count
		squares /= count
		strength = p.Rate.AQStrength * mean
		mean -= 0.5 * (squares - second) / mean
	}
	forBlocks(p.Width, p.Height, unit, func(block, x, y int) {
		v := low.treeOffsets[block]
		switch mode {
		case aqAutoVarianceBiased:
			v = float64(strength*(v-mean)) + float64(p.Rate.AQStrength*(1-second/float64(v*v)))
		case aqAutoVariance:
			v = strength * (v - mean)
		case aqEdge:
			if low.edgeInclined[block] != 0 && v-mean > 0 {
				v = (strength + 0.5) * (v - mean)
			} else {
				v = strength * (v - mean)
			}
		default:
			energy := f.blockEnergy(x, y, unit)
			v = strength * (libm.Log2(float64(max(energy, 1))) - float64(first+float32(2*(p.BitDepth-8))))
		}
		if p.HDR10Optimize {
			plane := &f.source.planes[0]
			sum, _ := variance(plane.pix[plane.at(x, y):], plane.stride, unit)
			v += brightnessOffset(int(sum) / (unit * unit))
		}
		if f.quantOffsets != nil {
			v += float64(f.quantOffsets[block])
		}
		low.aqOffsets[block], low.treeOffsets[block], low.inverseScales[block] = v, v, inverseStep(v)
	})
}

// brightnessOffset returns the change of the quantizer for a block of a picture with a high dynamic range.
//
// Parameters:
//   - mean: The mean brightness of the block.
func brightnessOffset(mean int) float64 {
	offset := 3.0
	for i, limit := range [...]int{301, 367, 434, 501, 567, 634, 701, 767, 834} {
		if mean < limit {
			break
		}
		offset = float64(2 - i)
	}
	return offset
}

// adaptationDepths tells which sizes of the blocks the method of the reference encoder uses. The indexes are the size of
// the coding tree unit, the size of a block with its own quantizer and the size of the block, from large to small.
var adaptationDepths = [3][4][4]bool{
	{{true, false, true}, {true, true, true}, {true, true, true}, {true, true, true, true}},
	{{true, true}, {true, true}, {true, true, true}},
	{{true}, {true, true}},
}

// adaptationLayer has the changes of the quantizer for one size of the blocks.
type adaptationLayer struct {
	size          int // The size of a block.
	columns, rows int
	activity      []float64
	offsets       []float64
	tree          []float64
}

// allocateLayers allocates the data for the method of the reference encoder.
func (l *lowResolution) allocateLayers(p *Parameters) {
	log2Size := log2(p.MaxCUSize)
	for depth, present := range adaptationDepths[6-log2Size][log2Size-log2(p.Rate.QuantGroupSize)] {
		if !present {
			continue
		}
		size := p.MaxCUSize >> depth
		layer := &l.layers[depth]
		layer.size, layer.columns, layer.rows = size, (p.Width+size-1)/size, (p.Height+size-1)/size
		count := max(layer.columns*layer.rows, l.columns*l.rows*(16/size)*(16/size))
		layer.activity, layer.offsets, layer.tree = make([]float64, count), make([]float64, count), make([]float64, count)
		l.smallest = layer
		l.layerCount++
	}
	if p.Rate.QuantGroupSize == 8 {
		l.treeSmall = make([]float64, l.columns*l.rows*4)
	}
}

// adaptLayers calculates the changes of the quantizer as the reference encoder does. It compares the activity of each
// block with the mean activity.
func (f *frame[P]) adaptLayers() {
	p, low := f.params, &f.low
	scale := libm.Pow(2, p.Rate.AdaptationRange/6)
	for i := range low.layers {
		layer := &low.layers[i]
		if layer.size == 0 {
			continue
		}
		sum := 0.0
		forBlocks(p.Width, p.Height, layer.size, func(block, x, y int) {
			activity := 1 + f.lowestVariance(x, y, min(layer.size, p.Width-x), min(layer.size, p.Height-y))
			layer.activity[block] = activity
			sum += activity
		})
		mean := sum / float64(layer.columns*layer.rows)
		for block := range layer.columns * layer.rows {
			activity := layer.activity[block]
			normal := (float64(scale*activity) + mean) / (activity + float64(scale*mean))
			offset := libm.Log2(normal) * 6
			layer.offsets[block], layer.tree[block] = offset, offset
		}
	}
	forBlocks(p.Width, p.Height, low.smallest.size, func(block, x, y int) {
		low.inverseScales[block] = inverseStep(low.smallest.offsets[block])
		f.blockEnergy(x, y, p.quantUnit())
	})
}

// lowestVariance returns the smallest variance of the brightness in the four quarters of a block.
//
// Parameters:
//   - x, y: The position of the block.
//   - width, height: The size of the block.
func (f *frame[P]) lowestVariance(x, y, width, height int) float64 {
	plane, w, h := &f.source.planes[0], width/2, height/2
	lowest := math.MaxFloat64
	for i := range 4 {
		sum, squares := uint64(0), uint64(0)
		for row := range h {
			for _, v := range plane.pix[plane.at(x+i&1*w, y+i>>1*h+row):][:w] {
				sum += uint64(v)
				squares += uint64(v) * uint64(v)
			}
		}
		count := float64(w * h)
		mean := float64(sum) / count
		lowest = min(lowest, float64(squares)/count-float64(mean*mean))
	}
	return lowest
}

// edgeThreshold returns the smallest gradient of an edge.
//
// Parameters:
//   - depth: The number of bits of a pixel.
func edgeThreshold(depth int) float32 {
	if depth == 8 {
		return 255
	}
	return 1023
}

// edgeFinder has the results of the search for edges.
type edgeFinder[P sample] struct {
	stride int
	smooth []P // The picture after a small filter.
	edges  []P // The largest value for an edge, or 0.
	angles []P // The directions of the edges, in degrees.
}

// findEdges finds the edges in the brightness of a frame.
//
// Parameters:
//   - f: The frame.
func (w *lookaheadWorker[P]) findEdges(f *frame[P]) {
	p, source, e := f.params, &f.source.planes[0], &w.edges
	width, height := p.Width, p.Height
	e.stride = roundUp(width, 16)
	if size := e.stride * roundUp(height, 16); e.smooth == nil {
		e.smooth, e.edges, e.angles = make([]P, size), make([]P, size), make([]P, size)
	} else {
		clear(e.angles)
	}
	copyBlock(e.edges, e.stride, source.pix[source.origin:], source.stride, width, height)
	copyBlock(e.smooth, e.stride, source.pix[source.origin:], source.stride, width, height)
	factors := [5][5]int32{{2, 4, 5, 4, 2}, {4, 9, 12, 9, 4}, {5, 12, 15, 12, 5}, {4, 9, 12, 9, 4}, {2, 4, 5, 4, 2}}
	for y := 2; y < height-2; y++ {
		for x := 2; x < width-2; x++ {
			sum := int32(0)
			for i, row := range factors {
				near := source.pix[source.at(x-2, y-2+i):][:5]
				for k, factor := range row {
					sum += factor * int32(near[k])
				}
			}
			e.smooth[y*e.stride+x] = P(sum / 159)
		}
	}
	limit := edgeThreshold(p.BitDepth)
	markEdges(e.edges, e.angles, e.stride, e.smooth, e.stride, width, height, limit, P(limit))
	if p.RecursionSkip == recursionSkipEdge {
		for y := range height {
			row := f.edges.row(y)
			for x, v := range e.edges[y*e.stride:][:width] {
				row[x] = v >> (log2(int(limit)))
			}
		}
	}
}

// markEdges finds the edges with a Scharr filter. It does not examine the pixels at the sides.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - angles: The function puts the directions of the edges here, in degrees. It can be nil.
//   - src, strideS: The picture and the distance between its rows.
//   - width, height: The size of the picture.
//   - limit: The smallest gradient of an edge.
//   - mark: The output for an edge.
func markEdges[P sample](dst, angles []P, strideD int, src []P, strideS, width, height int, limit float32, mark P) {
	for y := 1; y < height-1; y++ {
		above, row, below := src[(y-1)*strideS:][:width], src[y*strideS:][:width], src[(y+1)*strideS:][:width]
		for x := 1; x < width-1; x++ {
			corner := int32(below[x+1]) - int32(above[x-1])
			other := int32(above[x+1]) - int32(below[x-1])
			across := float32(3*(corner+other) + 10*(int32(row[x+1])-int32(row[x-1])))
			down := float32(3*(corner-other) + 10*(int32(below[x])-int32(above[x])))
			if angles != nil {
				angle := float32(float64(libm.Atan232(down, across)*180) / 3.14159265)
				if angle < 0 {
					angle += 180
				}
				angles[y*strideD+x] = P(angle)
			}
			value := P(0)
			if float32(math.Sqrt(float64(float32(across*across)+float32(down*down)))) >= limit {
				value = mark
			}
			dst[y*strideD+x] = value
		}
	}
}

// edgeDensity returns the energy of the edges in a block and their mean direction.
//
// Parameters:
//   - f: The frame.
//   - x, y: The position of the block.
//   - unit: The size of the block.
func (w *lookaheadWorker[P]) edgeDensity(f *frame[P], x, y, unit int) (energy uint32, angle int) {
	e := &w.edges
	at, sum := y*e.stride+x, 0
	for row := range unit {
		for _, v := range e.angles[at+row*e.stride:][:unit] {
			sum += int(v)
		}
	}
	return energyOf(&f.low, 0, e.edges[at:], e.stride, unit), sum / (unit * unit)
}

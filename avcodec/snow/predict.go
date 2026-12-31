// The prediction of Snow from other pictures
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
// Copyright (C) 2006 Robert Edele <yartrebo@earthlink.net>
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

// Ported to Go from libavcodec/snow.c and libavcodec/snow.h in FFmpeg 9.1.

package snow

import (
	"github.com/avsuite-go/kernels/base/kernel"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

const (
	fractionBits = 4  // The number of bits after the point in the results of the transforms.
	reach        = 3  // The number of pixels before a position between two pixels that the filter uses. It uses one more after it.
	lineSize     = 32 // The distance between two rows in the memory for blocks.
)

// taps has the factors for the pixels at the two sides of a position between two pixels, from the nearest ones. The sum is 32.
type taps [reach + 1]int8

// These are the tables of the functions that have versions with vectors.
var (
	filterPixels = kernel.New[func(dst, src []uint8, step, stride, width, height int, t *taps)](filterPixelsPlain)
	filterBoth   = kernel.New[func(dst, src []uint8, stride, width, height int, t *taps)](filterBothPlain)
	mixPoints    = kernel.New[func(dst []uint8, points *[4]point, count, width, height int)](mixPointsPlain)
	joinBlocks   = kernel.New[func(dst []uint8, stride int, residual []int16, residualStride int, parts *[4]part, size, width, height int)](
		joinBlocksPlain)
	putRow = kernel.New[func(dst []uint8, src []int16)](putRowPlain)
)

// clip limits a number to 8 bits.
//
// Parameters:
//   - v: the number.
func clip(v int32) uint8 { return uint8(min(max(v, 0), 255)) }

// sum calculates the filter for one position.
//
// Parameters:
//   - src: the numbers. The first one is [reach] steps before the position.
//   - at: the index of the first number.
//   - step: the distance between two numbers.
func sum[T uint8 | int16](t *taps, src []T, at, step int) int32 {
	total := int32(0)
	for i, factor := range t {
		total += int32(factor) * (int32(src[at+(reach-i)*step]) + int32(src[at+(reach+1+i)*step]))
	}
	return total
}

// filterPixelsPlain calculates the pixels between two rows or two columns.
//
// Parameters:
//   - dst: gets the block. The distance between two rows is [lineSize].
//   - src, stride: the pixels, from the first one that the filter uses.
//   - step: the distance between the pixels for the filter: 1 for the pixels between two columns, or stride.
//   - width, height: the size of the block.
//   - t: the factors.
func filterPixelsPlain(dst, src []uint8, step, stride, width, height int, t *taps) {
	for y := range height {
		for x := range width {
			dst[y*lineSize+x] = clip((sum(t, src, y*stride+x, step) + 32) >> 6)
		}
	}
}

// filterBothPlain calculates the pixels between two rows and two columns.
//
// Parameters: refer to filterPixelsPlain.
func filterBothPlain(dst, src []uint8, stride, width, height int, t *taps) {
	var sums [(blockSize + 2*reach + 1) * lineSize]int16
	for y := range height + 2*reach + 1 {
		for x := range width {
			sums[y*lineSize+x] = int16(sum(t, src, y*stride+x, 1))
		}
	}
	for y := range height {
		for x := range width {
			dst[y*lineSize+x] = clip((sum(t, sums[:], y*lineSize+x, lineSize) + 1<<11) >> 12)
		}
	}
}

// point is a block of pixels with a weight. A point is on a pixel, or between two or four pixels.
type point struct {
	pix    []uint8
	stride int
	weight int32 // The sum of the weights is 64.
}

// mixPointsPlain calculates the weighted average of blocks.
//
// Parameters:
//   - dst: gets the block. The distance between two rows is [lineSize].
//   - points: the blocks.
//   - count: the number of blocks.
//   - width, height: the size of the block.
func mixPointsPlain(dst []uint8, points *[4]point, count, width, height int) {
	for y := range height {
		for x := range width {
			total := int32(32)
			for _, p := range points[:count] {
				total += int32(p.pix[y*p.stride+x]) * p.weight
			}
			dst[y*lineSize+x] = uint8(total >> 6)
		}
	}
}

// part is a predicted block and its weights.
type part struct {
	pix     []uint8
	stride  int
	weights []uint8
}

// joinBlocksPlain calculates the average of blocks that overlap, and adds the residual.
//
// Parameters:
//   - dst, stride: get the pixels.
//   - residual, residualStride: the results of the transform.
//   - parts: the blocks.
//   - size: the distance between two rows of the weights.
//   - width, height: the size of the block.
func joinBlocksPlain(dst []uint8, stride int, residual []int16, residualStride int, parts *[4]part, size, width, height int) {
	for y := range height {
		out, add := dst[y*stride:][:width], residual[y*residualStride:][:width]
		for x := range out {
			total := int32(0)
			for i := range parts {
				p := &parts[i]
				total += int32(p.pix[y*p.stride+x]) * int32(p.weights[y*size+x])
			}
			out[x] = clip((total>>2 + int32(add[x]) + 1<<(fractionBits-1)) >> fractionBits)
		}
	}
}

// putRowPlain writes a row of a picture without references.
//
// Parameters:
//   - dst: gets the pixels.
//   - src: the results of the transform.
func putRowPlain(dst []uint8, src []int16) {
	src = src[:len(dst)]
	for x, v := range src {
		dst[x] = clip((int32(v) + 128<<fractionBits + 1<<(fractionBits-1)) >> fractionBits)
	}
}

// spareSize is the size of the memory for a block that the predictor calculates. Vectors can go across the end of the block.
const spareSize = (blockSize + 2*reach + 2) * lineSize

// predictor predicts the blocks of a plane.
type predictor struct {
	taps       taps
	isDiagonal bool // A position between the points can use only two points.
	references [maxReferences]blocks.Plane
	scale      int // The factor for the vectors, in units of 1/16 pixel.
	edges      [spareSize]uint8
	filtered   [4][spareSize]uint8
	mixed      [4][spareSize]uint8
	points     [4]point
	parts      [4]part
}

// These bits are the position of a point. The other bits are the number of pixels.
const (
	betweenColumns = 1
	betweenRows    = 4
)

// choosePoints selects the points around a position and their weights. It returns their positions and their number. A position has the
// unit 1/2 pixel in each direction, and the vertical direction has the factor 4.
//
// Parameters:
//   - right, down: the position in units of 1/16 pixel.
func (p *predictor) choosePoints(right, down int) (positions [4]int, count int) {
	first := right/8 + down/8*betweenRows
	x, y := int32(right%8), int32(down%8)
	add := func(position int, weight int32) {
		if weight != 0 {
			positions[count] = first + position
			p.points[count].weight = weight
			count++
		}
	}
	const diagonal = betweenColumns + betweenRows
	isSecond := x+y == 8 // The position is on the diagonal from the point below to the point at the right.
	if x == 4 && y == 4 {
		// The two diagonals go through the position. The selected one goes to the point that is between two rows and two columns, or away from it.
		isSecond = right/8 == down/8
	}
	switch {
	case p.isDiagonal && isSecond:
		add(betweenRows, 8*y)
		add(betweenColumns, 8*x)
	case p.isDiagonal && x == y:
		add(0, 8*(8-x))
		add(diagonal, 8*x)
	default:
		add(0, (8-x)*(8-y))
		add(betweenColumns, x*(8-y))
		add(betweenRows, (8-x)*y)
		add(diagonal, x*y)
	}
	return positions, count
}

// predict returns a predicted block and its stride.
//
// Parameters:
//   - b: the motion data.
//   - plane: the index of the plane.
//   - x, y: the position of the block.
//   - width, height: the size of the block.
//   - i: the index of the memory for the block.
func (p *predictor) predict(b *block, plane, x, y, width, height, i int) ([]uint8, int) {
	out := p.mixed[i][:]
	if b.isIntra {
		for y := range height {
			row := out[y*lineSize:][:width]
			for x := range row {
				row[x] = b.color[plane]
			}
		}
		return out, lineSize
	}
	right, down := int(b.x)*p.scale, int(b.y)*p.scale
	src, stride := p.references[b.reference].Block(x+right>>4-reach, y+down>>4-reach, width+2*reach+1, height+2*reach+1, p.edges[:], lineSize)
	return p.move(src, stride, right&15, down&15, width, height, i)
}

// move returns a block that moves by a part of a pixel, and its stride.
//
// Parameters:
//   - src, stride: the pixels, from the first one that the filter uses.
//   - right, down: the part of a pixel in units of 1/16.
//   - width, height: the size of the block.
//   - i: the index of the memory for the block.
func (p *predictor) move(src []uint8, stride, right, down, width, height, i int) ([]uint8, int) {
	out := p.mixed[i][:]
	positions, count := p.choosePoints(right, down)
	for i, position := range positions[:count] {
		pix, pixStride := p.filtered[i][:], lineSize
		if count == 1 {
			pix = out
		}
		// A position with two full steps is at the subsequent pixel.
		column, row := position%betweenRows, position/betweenRows
		at := column/2 + row/2*stride
		switch column%2 + row%2*2 {
		case 0:
			pix, pixStride = src[at+reach+reach*stride:], stride
			if count == 1 && stride == lineSize { // The next block can use the same memory.
				copy(out, pix)
				pix = out
			}
		case 1:
			filterPixels.Best(pix, src[at+reach*stride:], 1, stride, width, height, &p.taps)
		case 2:
			filterPixels.Best(pix, src[at+reach:], stride, stride, width, height, &p.taps)
		default:
			filterBoth.Best(pix, src[at:], stride, width, height, &p.taps)
		}
		p.points[i].pix, p.points[i].stride = pix, pixStride
	}
	if count == 1 {
		return p.points[0].pix, p.points[0].stride
	}
	mixPoints.Best(out, &p.points, count, width, height)
	return out, lineSize
}

// area is a part of a plane between the centers of four blocks.
type area struct {
	x, y          int
	width, height int
	stride        int // The distance between two rows of the weights in [predictor.parts].
}

// eachPart predicts a plane. Each block overlaps with one half of its neighbors. Thus, each part of the picture that is between the
// centers of four blocks uses all of them.
//
// Parameters:
//   - d: the decoder.
//   - plane: the index of the plane.
//   - do: gets each part. The four predictions are in [predictor.parts].
func (p *predictor) eachPart(d *decoder, plane int, do func(a area)) {
	for row := range d.rows + 1 {
		for column := range d.columns + 1 {
			if a := p.predictPart(d, plane, column, row); a.width > 0 && a.height > 0 {
				do(a)
			}
		}
	}
}

// predictPart makes the four predictions for a part of a plane.
//
// Parameters:
//   - d: the decoder.
//   - plane: the index of the plane.
//   - column, row: the position of the block at the lower right. The part does not have its center.
func (p *predictor) predictPart(d *decoder, plane, column, row int) area {
	shift := d.depth
	if plane > 0 {
		shift += d.chromaShift
	}
	size := 2 * blockSize >> shift // The size of a block with the parts that overlap.
	step := size / 2
	x, y := column*step-step/2, row*step-step/2
	a := area{x: max(x, 0), y: max(y, 0), stride: size}
	a.width, a.height = min(x+step, d.planes[plane].width)-a.x, min(y+step, d.planes[plane].height)-a.y
	if a.width <= 0 || a.height <= 0 {
		return a
	}
	weights := overlaps()[shift]
	starts := [4]int{size*step + step, size * step, step, 0} // The part of the weights for each block.
	first := a.x - x + (a.y-y)*size
	var around [4]*block
	for i := range around {
		x := min(max(column-1+i&1, 0), d.columns-1)
		y := min(max(row-1+i>>1, 0), d.rows-1)
		around[i] = &d.blocks[y*d.columns+x]
		part := &p.parts[i]
		part.weights = weights[starts[i]+first:]
		part.pix = nil
		for j, other := range around[:i] {
			if other.isEqual(around[i]) {
				part.pix, part.stride = p.parts[j].pix, p.parts[j].stride
				break
			}
		}
		if part.pix == nil {
			part.pix, part.stride = p.predict(around[i], plane, a.x, a.y, a.width, a.height, i)
		}
	}
	return a
}

// lanes is the number of pixels in a vector. The memory has this number of unused elements at its end.
const lanes = 16

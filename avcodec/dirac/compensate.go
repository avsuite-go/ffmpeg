// The prediction of Dirac from other pictures
// Copyright (C) 2007 Marco Gerards <marco@gnu.org>
// Copyright (C) 2009 David Conrad
// Copyright (C) 2011 Jordi Ortiz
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

// Ported to Go from libavcodec/diracdec.c and libavcodec/diracdsp.c in FFmpeg 9.1.

package dirac

import (
	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// weightShift is the number of bits after the point in the weights of overlapping blocks.
const weightShift = 6

// halfPlanes has a plane of a reference and the pixels between its pixels. The order is: the pixels, the pixels between two columns,
// the pixels between two rows, and the pixels between two rows and two columns.
type halfPlanes struct {
	planes   [4]blocks.Plane
	hasHalfs bool
}

// set selects the plane.
//
// Parameters:
//   - f: the picture.
//   - i: the index of the plane.
//   - width, height: the size of the plane.
func (h *halfPlanes) set(f *avutil.Frame, i, width, height int) {
	h.planes[0] = blocks.Plane{Pix: f.Data[i], Stride: f.Linesize[i], Width: width, Height: height}
	h.hasHalfs = false
}

// interpolate calculates the pixels between the pixels, if this is not complete.
//
// Parameters:
//   - spare: memory for one row, with the space for the filter.
func (h *halfPlanes) interpolate(spare []byte) {
	if h.hasHalfs {
		return
	}
	h.hasHalfs = true
	src := &h.planes[0]
	width, height := src.Width, src.Height
	stride := (width + 31) &^ 31
	for i := range h.planes[1:] {
		p := &h.planes[i+1]
		if cap(p.Pix) < stride*height {
			p.Pix = make([]byte, stride*height)
		}
		*p = blocks.Plane{Pix: p.Pix[:stride*height], Stride: stride, Width: width, Height: height}
	}
	row := func(p *blocks.Plane, y int) []byte { return p.Pix[y*p.Stride:][:width] }
	// filter calculates the pixels between two columns.
	filter := func(dst, src []byte) {
		copy(spare[halfTaps:], src)
		for i := range halfTaps {
			spare[i], spare[halfTaps+width+i] = src[0], src[width-1]
		}
		var rows [2 * halfTaps][]byte
		for i := range rows {
			rows[i] = spare[i+1:][:width]
		}
		filterHalf.Best(dst, &rows)
	}
	for y := range height {
		var rows [2 * halfTaps][]byte
		for i := range rows {
			rows[i] = row(src, min(max(y+i+1-halfTaps, 0), height-1))
		}
		between := row(&h.planes[2], y)
		filterHalf.Best(between, &rows)
		filter(row(&h.planes[3], y), between)
		filter(row(&h.planes[1], y), row(src, y))
	}
}

// sample is a part of a prediction: pixels and their factor in units of 1/16.
type sample struct {
	pix    []byte
	stride int
	factor int32
}

// compensator predicts one plane.
type compensator struct {
	size         blockSize
	left, top    int // The number of columns and rows that a block has in common with the block before it.
	overlap      [3][3][maxBlock * maxBlock]uint8
	sums         []uint16 // The sums of the weighted pixels for a row of blocks. The last row of pixels is always zero.
	sumStride    int
	spare        [2][4][maxBlock * maxBlock]byte // For blocks that are partially outside of a reference.
	first, other [maxBlock * maxBlock]byte
	line         []byte
	samples      [4]sample // The parts of one average.
}

// setBlocks calculates the weights for overlapping blocks.
//
// Parameters:
//   - size: the size of the blocks.
//   - columns: the number of blocks in a row.
//   - width: the size of the plane.
func (c *compensator) setBlocks(size blockSize, columns, width int) {
	c.sumStride = max(columns*size.stepX, width) + maxBlock
	if n := c.sumStride * (maxBlock + 1); len(c.sums) < n {
		c.sums = make([]uint16, n)
	}
	if n := width + 2*halfTaps + maxBlock; len(c.line) < n {
		c.line = make([]byte, n)
	}
	if c.size == size {
		return
	}
	c.size = size
	c.left, c.top = (size.width-size.stepX)/2, (size.height-size.stepY)/2
	c.overlap = [3][3][maxBlock * maxBlock]uint8{} // The weights after the end of a row must be zero.
	// The blocks at an edge have the full weight in the half at the edge.
	for vertical := range c.overlap {
		for horizontal := range c.overlap[vertical] {
			out := &c.overlap[vertical][horizontal]
			for y := range size.height {
				row := edgeWeight(y, size.height, c.top, vertical)
				for x := range size.width {
					out[y*maxBlock+x] = row * edgeWeight(x, size.width, c.left, horizontal)
				}
			}
		}
	}
}

// edgeWeight returns the weight of a row or a column of a block.
//
// Parameters:
//   - i: the position in the block.
//   - size: the size of the block.
//   - offset: one half of the overlap.
//   - edge: 0 for the first block, 2 for the last block, and 1 for the others.
func edgeWeight(i, size, offset, edge int) uint8 {
	const full = 8
	if edge == 0 && i < size/2 || edge == 2 && i >= size/2 {
		return full
	}
	if i = min(i, size-1-i); i >= 2*offset {
		return full
	}
	if offset == 1 {
		return uint8(3 + 2*i)
	}
	return uint8(1 + (6*i+offset-1)/(2*offset-1))
}

// edgeKind returns the parameter edge of [edgeWeight].
//
// Parameters:
//   - i: the position of the block.
//   - count: the number of blocks.
func edgeKind(i, count int) int {
	switch i {
	case 0:
		return 0
	case count - 1:
		return 2
	}
	return 1
}

// compensate predicts a plane and adds the coefficients.
//
// Parameters:
//   - index: the index of the plane.
//   - dst: the rows of the picture.
//   - dstStride: the distance between two rows.
func (d *decoder) compensate(index int, dst []byte, dstStride int) {
	p := &d.planes[index]
	c := &p.compensator
	size := d.prediction.size
	if index > 0 {
		size = blockSize{size.width >> d.shiftX, size.height >> d.shiftY, size.stepX >> d.shiftX, size.stepY >> d.shiftY}
	}
	c.setBlocks(size, d.blockColumns, p.visibleWidth)
	if d.prediction.precision != 0 {
		for _, reference := range d.used[:d.references] {
			reference.planes[index].interpolate(c.line)
		}
	}
	residual := p.store.(*coefficients[int16])
	clear(c.sums)
	for y := range d.blockRows {
		top := y*size.stepY - c.top
		row := d.motion.blocks[y*d.blockColumns:][:d.blockColumns]
		for x := range row {
			overlap := &c.overlap[edgeKind(y, d.blockRows)][edgeKind(x, d.blockColumns)]
			d.predictBlock(index, &row[x], c.sums[x*size.stepX:], overlap, x*size.stepX-c.left, top)
		}
		start := max(top, 0)
		count := size.stepY - (start - top)
		if y == d.blockRows-1 || start+size.stepY > p.visibleHeight {
			count = p.visibleHeight - start
		}
		if count <= 0 {
			break
		}
		for i := range count {
			sums := c.sums[min(start-top+i, maxBlock)*c.sumStride+c.left:][:p.visibleWidth]
			addRow.Best(dst[(start+i)*dstStride:][:p.visibleWidth], sums, residual.data[(start+i)*p.stride:][:p.visibleWidth])
		}
		// The last rows of the sums are the first ones for the next row of blocks.
		kept := 2 * c.top * c.sumStride
		copy(c.sums[:kept], c.sums[size.stepY*c.sumStride:])
		clear(c.sums[kept:])
	}
}

// predictBlock adds a predicted block to the sums.
//
// Parameters:
//   - index: the index of the plane.
//   - b: the motion data.
//   - sums: the sums, from the first pixel of the block.
//   - overlap: the weights of the pixels.
//   - x, y: the position of the block. It can be outside of the picture.
func (d *decoder) predictBlock(index int, b *block, sums []uint16, overlap *[maxBlock * maxBlock]uint8, x, y int) {
	c := &d.planes[index].compensator
	w := &d.prediction.weights
	width, height := c.size.width, c.size.height
	if b.mode&(useFirst|useSecond) == 0 {
		level := uint16(b.levels[index]) + 128
		for y := range height {
			out, factors := sums[y*c.sumStride:][:width], overlap[y*maxBlock:][:width]
			for x, f := range factors {
				out[x] += level * uint16(f)
			}
		}
		return
	}
	first := 0
	if b.mode&useFirst == 0 {
		first = 1
	}
	pix, stride := d.fetch(index, b.vectors[first], first, x, y, c.first[:])
	if b.mode&(useFirst|useSecond) == useFirst|useSecond {
		other, otherStride := d.fetch(index, b.vectors[1], 1, x, y, c.other[:])
		out := c.first[:]
		if *w == plainWeights {
			c.samples[0], c.samples[1] = sample{pix, stride, 8}, sample{other, otherStride, 8}
			mixSamples.Best(out, &c.samples, 2, width, height)
		} else {
			weightBoth(out, pix, stride, other, otherStride, w, width, height)
		}
		pix, stride = out, maxBlock
	} else if *w != plainWeights {
		weightOne(c.first[:], pix, stride, w, width, height)
		pix, stride = c.first[:], maxBlock
	}
	accumulate.Best(sums, c.sumStride, pix, stride, overlap[:], width, height)
}

// fetch returns a block from a reference and its stride.
//
// Parameters:
//   - index: the index of the plane.
//   - v: the motion vector.
//   - reference: the index of the reference.
//   - x, y: the position of the block.
//   - out: memory for the block, if the vector is between the pixels.
func (d *decoder) fetch(index int, v vector, reference, x, y int, out []byte) ([]byte, int) {
	c := &d.planes[index].compensator
	planes := &d.used[reference].planes[index].planes
	right, down := int(v.x), int(v.y)
	if index > 0 {
		right, down = right>>d.shiftX, down>>d.shiftY
	}
	precision := d.prediction.precision
	x += right >> precision
	y += down >> precision
	// The remaining parts have the unit 1/8.
	right, down = right&(1<<precision-1)<<(3-precision), down&(1<<precision-1)<<(3-precision)
	block := func(plane, x, y, i int) ([]byte, int) {
		return planes[plane].Block(x, y, c.size.width, c.size.height, c.spare[reference][i][:], maxBlock)
	}
	if right&3 == 0 && down&3 == 0 {
		return block(right>>2+down>>2*2, x, y, 0)
	}
	// The pixel is between two columns and two rows of the pixels and the calculated pixels. For the precision 1/8, FFmpeg uses the wrong
	// columns or rows if one part of the vector is 1/2.
	limit := 4
	if (right|down)&1 != 0 {
		limit = 5
	}
	var columns, rows [2]int
	split := func(part int) (at [2]int) {
		if part >= limit {
			return [2]int{1, 2}
		}
		return [2]int{0, 1}
	}
	columns, rows = split(right), split(down)
	factors := [2][2]int{{4 - right&3, right & 3}, {4 - down&3, down & 3}}
	count := 0
	for i, row := range rows {
		for j, column := range columns {
			if factor := factors[1][i] * factors[0][j]; factor != 0 {
				pix, stride := block(column&1+row&1*2, x+column>>1, y+row>>1, count)
				c.samples[count] = sample{pix, stride, int32(factor)}
				count++
			}
		}
	}
	mixSamples.Best(out, &c.samples, count, c.size.width, c.size.height)
	return out, maxBlock
}

// weightOne applies the weights to a block with only one reference.
//
// Parameters:
//   - dst: gets the block.
//   - src, stride: the block.
//   - w: the weights.
//   - width, height: the size of the block.
func weightOne(dst, src []byte, stride int, w *weights, width, height int) {
	factor, round := w.factors[0]+w.factors[1], int32(1)<<(w.shift-1)
	for y := range height {
		out, in := dst[y*maxBlock:][:width], src[y*stride:][:width]
		for x, v := range in {
			v := clamp((int32(v)*factor + round) >> w.shift)
			if x > 0 {
				// FFmpeg applies the weights two times to all columns after the first one.
				v = clamp((int32(v)*factor + round) >> w.shift)
			}
			out[x] = v
		}
	}
}

// weightBoth applies the weights to a block with two references.
//
// Parameters:
//   - dst: gets the block.
//   - a, aStride: the block from the first reference.
//   - b, bStride: the block from the second reference.
//   - w: the weights.
//   - width, height: the size of the block.
func weightBoth(dst, a []byte, aStride int, b []byte, bStride int, w *weights, width, height int) {
	round := int32(1) << (w.shift - 1)
	for y := range height {
		out, first, second := dst[y*maxBlock:][:width], a[y*aStride:][:width], b[y*bStride:][:width]
		for x, v := range first {
			add := int32(second[x])*w.factors[1] + round
			v := clamp((int32(v)*w.factors[0] + add) >> w.shift)
			if x > 0 {
				v = clamp((int32(v)*w.factors[0] + add) >> w.shift) // Refer to weightOne.
			}
			out[x] = v
		}
	}
}

// clamp limits a number to 8 bits.
//
// Parameters:
//   - v: the number.
func clamp(v int32) uint8 { return uint8(min(max(v, 0), 255)) }

// Palettes of VVC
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

// Ported to Go from libavcodec/vvc/ctu.c in FFmpeg 9.1.

package vvc

// quantizerScales has the factor of the residual for each quantizer modulo 6. The second row is for blocks whose number of
// coefficients is not a power of 4.
var quantizerScales = [2][6]int32{{40, 45, 51, 57, 64, 72}, {57, 64, 72, 80, 90, 102}}

// mostPalette is the largest number of colors in the prediction of a palette.
const mostPalette = 63

// colors has the values of colors for each plane.
type colors [3][mostPalette]uint16

// palette has the colors of a block.
type palette struct {
	size   int
	colors colors
}

// predictor has the colors that the subsequent blocks can use again.
type predictor struct {
	sizes  [3]int // The number of colors for each plane.
	colors colors
}

// paletteReader reads the indexes of a block with a palette.
type paletteReader struct {
	isAbove         [64 * 64]bool // The index is a copy of the one above, or of the one to the left if the block is transposed.
	indexes         [64 * 64]uint8
	isTransposed    bool
	hasPrevious     bool // The block has an index in the stream before this one.
	largest         int  // The largest index.
	previous        int  // The position of the start of the previous run.
	width, height   int
	widthBits, bits uint
}

// at returns the coordinates of a sample from its position in the sequence. The direction changes after each row.
//
// Parameters:
//   - position: the position.
func (r *paletteReader) at(position int) (x, y int) {
	if r.isTransposed {
		x, y = position>>r.bits, position&(r.height-1)
		if x&1 != 0 {
			y = r.height - 1 - y
		}
		return x, y
	}
	x, y = position&(r.width-1), position>>r.widthBits
	if y&1 != 0 {
		x = r.width - 1 - x
	}
	return x, y
}

// before returns the index of the sample above, or of the sample to the left if the block is transposed.
//
// Parameters:
//   - x, y: the position of the sample.
func (r *paletteReader) before(x, y int) uint8 {
	if r.isTransposed {
		return r.indexes[y*r.width+x-1]
	}
	return r.indexes[(y-1)*r.width+x]
}

// readPalette decodes a block with a palette.
func (t *tree) readPalette() error {
	b := &t.block
	first, end := t.planesOf(b.tree)
	if first >= end {
		return nil
	}
	u := t.addUnit(&b.rectangle)
	for plane := first; plane < end; plane++ {
		t.addTransform(u, b.x, b.y, b.width>>t.shiftX[plane], b.height>>t.shiftY[plane], plane)
	}
	hasEscape, err := t.readColors(first, end)
	if err != nil {
		return err
	}
	r := &t.paletteReader
	r.isTransposed, r.hasPrevious, r.previous = false, false, 0
	r.largest = t.palette.size - 1 + boolean(hasEscape)
	if r.largest > 0 {
		r.isTransposed = t.flag(contextTranspose)
	}
	if b.tree != treeChroma {
		if err := t.readQuantizer(b.x, b.y, hasEscape && t.pps.CUQPDeltaEnabledFlag && !t.hasQuantizer); err != nil {
			return err
		}
	}
	if b.tree != treeLuma {
		t.readChromaOffsets(true)
		t.findChromaQuantizers()
	}
	from := &u.blocks[0]
	r.width, r.height, r.widthBits, r.bits = from.width, from.height, from.widthBits, from.heightBits
	r.indexes[0] = 0
	size := r.width * r.height
	for start := 0; start < size; start += 16 {
		if err := t.readIndexes(u, start, min(start+16, size)); err != nil {
			return err
		}
	}
	return nil
}

// readColors reads the palette of a block, and updates the prediction for the next one. The result tells if some samples are not
// in the palette.
//
// Parameters:
//   - first, end: the planes.
func (t *tree) readColors(first, end int) (hasEscape bool, err error) {
	b := &t.block
	most, mostPredicted := 31, mostPalette
	// If the tree for luma is only for a small part of the picture, the prediction stays common to all planes.
	isLocal := b.tree == treeLuma && (t.slice.SliceType != sliceI || !t.QTBTTDualTreeIntraFlag)
	from, to := first, end
	if b.tree != treeSingle {
		most = 15
		if isLocal {
			from, to = planeY, 3
		} else {
			mostPredicted /= 2
		}
	}
	c, p := &t.palette, &t.predictor
	c.size = 0
	size := p.sizes[first]
	var isUsed [mostPalette]bool
	for i := 0; i < size && c.size < most; i++ {
		run := t.golomb(0, size-i)
		if run < 0 {
			return false, invalid("prediction of a palette")
		}
		if run == 1 {
			break
		}
		if run > 1 {
			i += run - 1
		}
		isUsed[i] = true
		for plane := from; plane < to; plane++ {
			c.colors[plane][c.size] = p.colors[plane][i]
		}
		c.size++
	}
	if c.size < most {
		count := t.golomb(0, most-c.size)
		if count < 0 {
			return false, invalid("size of a palette")
		}
		for plane := first; plane < end; plane++ {
			for i := c.size; i < c.size+count; i++ {
				c.colors[plane][i] = uint16(t.number(t.depth))
				if isLocal {
					c.colors[planeCb][i], c.colors[planeCr][i] = 1<<uint(t.depth-1), 1<<uint(t.depth-1)
				}
			}
		}
		c.size += count
	}
	for plane := from; plane < to; plane++ {
		// The colors that this block does not use stay in the prediction, after the new ones.
		next := c.size
		list := c.colors[plane]
		for i := 0; i < size && next < mostPredicted; i++ {
			if !isUsed[i] {
				list[next] = p.colors[plane][i]
				next++
			}
		}
		copy(p.colors[plane][:next], list[:next])
		p.sizes[plane] = next
	}
	return c.size > 0 && t.Direct() != 0, nil
}

// readIndexes reads the indexes of a group of samples, and then the values of the samples that are not in the palette.
//
// Parameters:
//   - u: the transform blocks. They get the samples.
//   - start, end: the positions of the samples in the sequence.
func (t *tree) readIndexes(u *transformUnit, start, end int) error {
	r := &t.paletteReader
	var isCopy [16]bool // The sample has the same type as the previous one.
	for i := start; i < end; i++ {
		x, y := r.at(i)
		if i > 0 && r.largest > 0 {
			distance := min(i-r.previous-1, 4)
			context := distance
			if r.isAbove[i-1] {
				context = [5]int{5, 6, 6, 7, 7}[distance]
			}
			isCopy[i-start] = t.flag(contextRun + context)
		}
		r.isAbove[i] = false
		if r.largest > 0 && !isCopy[i-start] {
			isFirst := !r.isTransposed && y == 0 || r.isTransposed && x == 0
			if !isFirst && !r.isAbove[i-1] {
				r.isAbove[i] = t.flag(contextCopyAbove)
			}
			r.previous = i
		} else if i > 0 {
			r.isAbove[i] = r.isAbove[i-1]
		}
	}
	for i := start; i < end; i++ {
		x, y := r.at(i)
		at := y*r.width + x
		previousX, previousY := r.at(max(i-1, 0))
		previous := previousY*r.width + previousX
		switch {
		case r.isAbove[i]:
			r.indexes[at] = r.before(x, y)
		case r.largest > 0 && !isCopy[i-start]:
			index := 0
			if most := r.largest - boolean(r.hasPrevious); most > 0 {
				index = t.truncated(most)
			}
			if i > 0 {
				// The index is different from the one that a copy would give.
				other := r.indexes[previous]
				if r.isAbove[i-1] {
					other = r.before(x, y)
				}
				index += boolean(index >= int(other))
			}
			r.hasPrevious = true
			r.indexes[at] = uint8(index)
		default:
			r.indexes[at] = r.indexes[previous]
		}
	}
	most := int32(1)<<uint(t.depth) - 1
	for j := range u.blocks[:u.count] {
		b := &u.blocks[j]
		colors := &t.palette.colors[b.plane]
		shiftX, shiftY := t.shiftX[b.plane], t.shiftY[b.plane]
		if u.blocks[0].plane != planeY {
			shiftX, shiftY = 0, 0
		}
		scale := t.escapeScale(b.plane)
		for i := start; i < end; i++ {
			x, y := r.at(i)
			if x&(1<<shiftX-1) != 0 || y&(1<<shiftY-1) != 0 {
				continue
			}
			to := &b.coefficients[y>>shiftY<<b.widthBits+x>>shiftX]
			index := int(r.indexes[y*r.width+x])
			if index != t.palette.size {
				*to = int32(colors[index])
				continue
			}
			value := t.golomb(5, int(most))
			if value < 0 {
				return invalid("sample that is not in the palette")
			}
			*to = min(int32((value*scale+32)>>6), most)
		}
	}
	return nil
}

// escapeScale returns the factor of the samples that are not in the palette.
//
// Parameters:
//   - plane: the plane.
func (t *tree) escapeScale(plane int) int {
	quantizer := t.block.quantizers[plane]
	if plane == planeY {
		quantizer += t.depthOffset
	}
	quantizer = max(quantizer, 4+6*t.MinQPPrimeTS)
	return int(quantizerScales[0][quantizer%6]) << uint(quantizer/6)
}

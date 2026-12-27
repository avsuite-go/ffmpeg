// Reconstruction of VVC blocks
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

// Ported to Go from libavcodec/vvc/intra.c and libavcodec/vvc/dsp_template.c in FFmpeg 9.1.

package vvc

import "github.com/avsuite-go/ffmpeg/avcodec/h26x"

// painter makes the samples of the blocks. There is one type for depths of 8 bits, and one for the other depths.
type painter interface {
	// startPicture prepares for a picture.
	startPicture(t *tree)
	// startTreeBlock prepares for the blocks of a coding tree block.
	startTreeBlock(t *tree)
	// paint makes the samples of the current coding block.
	paint(t *tree)
	// chromaFactor returns the factor for the residual of chroma at the current coding block. It has 11 bits after the point.
	chromaFactor(t *tree) int32
	// filter applies the filters to a row of coding tree blocks, after the subsequent row has all its samples.
	filter(t *tree, row int)
}

// newPainter returns a painter.
//
// Parameters:
//   - depth: the number of bits in a sample.
func newPainter(depth int) painter {
	if depth == 8 {
		return &samplePainter[uint8]{kernels: &byteKernels.Best, common: h26x.Best[uint8]()}
	}
	return &samplePainter[uint16]{kernels: &wordKernels.Best, common: h26x.Best[uint16]()}
}

// samplePainter implements [painter] for a type of samples.
type samplePainter[P sample] struct {
	kernels *kernels[P]
	common  *h26x.Kernels[P] // The functions that the decoder for HEVC also uses.
	planes  [3]area[P]
	most    int32 // The largest value of a sample.
	edges   edges[P]
	turned  [mostBlock * mostBlock / 4]P // A prediction whose rows are columns.

	lumaValues               [mostBlock]int32
	factorX, factorY         int // The position to which factor applies.
	factor                   int32
	copies                   [3]area[P] // The samples of the last blocks, for the blocks that copy them.
	intermediate             [2][mostBlock * mostBlock]int16
	predictions, combination [3][mostBlock * mostBlock]P
	interpolator             interpolator[P]
	filters                  filters[P]
}

// at returns the samples from a position.
//
// Parameters:
//   - x, y: the position.
func (a *area[P]) at(x, y int) []P { return a.pix[y*a.stride+x:] }

// startPicture implements [painter].
func (p *samplePainter[P]) startPicture(t *tree) {
	from := samplesOf[P](&t.picture.samples)
	for i := range t.planes {
		p.planes[i] = area[P]{from[i], t.picture.strides[i]}
		if t.IBCEnabledFlag {
			stride := 2 * mostBlock * mostBlock >> t.blockBits >> t.shiftX[i]
			p.copies[i] = area[P]{cleared(p.copies[i].pix, stride*t.blockSize>>t.shiftY[i]), stride}
		}
	}
	p.most = 1<<uint(t.depth) - 1
	p.startFilters(t)
}

// startTreeBlock implements [painter].
func (p *samplePainter[P]) startTreeBlock(t *tree) {
	p.factorX = -1
	t.doneRows, t.doneColumns = [2][mostUnits]uint32{}, [2][mostUnits]uint32{}
}

// paint implements [painter].
func (p *samplePainter[P]) paint(t *tree) {
	b := &t.block
	first, end := t.planesOf(b.tree)
	switch b.mode {
	case modeInter, modeSkip:
		p.predictInter(t)
	case modeCopy:
		for plane := first; plane < end; plane++ {
			p.copyBlock(t, plane)
		}
	case modePalette:
		u := &t.transforms[0]
		for i := range u.blocks[:u.count] {
			from := &u.blocks[i]
			for y := range from.height {
				row := p.planes[from.plane].at(b.x>>t.shiftX[from.plane], b.y>>t.shiftY[from.plane]+y)[:from.width]
				for x := range row {
					row[x] = P(from.coefficients[y*from.width+x])
				}
			}
		}
	}
	if first == planeY {
		p.reconstruct(t, 0)
	}
	if end > planeCb {
		p.reconstruct(t, 1)
	}
	if t.IBCEnabledFlag {
		for plane := first; plane < end; plane++ {
			p.keepCopy(t, plane)
		}
	}
}

// reconstruct makes the intra prediction of a coding block, and adds the residual.
//
// Parameters:
//   - t: the tree with the block.
//   - channel: 0 for luma or 1 for chroma.
func (p *samplePainter[P]) reconstruct(t *tree, channel int) {
	b := &t.block
	if !b.hasResidual {
		t.markDone(channel, &b.rectangle)
		return
	}
	for i := range t.transforms {
		u := &t.transforms[i]
		r := rectangle{u.x, u.y, u.width, u.height}
		isUsed := true
		switch {
		case b.parts == partsNone:
		case channel == 1:
			// The prediction of chroma is for the full block, after the last part of luma.
			isUsed = i == b.partCount-1
			r = b.rectangle
		case b.parts == partsBeside && r.width < 4:
			// One prediction is for more than one part, because it has a width of 4 or more.
			isUsed = i%(4/r.width) == 0
			r.width = 4
		}
		if isUsed {
			switch {
			case b.mode != modeIntra:
			case channel == 0:
				p.predictIntra(t, &r, planeY)
			case b.chromaMode >= intraFromLuma:
				p.predictFromLuma(t, &r)
			default:
				p.predictIntra(t, &r, planeCb)
				p.predictIntra(t, &r, planeCr)
			}
			t.markDone(channel, &r)
		}
		t.restore(u, channel)
		for j := range u.blocks[:u.count] {
			from := &u.blocks[j]
			if (from.plane > 0) != (channel == 1) || !from.isCoded && !b.isTransformed && (channel == 0 || !u.isJoint) {
				continue
			}
			to := &p.planes[from.plane]
			p.kernels.addResidual(to.at(from.x>>t.shiftX[from.plane], from.y>>t.shiftY[from.plane]), to.stride, from.coefficients, from.width, p.most)
		}
	}
}

// addResidual adds the residual to the samples of a block.
//
// Parameters:
//   - pix, stride: the samples.
//   - residual: the residual.
//   - width: the width of the block.
//   - most: the largest value of a sample.
func addResidual[P sample](pix []P, stride int, residual []int32, width int, most int32) {
	for len(residual) > 0 {
		row := pix[:width]
		for x, v := range residual[:width] {
			row[x] = limit[P](int32(row[x])+v, most)
		}
		if residual = residual[width:]; len(residual) > 0 {
			pix = pix[stride:]
		}
	}
}

// copyBlock makes the prediction of a block from an other part of the current picture.
//
// Parameters:
//   - t: the tree with the block.
//   - plane: the plane.
func (p *samplePainter[P]) copyBlock(t *tree, plane int) {
	b := &t.block
	v := b.motion.vectors[0]
	shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
	from, to := &p.copies[plane], &p.planes[plane]
	x := (b.x>>shiftX + int(v.x>>(4+shiftX))) & (from.stride - 1)
	y := (b.y>>shiftY + int(v.y>>(4+shiftY))) & (t.blockSize>>shiftY - 1)
	width, height := b.width>>shiftX, b.height>>shiftY
	// A block can continue at the start of the rows.
	first := min(width, from.stride-x)
	for i := range min(height, t.blockSize>>shiftY-y) {
		row := to.at(b.x>>shiftX, b.y>>shiftY+i)[:width]
		copy(row[:first], from.at(x, y+i))
		copy(row[first:], from.at(0, y+i))
	}
}

// keepCopy keeps the samples of the current block for the blocks that copy them.
//
// Parameters:
//   - t: the tree with the block.
//   - plane: the plane.
func (p *samplePainter[P]) keepCopy(t *tree, plane int) {
	b := &t.block
	shiftX, shiftY := t.shiftX[plane], t.shiftY[plane]
	from, to := &p.planes[plane], &p.copies[plane]
	x, y := b.x>>shiftX&(to.stride-1), b.y>>shiftY&(t.blockSize>>shiftY-1)
	for i := range b.height >> shiftY {
		copy(to.at(x, y+i), from.at(b.x>>shiftX, b.y>>shiftY+i)[:b.width>>shiftX])
	}
}

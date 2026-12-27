// Prediction of chroma from luma in VVC pictures
// Copyright (C) 2021-2023 Nuomi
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

// Ported to Go from libavcodec/vvc/intra_template.c in FFmpeg 9.1.

package vvc

import "math/bits"

// lumaRow calculates the luma at the positions of chroma samples.
//
// Parameters:
//   - to: the output, for adjacent chroma samples.
//   - x, y: the position of the first chroma sample in the luma plane.
//   - hasLeft, hasAbove: true if the luma samples before the position are available.
//   - isEdge: true if only the row of the position is available.
func (p *samplePainter[P]) lumaRow(to []int32, t *tree, x, y int, hasLeft, hasAbove, isEdge bool) {
	plane := &p.planes[planeY]
	row := plane.pix[y*plane.stride+x:]
	if t.shiftX[planeCb] == 0 {
		for i := range to {
			to[i] = int32(row[i])
		}
		return
	}
	row = row[:2*len(to)]
	last := int32(row[0]) // The sample to the left.
	if hasLeft {
		last = int32(plane.pix[y*plane.stride+x-1])
	}
	if t.shiftY[planeCb] == 0 || isEdge {
		for i := range to {
			v, next := int32(row[2*i]), int32(row[2*i+1])
			to[i] = (last + 2*v + next + 2) >> 2
			last = next
		}
		return
	}
	below := plane.pix[(y+1)*plane.stride+x:][:len(row)]
	if t.ChromaVerticalCollocatedFlag {
		above := row
		if hasAbove {
			above = plane.pix[(y-1)*plane.stride+x:][:len(row)]
		}
		for i := range to {
			v, next := int32(row[2*i]), int32(row[2*i+1])
			to[i] = (last + int32(above[2*i]) + 4*v + next + int32(below[2*i]) + 4) >> 3
			last = next
		}
		return
	}
	lastBelow := int32(below[0])
	if hasLeft {
		lastBelow = int32(plane.pix[(y+1)*plane.stride+x-1])
	}
	for i := range to {
		v, next := int32(row[2*i]), int32(row[2*i+1])
		w, nextBelow := int32(below[2*i]), int32(below[2*i+1])
		to[i] = (last + lastBelow + 2*(v+w) + next + nextBelow + 4) >> 3
		last, lastBelow = next, nextBelow
	}
}

// linear is a linear function that gives a chroma sample for a luma value.
type linear struct {
	factor, base int32
	shift        uint
}

// predictFromLuma predicts the chroma of a block from its luma.
//
// Parameters:
//   - t: the tree with the current coding block.
//   - r: the area in the luma plane.
func (p *samplePainter[P]) predictFromLuma(t *tree, r *rectangle) {
	hasAbove := t.availableAbove(r.x, r.y, 1, planeY) > 0
	hasLeft := t.availableLeft(r.x, r.y, 1, planeY) > 0
	shiftX, shiftY := t.shiftX[planeCb], t.shiftY[planeCb]
	x, y, width, height := r.x>>shiftX, r.y>>shiftY, r.width>>shiftX, r.height>>shiftY
	functions := [2]linear{{base: (p.most + 1) / 2}, {base: (p.most + 1) / 2}}
	if hasAbove || hasLeft {
		p.fitLuma(&functions, t, r, hasLeft, hasAbove)
	}
	luma := p.lumaValues[:width]
	for i := range height {
		p.lumaRow(luma, t, r.x, r.y+i<<shiftY, hasLeft, hasAbove || i > 0, false)
		for j := range functions {
			f := &functions[j]
			row := p.planes[planeCb+j].at(x, y+i)[:width]
			for k, v := range luma {
				row[k] = limit[P]((v*f.factor)>>f.shift+f.base, p.most)
			}
		}
	}
}

// fitLuma finds the functions for the chroma from adjacent samples.
//
// Parameters:
//   - to: the output, for the two chroma planes. It does not change if there are no samples.
//   - t: the tree with the current coding block.
//   - r: the area in the luma plane.
//   - hasLeft, hasAbove: true if the adjacent samples are available.
func (p *samplePainter[P]) fitLuma(to *[2]linear, t *tree, r *rectangle, hasLeft, hasAbove bool) {
	shiftX, shiftY := t.shiftX[planeCb], t.shiftY[planeCb]
	x, y, width, height := r.x>>shiftX, r.y>>shiftY, r.width>>shiftX, r.height>>shiftY
	mode := t.block.chromaMode
	above, left := 0, 0 // The numbers of available samples.
	switch mode {
	case intraFromLuma:
		above, left = width*boolean(hasAbove), height*boolean(hasLeft)
	case intraFromAbove:
		if hasAbove {
			above = t.availableAbove(x, y, width+min(width, height), planeCb)
		}
	default:
		if hasLeft {
			left = t.availableLeft(x, y, height+min(width, height), planeCb)
		}
	}
	if above == 0 && left == 0 {
		return
	}
	isOneSide := uint(boolean(!hasAbove || !hasLeft || mode != intraFromLuma))
	var samples [3][8]int32
	used := 0
	eachSample := func(count int, read func(at int)) {
		start, step := count>>(2+isOneSide), max(1, count>>(1+isOneSide))
		for i := range min(count, 2<<isOneSide) {
			read(start + i*step)
			used++
		}
	}
	isEdge := r.y == t.blockY || shiftY == 0
	lumaY := r.y - 1
	if !isEdge {
		lumaY = r.y - 2
	}
	eachSample(above, func(at int) {
		p.lumaRow(samples[0][used:used+1], t, r.x+at<<shiftX, lumaY, at > 0 || hasLeft, true, isEdge)
		samples[1][used], samples[2][used] = int32(p.planes[planeCb].at(x+at, y-1)[0]), int32(p.planes[planeCr].at(x+at, y-1)[0])
	})
	eachSample(left, func(at int) {
		p.lumaRow(samples[0][used:used+1], t, r.x-1<<shiftX, r.y+at<<shiftY, true, at > 0 || hasAbove, false)
		samples[1][used], samples[2][used] = int32(p.planes[planeCb].at(x-1, y+at)[0]), int32(p.planes[planeCr].at(x-1, y+at)[0])
	})
	if used == 2 {
		for i := range samples {
			s := &samples[i]
			s[0], s[1], s[2], s[3] = s[1], s[0], s[1], s[0]
		}
	}
	// Two samples have a small luma value, and two samples have a large one.
	luma := &samples[0]
	small, large := [2]int{0, 2}, [2]int{1, 3}
	if luma[small[0]] > luma[small[1]] {
		small[0], small[1] = small[1], small[0]
	}
	if luma[large[0]] > luma[large[1]] {
		large[0], large[1] = large[1], large[0]
	}
	if luma[small[0]] > luma[large[1]] {
		small, large = large, small
	}
	if luma[small[1]] > luma[large[0]] {
		small[1], large[0] = large[0], small[1]
	}
	mean := func(plane int, of *[2]int) int32 { return (samples[plane][of[0]] + samples[plane][of[1]] + 1) >> 1 }
	least := mean(0, &small)
	distance := mean(0, &large) - least
	for i := range to {
		base := mean(i+1, &small)
		to[i] = newLinear(least, base, distance, mean(i+1, &large)-base)
	}
}

// newLinear returns the function through two points.
//
// Parameters:
//   - x, y: the first point.
//   - distanceX, distanceY: the distance to the second point.
func newLinear(x, y, distanceX, distanceY int32) linear {
	if distanceX == 0 {
		return linear{base: y}
	}
	// These are the four bits after the first one of the reciprocal of a number, for its four bits after the first one.
	reciprocals := [16]int32{0, 7, 6, 5, 5, 4, 4, 3, 3, 2, 2, 1, 1, 1, 1, 0}
	bitsX := bits.Len32(uint32(distanceX)) - 1
	part := distanceX << 4 >> uint(bitsX) & 15
	if part != 0 {
		bitsX++
	}
	bitsY := bits.Len32(uint32(max(distanceY, -distanceY)))
	f := linear{factor: (distanceY*(reciprocals[part]|8) + 1<<uint(bitsY)>>1) >> uint(bitsY), shift: uint(max(1, 3+bitsX-bitsY))}
	if 3+bitsX-bitsY < 1 {
		switch {
		case f.factor < 0:
			f.factor = -15
		case f.factor > 0:
			f.factor = 15
		}
	}
	f.base = y - (f.factor*x)>>f.shift
	return f
}

// chromaFactor implements [painter].
func (p *samplePainter[P]) chromaFactor(t *tree) int32 {
	size := min(t.blockSize, 64)
	x, y := t.block.x&^(size-1), t.block.y&^(size-1)
	if p.factorX == x && p.factorY == y {
		return p.factor
	}
	plane := &p.planes[planeY]
	sum, count := 0, 0
	add := func(start, step, available int) {
		last := 0
		for i := range size {
			if i < available {
				last = int(plane.pix[start+i*step])
			}
			sum += last
		}
		count += size
	}
	at := y*plane.stride + x
	if t.availableLeft(x, y, 1, planeY) > 0 {
		add(at-1, plane.stride, t.height-y)
	}
	if t.availableAbove(x, y, 1, planeY) > 0 {
		add(at-plane.stride, 1, t.width-x)
	}
	mean := int(p.most+1) / 2
	if count > 0 {
		mean = (sum + count/2) >> uint(logarithm(count))
	}
	c := t.slice.picture.curves
	part := c.firstPart
	for part <= c.lastPart && mean >= c.edges[part+1] {
		part++
	}
	p.factorX, p.factorY, p.factor = x, y, int32(c.chromaFactors[min(part, curveParts-1)])
	return p.factor
}

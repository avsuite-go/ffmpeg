// Blocks of the Bink video decoder
// Copyright (c) 2009 Konstantin Shishkov
// Copyright (C) 2011 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/bink.c in FFmpeg 9.1.

package radvideo

import (
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// plane is the part of the decoder for one plane.
type plane struct {
	*bink
	*bitio.LittleReader
	pixels []byte
	stride int
	source []byte // The pixels for the copies.
	limit  int    // The last position in the source from which a block can come.
	biasY  int    // The first picture of the version b has a different vertical vector.
}

// planeSize returns the size of a plane in pixels and in blocks.
//
// Parameters:
//   - f: the picture.
//   - number: the number of the plane.
func planeSize(f *avutil.Frame, number int) (width, height, columns, rows int) {
	shift := 0
	if number == 1 || number == 2 {
		shift = 1
	}
	size := blockSize << shift
	return f.Width >> shift, f.Height >> shift, (f.Width + size - 1) / size, (f.Height + size - 1) / size
}

// readPlane reads a plane. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - r: the packet.
//   - number: the number of the plane.
//   - isFirst: this is the first picture.
func (d *bink) readPlane(f *avutil.Frame, r *bitio.LittleReader, number int, isFirst bool) bool {
	width, height, columns, rows := planeSize(f, number)
	p := plane{bink: d, LittleReader: r, pixels: f.Data[number], stride: f.Linesize[number]}
	p.source, p.limit = p.pixels, ((rows-1)*p.stride+columns-1)*blockSize
	switch {
	case d.isOld():
		if isFirst {
			p.biasY = -15
		}
		for i := range d.bundles.all {
			d.bundles.all[i].size = 13
			d.bundles.all[i].reset()
		}
	case d.version == 'k' && r.Flag():
		color := byte(r.Bits(8))
		for y := range height {
			fill(p.pixels[y*p.stride:][:width], color)
		}
		rows = 0
	default:
		d.bundles.setSizes(max(width, blockSize), columns)
		if !d.bundles.start() {
			return false
		}
		if d.last != nil {
			p.source = d.last.Data[number]
		} else {
			p.limit = (columns - 1) * blockSize
		}
	}
	for y := range rows {
		if isOld := d.isOld(); isOld && !d.bundles.readOldRow() || !isOld && !d.bundles.readRow(d.version) || !p.readBlocks(y, columns) {
			return false
		}
	}
	// The next plane starts at a multiple of 32 bits.
	r.SetPosition((r.Position() + 31) &^ 31)
	return true
}

// readBlocks reads a row of blocks, after the bundles have the values. It returns false if the data is not correct.
//
// Parameters:
//   - y: the number of the row.
//   - columns: the number of blocks.
func (p *plane) readBlocks(y, columns int) bool {
	b, isOld := p.bundles, p.isOld()
	for x := 0; x < columns; x++ {
		at := (y*p.stride + x) * blockSize
		dst := p.pixels[at:]
		kind := b.value(blockTypes)
		if isOld {
			if int(kind) >= len(oldBlocks) {
				return false
			}
			kind = oldBlocks[kind]
		}
		isCorrect := true
		switch kind {
		case skipBlock:
			if !isOld {
				copyBlock(dst, p.source[at:], p.stride)
			}
		case largeBlock:
			// In the odd rows and columns, this type is for a block that is already complete.
			if (x|y)&1 == 0 {
				isCorrect = p.readLarge(dst)
			}
			x++
		case moveBlock:
			isCorrect = p.move(at)
		case residueBlock:
			isCorrect = p.move(at) && p.readResidue(dst)
		case interBlock:
			isCorrect = p.move(at) && p.readInter(dst)
		default:
			isCorrect = p.readBlock(kind, dst, p.stride)
		}
		if !isCorrect {
			return false
		}
	}
	return true
}

// copyBlock copies a block.
//
// Parameters:
//   - dst, src: the pixels.
//   - stride: the distance between two rows.
func copyBlock(dst, src []byte, stride int) {
	for y := range blockSize {
		copy(dst[y*stride:][:blockSize], src[y*stride:])
	}
}

// move copies a block with a vector. It returns false if the vector is not correct, but the version b ignores such a vector.
//
// Parameters:
//   - at: the position of the block.
func (p *plane) move(at int) bool {
	x := int(int8(p.bundles.value(moveX)))
	y := int(int8(p.bundles.value(moveY))) + p.biasY
	from := at + y*p.stride + x
	if from < 0 || from > p.limit {
		return p.isOld()
	}
	dst, src := p.pixels[at:], p.source[from:]
	if !p.isOld() {
		copyBlock(dst, src, p.stride)
		return true
	}
	// The two blocks can overlap.
	var block [blockSize * blockSize]byte
	for y := range blockSize {
		copy(block[y*blockSize:][:blockSize], src[y*p.stride:])
	}
	for y := range blockSize {
		copy(dst[y*p.stride:][:blockSize], block[y*blockSize:])
	}
	return true
}

// readLarge reads a block with 16x16 pixels. It returns false if the data is not correct.
//
// Parameters:
//   - dst: the pixels.
func (p *plane) readLarge(dst []byte) bool {
	kind := p.bundles.value(largeTypes)
	switch kind {
	case fillBlock:
		color := p.bundles.value(blockColors)
		for y := range 2 * blockSize {
			fill(dst[y*p.stride:][:2*blockSize], color)
		}
		return true
	case runBlock:
		if p.Left() < 4 {
			return false
		}
	case intraBlock, patternBlock, rawBlock:
	default:
		return false
	}
	var block [blockSize * blockSize]byte
	if !p.readBlock(kind, block[:], blockSize) {
		return false
	}
	for y := range 2 * blockSize {
		row, src := dst[y*p.stride:][:2*blockSize], block[y/2*blockSize:][:blockSize]
		for x, v := range src {
			row[2*x], row[2*x+1] = v, v
		}
	}
	return true
}

// readBlock reads a block that does not depend on other blocks. It returns false if the data is not correct.
//
// Parameters:
//   - kind: the type of the block.
//   - dst, stride: the pixels, and the distance between two rows.
func (p *plane) readBlock(kind byte, dst []byte, stride int) bool {
	b := p.bundles
	switch kind {
	case runBlock:
		return p.readRuns(dst, stride)
	case intraBlock:
		var block [64]int32
		block[0] = b.wideValue(intraDC)
		if !p.readCoefficients(&block, intraFactor, p.factors.intra) {
			return false
		}
		transform(&block)
		for y := range blockSize {
			row := dst[y*stride:][:blockSize]
			for x := range row {
				row[x] = byte(block[y*blockSize+x])
			}
		}
	case fillBlock:
		color := b.value(blockColors)
		for y := range blockSize {
			fill(dst[y*stride:][:blockSize], color)
		}
	case patternBlock:
		colors := [2]byte{b.value(blockColors), b.value(blockColors)}
		for y := range blockSize {
			row, pattern := dst[y*stride:][:blockSize], b.value(patterns)
			for x := range row {
				row[x] = colors[pattern>>x&1]
			}
		}
	case rawBlock:
		pixels := b.colors()
		for y := range blockSize {
			copy(dst[y*stride:][:blockSize], pixels[y*blockSize:])
		}
	default:
		return false
	}
	return true
}

// readRuns reads a block with runs of pixels. It returns false if a run is too long.
//
// Parameters:
//   - dst, stride: the pixels, and the distance between two rows.
func (p *plane) readRuns(dst []byte, stride int) bool {
	b := p.bundles
	scan := binkPatterns[p.Bits(4)][:]
	for i := 0; i < 63; {
		var isEqual bool
		var run int
		if p.isOld() {
			isEqual = p.Flag()
			run = int(p.Bits(int(oldRunBits[i]))) + 1
		} else {
			run = int(b.value(runLengths)) + 1
		}
		if i += run; i > 64 {
			return false
		}
		if !p.isOld() {
			isEqual = p.Flag()
		}
		var color byte
		if isEqual {
			color = b.value(blockColors)
		}
		for _, position := range scan[:run] {
			if !isEqual {
				color = b.value(blockColors)
			}
			dst[int(position>>3)*stride+int(position&7)] = color
		}
		scan = scan[run:]
	}
	if len(scan) == 1 {
		dst[int(scan[0]>>3)*stride+int(scan[0]&7)] = b.value(blockColors)
	}
	return true
}

// readInter reads the coefficients for a block with a vector. It returns false if the data is not correct.
//
// Parameters:
//   - dst: the pixels of the block after the copy.
func (p *plane) readInter(dst []byte) bool {
	var block [64]int32
	block[0] = p.bundles.wideValue(interDC)
	if !p.readCoefficients(&block, interFactor, p.factors.inter) {
		return false
	}
	transform(&block)
	p.add(dst, &block)
	return true
}

// add adds differences to a block.
//
// Parameters:
//   - dst: the pixels.
//   - block: the differences.
func (p *plane) add(dst []byte, block *[64]int32) {
	for y := range blockSize {
		row := dst[y*p.stride:][:blockSize]
		for x := range row {
			row[x] += byte(block[y*blockSize+x])
		}
	}
}

// coefficientList is the list of the coefficients that a block can have. An element is one coefficient, or a group of 4 or more
// coefficients. The groups become smaller while the decoder reads the block.
type coefficientList struct {
	*bitio.LittleReader
	elements   [128]coefficientGroup
	start, end int
}

// coefficientGroup is an element of a [coefficientList].
type coefficientGroup struct {
	first uint8
	kind  uint8
}

// The types of the groups.
const (
	group20 = iota // 4 coefficients, and then a group of 16.
	group16
	group4
	single
)

// newCoefficientList makes a list.
//
// Parameters:
//   - r: the data.
//   - more: the elements after the three large groups.
func newCoefficientList(r *bitio.LittleReader, more ...coefficientGroup) *coefficientList {
	l := &coefficientList{LittleReader: r, start: 64, end: 64}
	for _, first := range [3]uint8{4, 24, 44} {
		l.add(coefficientGroup{first, group20})
	}
	for _, g := range more {
		l.add(g)
	}
	return l
}

// add adds an element at the end.
//
// Parameters:
//   - g: the element.
func (l *coefficientList) add(g coefficientGroup) {
	l.elements[l.end] = g
	l.end++
}

// pass reads the coefficients that get their first bit in one pass.
//
// Parameters:
//   - found: reads the coefficient with a number. If it returns false, the block is complete.
func (l *coefficientList) pass(found func(number uint8) bool) bool {
	for at := l.start; at < l.end; {
		g := &l.elements[at]
		if *g == (coefficientGroup{}) || !l.Flag() {
			at++
			continue
		}
		first := g.first
		switch g.kind {
		case group20, group4:
			if g.kind == group20 {
				*g = coefficientGroup{first + 4, group16}
			} else {
				*g = coefficientGroup{}
				at++
			}
			for i := range uint8(4) {
				if l.Flag() {
					// The coefficient is smaller, and has its first bit in a later pass.
					l.start--
					l.elements[l.start] = coefficientGroup{first + i, single}
				} else if !found(first + i) {
					return false
				}
			}
		case group16:
			g.kind = group4
			for i := range uint8(3) {
				l.add(coefficientGroup{first + 4*(i+1), group4})
			}
		case single:
			*g = coefficientGroup{}
			at++
			if !found(first) {
				return false
			}
		}
	}
	return true
}

// readCoefficients reads the coefficients of a block, and multiplies them by the factors. It returns false if the data is not correct.
//
// Parameters:
//   - block: the block. The first coefficient is already there.
//   - kind: the values that have the number of the factors, for the version b.
//   - all: all factors.
func (p *plane) readCoefficients(block *[64]int32, kind int, all *[16][64]int32) bool {
	number := 0
	if p.isOld() {
		number = int(p.bundles.value(kind))
	}
	if p.Left() < 4 {
		return false
	}
	var used [64]uint8
	count := 0
	size := int(p.Bits(4)) - 1
	l := newCoefficientList(p.LittleReader, coefficientGroup{1, single}, coefficientGroup{2, single}, coefficientGroup{3, single})
	found := func(number uint8) bool {
		v := int32(1)
		if size > 0 {
			v = int32(p.Bits(size)) | 1<<size
		}
		if p.Flag() {
			v = -v
		}
		block[binkScan[number&63]] = v
		used[count&63] = number & 63
		count++
		return true
	}
	for ; size >= 0; size-- {
		l.pass(found)
	}
	if !p.isOld() {
		number = int(p.Bits(4))
	}
	if number > 15 {
		return false
	}
	factors := &all[number]
	block[0] = block[0] * factors[0] >> 11
	for _, i := range used[:count] {
		v := &block[binkScan[i]]
		*v = *v * factors[i] >> 11
	}
	return true
}

// readResidue reads differences and adds them to a block. The result is always true.
//
// Parameters:
//   - dst: the pixels of the block after the copy.
func (p *plane) readResidue(dst []byte) bool {
	var left int // The number of bits that the block has.
	if p.isOld() {
		left = int(p.bundles.value(residueCount))
	} else {
		left = int(p.Bits(7))
	}
	var block [64]int32
	var used [64]uint8
	count := 0
	mask := int32(1) << p.Bits(3)
	l := newCoefficientList(p.LittleReader, coefficientGroup{0, group4})
	found := func(number uint8) bool {
		position := binkScan[number&63]
		used[count&63] = position
		count++
		if block[position] = mask; p.Flag() {
			block[position] = -mask
		}
		left--
		return left >= 0
	}
	read := func() bool {
		for _, position := range used[:count] {
			if !p.Flag() {
				continue
			}
			if v := &block[position]; *v < 0 {
				*v -= mask
			} else {
				*v += mask
			}
			if left--; left < 0 {
				return false
			}
		}
		return l.pass(found)
	}
	for mask != 0 && read() {
		mask >>= 1
	}
	p.add(dst, &block)
	return true
}

// transform does the inverse cosine transform.
//
// Parameters:
//   - block: the coefficients, and then the pixels or the differences.
func transform(block *[64]int32) {
	const round = 0x7F
	for x := range blockSize {
		c := (*[57]int32)(block[x:])
		if c[8]|c[16]|c[24]|c[32]|c[40]|c[48]|c[56] == 0 {
			v := c[0]
			c[8], c[16], c[24], c[32], c[40], c[48], c[56] = v, v, v, v, v, v, v
			continue
		}
		c[0], c[8], c[16], c[24], c[32], c[40], c[48], c[56] = transform8(c[0], c[8], c[16], c[24], c[32], c[40], c[48], c[56])
	}
	for y := range blockSize {
		c := (*[blockSize]int32)(block[y*blockSize:])
		c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7] = transform8(c[0], c[1], c[2], c[3], c[4], c[5], c[6], c[7])
		for x := range c {
			c[x] = (c[x] + round) >> 8
		}
	}
}

// transform8 does the transform for one row or column.
//
// Parameters:
//   - s0 to s7: the coefficients.
func transform8(s0, s1, s2, s3, s4, s5, s6, s7 int32) (d0, d1, d2, d3, d4, d5, d6, d7 int32) {
	const (
		scale = 11
		half  = 2896 // The square root of 1/2.
		low   = 2217
		high  = 3784
		both  = -5352
	)
	a0, a1 := s0+s4, s0-s4
	a2 := s2 + s6
	a3 := half*(s2-s6)>>scale - a2
	a4, a5 := s5+s3, s5-s3
	a6, a7 := s1+s7, s1-s7
	b0 := a4 + a6
	b1 := high * (a5 + a7) >> scale
	b2 := both*a5>>scale - b0 + b1
	b3 := half*(a6-a4)>>scale - b2
	b4 := low*a7>>scale + b3 - b1
	return a0 + a2 + b0, a1 + a3 + b2, a1 - a3 + b3, a0 - a2 - b4, a0 - a2 + b4, a1 - a3 - b3, a1 + a3 - b2, a0 + a2 - b0
}

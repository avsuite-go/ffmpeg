// The motion data of Dirac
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

// Ported to Go from libavcodec/diracdec.c in FFmpeg 9.1.

package dirac

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// maxBlock is the largest number of rows and columns in a block.
const maxBlock = 32

// blockMode tells how the decoder predicts a block.
type blockMode uint8

const (
	useFirst  blockMode = 1 << iota // The block uses the first reference.
	useSecond                       // The block uses the second reference.
	useGlobal                       // The vectors are from the motion of the full picture.
)

// vector is a motion vector.
type vector struct{ x, y int16 }

// block has the motion data of a block.
type block struct {
	mode    blockMode
	vectors [2]vector // One for each reference.
	levels  [3]int16  // The average of each plane, if there is no reference. It is relative to the middle of the range.
}

// blockSize is the size of the blocks in a plane. The blocks overlap.
type blockSize struct {
	width, height int // With the pixels that other blocks also have.
	stepX, stepY  int // The distance between two blocks.
}

// globalMotion describes the motion of the full picture.
type globalMotion struct {
	pan              [2]int32
	matrix           [2][2]int32 // Zoom, rotation and shear.
	matrixShift      uint32
	perspective      [2]int32
	perspectiveShift uint32
}

// vector returns the motion vector of a block.
//
// Parameters:
//   - x, y: the position of the block.
func (g *globalMotion) vector(x, y int) vector {
	a, b := int64(x), int64(y)
	scale := int64(1)<<g.perspectiveShift - (int64(g.perspective[0])*a + int64(g.perspective[1])*b)
	shift := g.matrixShift + g.perspectiveShift
	axis := func(i int) int16 {
		v := int64(g.matrix[i][0])*a + int64(g.matrix[i][1])*b + int64(g.pan[i])<<g.matrixShift
		return int16((scale*v + 1<<shift) >> shift)
	}
	return vector{axis(0), axis(1)}
}

// weights are the factors for the pixels from the references. The result has the unit 1 << shift.
type weights struct {
	factors [2]int32
	shift   uint
}

// plainWeights are the weights if the stream has no weights.
var plainWeights = weights{[2]int32{1, 1}, 1}

// prediction has the parameters for the prediction of a picture.
type prediction struct {
	size      blockSize // For the luma.
	precision uint      // The number of bits after the point in a motion vector.
	hasGlobal bool
	global    [2]globalMotion
	weights
}

// blockSizes are the sizes of the blocks for each index in the stream. The first one is not used.
var blockSizes = [...]blockSize{{}, {4, 4, 4, 4}, {12, 12, 8, 8}, {16, 16, 12, 12}, {24, 24, 16, 16}}

// readPrediction reads the parameters for the prediction of a picture.
func (d *decoder) readPrediction() error {
	r, p := &d.r, &d.prediction
	r.Align()
	index := r.Interleaved()
	if index >= uint32(len(blockSizes)) {
		return picture.Invalid("size of the blocks")
	}
	if p.size = blockSizes[index]; index == 0 {
		// The sizes stay in 8 bits, as in FFmpeg.
		for _, field := range []*int{&p.size.width, &p.size.height, &p.size.stepX, &p.size.stepY} {
			*field = int(uint8(r.Interleaved()))
		}
	}
	if s := &p.size; s.width == 0 || s.height == 0 || s.width&(1<<d.shiftX-1) != 0 || s.height&(1<<d.shiftY-1) != 0 ||
		s.stepX == 0 || s.stepY == 0 || s.stepX < s.width/2 || s.stepY < s.height/2 || s.stepX > s.width || s.stepY > s.height {
		return picture.Invalid("size of the blocks")
	} else if max(s.width, s.height) > maxBlock {
		return picture.Unsupported("size of the blocks")
	}
	if p.precision = uint(uint8(r.Interleaved())); p.precision > 3 {
		return picture.Invalid("precision of the motion")
	}
	if p.hasGlobal = r.Flag(); p.hasGlobal {
		for i := range d.references {
			if err := p.global[i].read(r); err != nil {
				return err
			}
		}
	}
	if r.Interleaved() != 0 {
		return picture.Invalid("prediction mode")
	}
	p.weights = plainWeights
	if r.Flag() {
		p.shift = uint(r.Interleaved())
		if p.shift < 1 || p.shift > 8 {
			p.shift = 1
			return picture.Invalid("weight of the references")
		}
		for i := range d.references {
			p.factors[i] = int32(int16(d.readSigned()))
		}
	}
	return nil
}

// readSigned reads a number with a sign from the headers.
func (d *decoder) readSigned() int32 { return readSigned(&d.r, d.r.Position()+d.r.Left()) }

// read reads the motion of the picture.
//
// Parameters:
//   - r: the bits.
func (g *globalMotion) read(r *bitio.Reader) error {
	*g = globalMotion{}
	end := r.Position() + r.Left()
	pair := func(v *[2]int32) { v[0], v[1] = readSigned(r, end), readSigned(r, end) }
	if r.Flag() {
		pair(&g.pan)
	}
	if r.Flag() {
		g.matrixShift = r.Interleaved()
		pair(&g.matrix[0])
		pair(&g.matrix[1])
	} else {
		g.matrix = [2][2]int32{{1, 0}, {0, 1}}
	}
	if r.Flag() {
		g.perspectiveShift = r.Interleaved()
		pair(&g.perspective)
	}
	if uint64(g.matrixShift)+uint64(g.perspectiveShift) > 30 {
		return picture.Invalid("motion of the picture")
	}
	return nil
}

// These are the arithmetic decoders of the motion data.
const (
	codeModes  = iota
	codeLevels                  // One for each plane.
	codeMotion = codeLevels + 3 // Two for each reference.
	codeCount  = codeMotion + 4
)

// motionReader reads the motion data of the blocks.
type motionReader struct {
	codes     [codeCount]arithmetic
	count     int // The number of references.
	hasGlobal bool
	global    *[2]globalMotion
	stride    int // The number of blocks in a row.
	blocks    []block
}

// readMotion reads the motion data of a picture.
func (d *decoder) readMotion() error {
	const superblock = 4 // The number of rows and columns of blocks in a superblock.
	r, size := &d.r, &d.prediction.size
	r.Align()
	columns := (d.header.Width + superblock*size.stepX - 1) / (superblock * size.stepX)
	rows := (d.header.Height + superblock*size.stepY - 1) / (superblock * size.stepY)
	d.blockColumns, d.blockRows = superblock*columns, superblock*rows
	m := &d.motion
	m.count, m.hasGlobal, m.global, m.stride = d.references, d.prediction.hasGlobal, &d.prediction.global, d.blockColumns
	if n := d.blockColumns * d.blockRows; cap(m.blocks) < n {
		m.blocks = make([]block, n)
	} else {
		m.blocks = m.blocks[:n]
	}
	code := &m.codes[codeModes]
	code.start(r, r.Interleaved())
	splits, err := readSplits(code, columns, rows)
	if err != nil {
		return err
	}
	code.start(r, r.Interleaved())
	used := []*arithmetic{code}
	for i := range 2 * m.count {
		used = append(used, &m.codes[codeMotion+i])
	}
	for i := range 3 {
		used = append(used, &m.codes[codeLevels+i])
	}
	for _, a := range used[1:] {
		a.start(r, r.Interleaved())
	}
	for i, split := range splits {
		count, step := 1<<split, superblock>>split
		for y := range count {
			for x := range count {
				m.readBlock(i%columns*superblock+x*step, i/columns*superblock+y*step, step)
			}
		}
	}
	for _, a := range used {
		if err := a.err(); err != nil {
			return err
		}
	}
	return nil
}

// readSplits reads how the stream divides each superblock into blocks. The value 0 is one block, and 2 is 16 blocks.
//
// Parameters:
//   - a: the arithmetic decoder.
//   - columns, rows: the number of superblocks.
func readSplits(a *arithmetic, columns, rows int) ([]uint8, error) {
	averages := [...]uint8{0, 0, 1, 1, 1, 2, 2} // For the sum of three neighbors.
	splits := make([]uint8, columns*rows)
	for i := range splits {
		v := a.unsigned(contextSplit, contextMotionData)
		if v > 2 {
			return nil, picture.Invalid("size of a block")
		}
		guess := uint8(0)
		switch hasLeft, hasAbove := i%columns != 0, i >= columns; {
		case hasLeft && hasAbove:
			guess = averages[splits[i-1]+splits[i-columns]+splits[i-columns-1]]
		case hasLeft:
			guess = splits[i-1]
		case hasAbove:
			guess = splits[i-columns]
		}
		splits[i] = (uint8(v) + guess) % 3
	}
	return splits, nil
}

// readBlock reads the motion data of a block.
//
// Parameters:
//   - x, y: the position of the block in units of the smallest block.
//   - size: the number of rows and columns of the smallest blocks that get the data.
func (m *motionReader) readBlock(x, y, size int) {
	at := y*m.stride + x
	// These are the neighbors: left, above, and the block between them.
	var near [3]*block
	if x > 0 {
		near[0] = &m.blocks[at-1]
	}
	if y > 0 {
		near[1] = &m.blocks[at-m.stride]
	}
	if x > 0 && y > 0 {
		near[2] = &m.blocks[at-m.stride-1]
	}
	b := block{}
	modes := &m.codes[codeModes]
	for i := range m.count {
		flag := blockMode(1) << i
		b.mode |= guessMode(&near, flag) ^ blockMode(modes.bit(contextReference+i)<<i)
	}
	if b.mode == 0 {
		b.levels = guessLevels(&near)
		for i := range b.levels {
			b.levels[i] += int16(m.codes[codeLevels+i].signed(contextLevel, contextMotionData))
		}
	} else {
		if m.hasGlobal {
			b.mode |= guessMode(&near, useGlobal) ^ blockMode(modes.bit(contextGlobal)<<2)
		}
		for i := range m.count {
			switch {
			case b.mode&(1<<i) == 0:
			case b.mode&useGlobal != 0:
				b.vectors[i] = m.global[i].vector(x, y)
			default:
				v := guessVector(&near, i)
				v.x += int16(m.codes[codeMotion+2*i].signed(contextMotion, contextMotionData))
				v.y += int16(m.codes[codeMotion+2*i+1].signed(contextMotion, contextMotionData))
				b.vectors[i] = v
			}
		}
	}
	for row := range size {
		row := m.blocks[at+row*m.stride:][:size]
		for i := range row {
			row[i] = b
		}
	}
}

// guessMode predicts one flag of the mode of a block.
//
// Parameters:
//   - near: the neighbors, or nil.
//   - flag: the flag.
func guessMode(near *[3]*block, flag blockMode) blockMode {
	count, set := 0, 0
	for _, b := range near {
		if b != nil {
			count++
			if b.mode&flag != 0 {
				set++
			}
		}
	}
	if set > count/2 {
		return flag
	}
	return 0
}

// guessLevels predicts the averages of a block.
//
// Parameters:
//   - near: the neighbors, or nil.
func guessLevels(near *[3]*block) (levels [3]int16) {
	count := 0
	for _, b := range near {
		if b != nil && b.mode&(useFirst|useSecond) == 0 {
			count++
			for i := range levels {
				levels[i] += b.levels[i]
			}
		}
	}
	for i, v := range levels {
		switch count {
		case 2:
			levels[i] = int16((int32(v) + 1) >> 1)
		case 3:
			levels[i] = int16(third(int32(v)))
		}
	}
	return levels
}

// guessVector predicts a motion vector.
//
// Parameters:
//   - near: the neighbors, or nil.
//   - reference: the index of the reference.
func guessVector(near *[3]*block, reference int) vector {
	var v [3]vector
	count := 0
	for _, b := range near {
		if b != nil && b.mode&(useFirst<<reference|useGlobal) == useFirst<<reference {
			v[count] = b.vectors[reference]
			count++
		}
	}
	switch count {
	case 2:
		return vector{int16((int(v[0].x) + int(v[1].x) + 1) >> 1), int16((int(v[0].y) + int(v[1].y) + 1) >> 1)}
	case 3:
		return vector{blocks.Median(v[0].x, v[1].x, v[2].x), blocks.Median(v[0].y, v[1].y, v[2].y)}
	}
	return v[0]
}

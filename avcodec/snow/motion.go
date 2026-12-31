// The motion data of Snow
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

// Ported to Go from libavcodec/snowdec.c and libavcodec/snow.h in FFmpeg 9.1.

package snow

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

const (
	blockSize     = 16 // The size of the largest blocks. A block can have four small blocks.
	maxReferences = 8
)

// block has the prediction of a block.
type block struct {
	x, y      int16 // The motion vector.
	reference uint8
	color     [3]uint8 // For blocks without a reference.
	isIntra   bool
	level     uint8 // It is 1 for small blocks.
	isDone    bool  // The encoder cannot improve the block until a neighbor changes.
}

// middle is the neighbor of the blocks at the edges.
var middle = block{color: [3]uint8{128, 128, 128}}

// isEqual tells if two blocks have the same prediction.
//
// Parameters:
//   - other: the other block.
func (b *block) isEqual(other *block) bool {
	if b.isIntra && other.isIntra {
		return b.color == other.color
	}
	return b.x == other.x && b.y == other.y && b.reference == other.reference && b.isIntra == other.isIntra
}

// motionStates has the states of the range decoder for the motion data.
type motionStates struct {
	kinds  [3]uint8
	splits [7]uint8
	colors [3]rangecoder.States
	// The first 16 groups are for vectors of the first reference, and the subsequent 16 groups are for the other references. The last
	// groups are for the numbers of references. As in FFmpeg, a very large difference between two vectors uses the subsequent group.
	numbers [3 * contexts]rangecoder.States
}

// contexts is the number of contexts for one type of number.
const contexts = 16

// reset gives all states their initial values.
func (s *motionStates) reset() {
	for i := range s.kinds {
		s.kinds[i] = rangecoder.Middle
	}
	for i := range s.splits {
		s.splits[i] = rangecoder.Middle
	}
	for _, group := range [][]rangecoder.States{s.colors[:], s.numbers[:]} {
		for i := range group {
			group[i].Reset()
		}
	}
}

// logarithm returns the position of the highest bit of a number. The result for zero is zero.
//
// Parameters:
//   - v: the number.
func logarithm(v int) int { return bits.Len(uint(v)|1) - 1 }

// setBlocks calculates the number of blocks and gets the memory for them.
func (d *decoder) setBlocks() {
	d.columns, d.rows = (d.Stream.Width+blockSize-1)/blockSize<<d.depth, (d.Stream.Height+blockSize-1)/blockSize<<d.depth
	if n := d.columns * d.rows; cap(d.blocks) < n {
		d.blocks = make([]block, n)
	}
	d.blocks = d.blocks[:d.columns*d.rows]
}

// readBlocks reads the motion data of a picture. Pictures without references have none.
func (d *decoder) readBlocks() error {
	d.setBlocks()
	isAtEnd := func() bool { return d.r.Position() >= len(d.r.Data()) }
	if d.isKey {
		if isAtEnd() {
			return picture.Invalid("size of the picture")
		}
		return nil
	}
	for y := range d.rows >> d.depth {
		for x := range d.columns >> d.depth {
			if isAtEnd() {
				return picture.Invalid("size of the motion data")
			}
			if err := d.readBlock(0, x, y); err != nil {
				return err
			}
		}
	}
	return nil
}

// around has the neighbors of a block. They select the contexts and predict the block.
type around struct {
	left, top, topLeft, topRight *block
	at, unused                   int // The index of the block, and the binary logarithm of the number of small blocks in a row of it.
}

// findNeighbors returns the neighbors of a block. The parameters are those of [decoder.readBlock].
func (d *decoder) findNeighbors(level, x, y int) around {
	unused := d.depth - level
	at := (x + y*d.columns) << unused
	n := around{left: &middle, top: &middle, at: at, unused: unused}
	if x > 0 {
		n.left = &d.blocks[at-1]
	}
	if y > 0 {
		n.top = &d.blocks[at-d.columns]
	}
	n.topLeft = n.left
	if x > 0 && y > 0 {
		n.topLeft = &d.blocks[at-d.columns-1]
	}
	n.topRight = n.topLeft
	if y > 0 && (x+1)<<unused < d.columns && (x&1 == 0 || level == 0) {
		n.topRight = &d.blocks[at-d.columns+1<<unused]
	}
	return n
}

// splitState returns the state for the decision that a block has no small blocks.
//
// Parameters:
//   - n: the neighbors.
func (s *motionStates) splitState(n *around) *uint8 {
	return &s.splits[2*n.left.level+2*n.top.level+n.topLeft.level+n.topRight.level]
}

// kindState returns the state for the decision that a block has no reference.
//
// Parameters:
//   - n: the neighbors.
func (s *motionStates) kindState(n *around) *uint8 {
	kind := 0
	for _, neighbor := range [2]*block{n.left, n.top} {
		if neighbor.isIntra {
			kind++
		}
	}
	return &s.kinds[kind]
}

// referenceStates returns the states for the number of the reference.
//
// Parameters:
//   - n: the neighbors.
func (s *motionStates) referenceStates(n *around) *rangecoder.States {
	return &s.numbers[2*contexts+logarithm(2*int(n.left.reference))+logarithm(2*int(n.top.reference))]
}

// vectorStates returns the states for one direction of a vector.
//
// Parameters:
//   - reference: the reference.
//   - left, top: the vectors of the neighbors in this direction.
func (s *motionStates) vectorStates(reference uint8, left, top int16) *rangecoder.States {
	difference := int(left) - int(top)
	return &s.numbers[contexts*int(min(reference, 1))+logarithm(2*max(difference, -difference))]
}

// readBlock reads a block, or its four small blocks.
//
// Parameters:
//   - level: 0 for large blocks, 1 for small blocks.
//   - x, y: the position, in blocks of this level.
func (d *decoder) readBlock(level, x, y int) error {
	n, s := d.findNeighbors(level, x, y), &d.motion
	if level != d.depth && !d.r.Bit(s.splitState(&n)) {
		for i := range 4 {
			if err := d.readBlock(level+1, 2*x+i&1, 2*y+i>>1); err != nil {
				return err
			}
		}
		return nil
	}
	b := block{color: n.left.color, level: uint8(level)}
	if b.isIntra = d.r.Bit(s.kindState(&n)); b.isIntra {
		b.x, b.y = d.predictVector(0, &n)
		var changes [3]int32
		for i := range changes[:d.planeCount] {
			changes[i] = d.r.Number(&s.colors[i], true)
			// The stream has the two numbers for the chroma planes before the decoder examines them.
			if i != 1 && (max(changes[0], changes[1], changes[2]) > 255 || min(changes[0], changes[1], changes[2]) < -255) {
				return picture.Invalid("color of a block")
			}
			b.color[i] += uint8(changes[i])
		}
	} else {
		reference := int32(0)
		if d.referenceCount > 1 {
			reference = d.r.Number(s.referenceStates(&n), false)
		}
		if uint32(reference) >= uint32(d.referenceCount) {
			return picture.Invalid("number of a reference")
		}
		b.reference = uint8(reference)
		b.x, b.y = d.predictVector(b.reference, &n)
		b.x += int16(d.r.Number(s.vectorStates(b.reference, n.left.x, n.top.x), true))
		b.y += int16(d.r.Number(s.vectorStates(b.reference, n.left.y, n.top.y), true))
	}
	d.setBlock(&n, b)
	return nil
}

// setBlock keeps the motion data of a block.
//
// Parameters:
//   - n: the neighbors.
//   - b: the motion data.
func (d *decoder) setBlock(n *around, b block) {
	for i := range 1 << n.unused {
		row := d.blocks[n.at+i*d.columns:][:1<<n.unused]
		for j := range row {
			row[j] = b
		}
	}
}

// predictVector returns the median of the vectors of three neighbors.
//
// Parameters:
//   - reference: the reference of the block. The function changes the vectors for the distances to their references.
//   - n: the neighbors.
func (d *decoder) predictVector(reference uint8, n *around) (x, y int16) {
	var all [2][3]int
	for i, b := range [3]*block{n.left, n.top, n.topRight} {
		all[0][i], all[1][i] = int(b.x), int(b.y)
		if d.referenceCount > 1 {
			scale := 256 * (int(reference) + 1) / (int(b.reference) + 1)
			all[0][i], all[1][i] = (all[0][i]*scale+128)>>8, (all[1][i]*scale+128)>>8
		}
	}
	return int16(blocks.Median(all[0][0], all[0][1], all[0][2])), int16(blocks.Median(all[1][0], all[1][1], all[1][2]))
}

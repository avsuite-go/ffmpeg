// Strengths of the H.264 deblocking filter for macroblocks with large parts
// Copyright (c) 2003 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/h264_loopfilter.c and h264_slice.c in FFmpeg 9.1.

package h264

import "encoding/binary"

// hasLargeParts tells if [filter.findLargeStrengths] can find the strengths of the current macroblock.
func (f *filter) hasLargeParts() bool {
	return f.t.has(type16x16|type16x8|type8x16) && !f.picture.adaptive && !f.slice.blockCounts
}

// findLargeStrengths finds the strengths of a macroblock that has one or two parts. Most macroblocks have this type. The motion is
// the same for all blocks of a part, thus it is only necessary to compare the parts with each other and with the neighbors.
//
// Parameters:
//   - most: refer to [findStrengthsPlain].
func (f *filter) findLargeStrengths(most int) {
	counts := &f.grid.counts[f.mb]
	f.strengths = strengthTable{}
	if f.coded[f.mb]&15 != 0 {
		f.addInnerCounts(counts)
	}
	var first, second blockMotion
	f.motionOf(&first, f.mb, 0)
	last := &first
	if !f.t.has(type16x16) {
		direction, corner := 0, 8 // The edge between two parts, and the first block of the second part.
		if f.t.has(type8x16) {
			direction, corner = 1, 2
		}
		last = &second
		f.motionOf(last, f.mb, corner)
		if last.differs(&first, most, f.slice.hasLists) {
			for i := range 4 {
				f.strengths[direction][2][i] = max(f.strengths[direction][2][i], 1)
			}
		}
	}
	// These are the blocks at the top, and then at the left side.
	upper, lower := [2]*blockMotion{&first, &first}, [2]*blockMotion{&first, &first}
	if f.t.has(type8x16) {
		upper[1] = last
	} else if f.t.has(type16x8) {
		lower[1] = last
	}
	if f.topType != 0 && !f.topType.has(typeIntra) {
		f.compareSide(&f.strengths[0][0], upper, side{f.top, f.topType, 12, 1, type8x16}, counts, most)
	}
	if left := f.leftType[0]; left != 0 && !left.has(typeIntra) {
		f.compareSide(&f.strengths[1][0], lower, side{f.left[0], left, 3, 4, type16x8}, counts, most)
	}
}

// addInnerCounts sets the strengths of the edges inside the macroblock where one of the blocks has coefficients.
//
// Parameters:
//   - counts: the numbers of coefficients.
func (f *filter) addInnerCounts(counts *[48]uint8) {
	const low = 0x7F7F7F7F
	var above uint32
	for y := range 4 {
		row := binary.LittleEndian.Uint32(counts[4*y:])
		row = ((row&low + low) | row) >> 6 & 0x02020202 // Each byte is 2 if the count is not zero.
		if y > 0 {
			binary.LittleEndian.PutUint32(f.strengths[0][y][:], row|above)
		}
		above = row
		row |= row << 8
		for x := 1; x < 4; x++ {
			f.strengths[1][x][y] = uint8(row >> (8 * x))
		}
	}
}

// side is the row or the column of blocks in a different macroblock that touches the current macroblock.
type side struct {
	mb          int
	t           blockType
	first, step int       // The number of the first block, and the distance between two blocks.
	divided     blockType // A macroblock of this type has two parts at the side.
}

// compareSide finds the strengths of the edge between the current macroblock and a different one.
//
// Parameters:
//   - to: the output.
//   - own: the motion of the current macroblock, for each half of the edge.
//   - other: the other macroblock.
//   - counts: the numbers of coefficients in the current macroblock.
//   - most: refer to [findStrengthsPlain].
func (f *filter) compareSide(to *[4]uint8, own [2]*blockMotion, other side, counts *[48]uint8, most int) {
	otherCounts := &f.grid.counts[other.mb]
	var motion blockMotion
	var differs bool
	for i := range to {
		block := other.first + i*other.step
		// Compare only when one of the two motions is different from the motions at the position before.
		isNew := i == 0 || other.t.has(type8x8)
		if isNew || i == 2 && other.t.has(other.divided) {
			f.motionOf(&motion, other.mb, block)
			isNew = true
		}
		if isNew || i == 2 && own[0] != own[1] {
			differs = own[i>>1].differs(&motion, most, f.slice.hasLists)
		}
		// The first row and the first column have the same distance between two blocks as the side of the other macroblock.
		if counts[i*other.step]|otherCounts[block] != 0 {
			to[i] = 2
		} else if differs {
			to[i] = 1
		}
	}
}

// motionOf reads the motion of a block.
//
// Parameters:
//   - b: the output.
//   - mb: the position of the macroblock.
//   - block: the number of the block in the macroblock, in rows.
func (f *filter) motionOf(b *blockMotion, mb, block int) {
	b.pictures[0], b.pictures[1] = listNotUsed, listNotUsed
	b.vectors[0], b.vectors[1] = vector{}, vector{}
	m, t := f.picture.motion, f.picture.motion.types[mb]
	pictures := &f.slices[f.owner[mb]-1].references
	for list := range 2 {
		if !t.uses(list) || list == 1 && !f.slice.hasLists {
			continue
		}
		b.vectors[list] = m.vectors[list][mb][block&15]
		if reference := int(m.references[list][mb][block>>2&2|block>>1&1]); reference >= 0 {
			b.pictures[list] = pictures[list][reference%48]
		}
	}
}

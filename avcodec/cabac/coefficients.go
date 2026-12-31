// Coefficients with arithmetic decoding
// Copyright (c) 2003 Laurent Aimar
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

// Ported to Go from libavcodec/h264_cabac.c and hevc/cabac.c in FFmpeg 9.1.

package cabac

// LevelTables select the contexts for the levels. The index depends on the levels before it: 0 to 3 is the number of levels of
// one, and 4 to 7 is the number of larger levels plus three. The assembly code uses the order of the fields.
type LevelTables struct {
	One, Large           [8]uint8 // The offsets of the contexts for the first symbol and for the other symbols.
	AfterOne, AfterLarge [8]uint8 // The subsequent index.
}

// levelsPlain reads the levels of the coefficients in a block of H.264.
//
// Parameters:
//   - states: the contexts, from the first one.
//   - tables: the selection of the contexts.
//   - to: gets the levels. Its length is their number.
func (d *Decoder) levelsPlain(states []uint8, tables *LevelTables, to []int32) {
	node := uint8(0)
	for i := range to {
		level := int32(1)
		if symbolPlain(d, &states[tables.One[node&7]]) == 0 {
			node = tables.AfterOne[node&7]
		} else {
			level = d.largeLevel(&states[tables.Large[node&7]])
			node = tables.AfterLarge[node&7]
		}
		to[i] = d.Sign(level)
	}
}

// largeLevel reads a level that is more than one.
//
// Parameters:
//   - state: the context.
func (d *Decoder) largeLevel(state *uint8) int32 {
	level := int32(2)
	for level < 15 && symbolPlain(d, state) != 0 {
		level++
	}
	if level < 15 {
		return level
	}
	k := 0
	for d.Direct() != 0 && k < 23 {
		k++
	}
	level = 1
	for ; k > 0; k-- {
		level += level + int32(d.Direct())
	}
	return level + 14
}

// positionsPlain reads the positions of the coefficients in a block of H.264. It returns their number.
//
// Parameters:
//   - significant: the contexts for the flags that show a coefficient.
//   - last: the contexts for the flags that show the last coefficient.
//   - offsets, ends: the number of the two contexts for each position.
//   - to: the function writes the positions here.
func (d *Decoder) positionsPlain(significant, last, offsets, ends []uint8, to *[64]uint8) int {
	count := 0
	ends = ends[:len(offsets)]
	for i, offset := range offsets {
		if symbolPlain(d, &significant[offset]) != 0 {
			to[count&63] = uint8(i)
			count++
			if symbolPlain(d, &last[ends[i]]) != 0 {
				return count
			}
		}
	}
	to[count&63] = uint8(len(offsets))
	return count + 1
}

// flagsPlain reads the flags for the coefficients that are not zero, in a block of 4x4 coefficients of HEVC. It returns the number of
// the coefficients.
//
// Parameters:
//   - states: the contexts.
//   - contexts: the number of the context for each position.
//   - start: the first position. The function continues with smaller positions, but does not read position 0.
//   - count: the number of the coefficients in the list.
//   - list: the function adds the positions here.
func (d *Decoder) flagsPlain(states *[9]uint8, contexts *[16]uint8, start, count int, list *[16]uint8) int {
	for n := start; n > 0; n-- {
		list[count&15] = uint8(n)
		count += symbolPlain(d, &states[contexts[n&15]])
	}
	return count
}

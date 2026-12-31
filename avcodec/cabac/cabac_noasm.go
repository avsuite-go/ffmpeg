// Arithmetic decoding without assembly code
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

//go:build purego || !(amd64 || arm64)

package cabac

// Symbol reads one binary symbol.
//
// Parameters:
//   - state: the state of the context.
func (d *Decoder) Symbol(state *uint8) int { return symbolPlain(d, state) }

// Positions reads the positions of the coefficients in a block of H.264. It returns their number.
//
// Parameters: refer to positionsPlain.
func (d *Decoder) Positions(significant, last, offsets, ends []uint8, to *[64]uint8) int {
	return d.positionsPlain(significant, last, offsets, ends, to)
}

// Levels reads the levels of the coefficients in a block of H.264.
//
// Parameters: refer to levelsPlain.
func (d *Decoder) Levels(states []uint8, tables *LevelTables, to []int32) {
	d.levelsPlain(states, tables, to)
}

// Flags reads the flags for the coefficients that are not zero, in a block of 4x4 coefficients of HEVC. It returns the number of the
// coefficients.
//
// Parameters: refer to flagsPlain.
func (d *Decoder) Flags(states *[9]uint8, contexts *[16]uint8, start, count int, list *[16]uint8) int {
	return d.flagsPlain(states, contexts, start, count, list)
}

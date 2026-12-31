// Assembly code for arithmetic decoding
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

//go:build !purego

package cabac

import "github.com/avsuite-go/kernels/base/cpu"

// hasBMI2 tells if the processor can run the assembly code. All processors with AVX2 also have BMI2 and LZCNT.
var hasBMI2 = cpu.HasAssembly()

// stateEntries has the data for each state of a context:
//   - Bits 0 to 7 are the state after the more probable symbol.
//   - Bits 8 to 15 are the state after the less probable symbol.
//   - The bits from bit 23 have the ranges for the less probable symbol, with 8 bits for each of the four parts of the width.
//
// One load gets all of them, before the decoder knows the width and the symbol.
var stateEntries = func() (entries [128]uint64) {
	for state := range entries {
		entries[state] = uint64(nextState[128+state]) | uint64(nextState[127-state])<<8
		for part := range 4 {
			entries[state] |= uint64(lessProbableRange[128*part+state]) << (23 + 8*part)
		}
	}
	return entries
}()

// symbolAsm is [symbolPlain] in assembly. It calls symbolPlain if the processor does not support the instructions.
//
//go:noescape
func symbolAsm(d *Decoder, state *uint8) int

// refillDecoder calls [Decoder.refill] for symbolAsm at the end of the data.
//
// Parameters:
//   - d: the decoder.
func refillDecoder(d *Decoder, _ *uint8, _ int) { d.refill() }

// Symbol reads one binary symbol.
//
// Parameters:
//   - state: the state of the context.
func (d *Decoder) Symbol(state *uint8) int { return symbolAsm(d, state) }

// positionsReserve is the number of bytes that positionsBMI2 can read. A block has no more than 126 symbols, and each symbol
// uses no more than 7 bits. The function can also read the subsequent bytes before it needs them.
const positionsReserve = 126 + 4

// positionsBMI2 is [Decoder.positionsPlain] in assembly. It does not find the end of the data.
//
// Parameters:
//   - d: the decoder.
//   - significant, last: the contexts.
//   - offsets, length, ends: the numbers of the contexts, and the number of positions.
//   - to: the function writes the positions here.
//
//go:noescape
func positionsBMI2(d *Decoder, significant, last *uint8, offsets *uint8, length int, ends *uint8, to *uint8) int

// Positions reads the positions of the coefficients in a block of H.264. It returns their number.
//
// Parameters: refer to positionsPlain. Each list of contexts has a minimum of 15 elements.
func (d *Decoder) Positions(significant, last, offsets, ends []uint8, to *[64]uint8) int {
	if !hasBMI2 || d.next+positionsReserve > len(d.data) || len(offsets) == 0 {
		return d.positionsPlain(significant, last, offsets, ends, to)
	}
	_, _, ends = significant[14], last[14], ends[:len(offsets)]
	return positionsBMI2(d, &significant[0], &last[0], &offsets[0], len(offsets), &ends[0], &to[0])
}

// levelReserve is the number of bytes that levelsBMI2 can read for each level. A level has no more than 14 symbols with
// contexts, and each of them uses no more than 7 bits. Then it has no more than 48 other bits.
const levelReserve = 19

// levelsBMI2 is [Decoder.levelsPlain] in assembly. It does not find the end of the data.
//
// Parameters:
//   - d: the decoder.
//   - states: the first context.
//   - tables: refer to levelsPlain.
//   - count: the number of levels. It is not zero.
//   - to: the function writes the levels here.
//
//go:noescape
func levelsBMI2(d *Decoder, states *uint8, tables *LevelTables, count int, to *int32)

// Levels reads the levels of the coefficients in a block of H.264.
//
// Parameters: refer to levelsPlain. The list of contexts has a minimum of 10 elements.
func (d *Decoder) Levels(states []uint8, tables *LevelTables, to []int32) {
	if !hasBMI2 || len(to) == 0 || d.next+levelReserve*len(to)+8 > len(d.data) {
		d.levelsPlain(states, tables, to)
		return
	}
	_ = states[9]
	levelsBMI2(d, &states[0], tables, len(to), &to[0])
}

// flagsReserve is the number of bytes that flagsBMI2 can read.
const flagsReserve = 16 + 4

// flagsBMI2 is [Decoder.flagsPlain] in assembly. It does not find the end of the data. The start is not zero.
//
// Parameters: refer to flagsPlain.
//
//go:noescape
func flagsBMI2(d *Decoder, states *[9]uint8, contexts *[16]uint8, start, count int, list *[16]uint8) int

// Flags reads the flags for the coefficients that are not zero, in a block of 4x4 coefficients of HEVC. It returns the number of the
// coefficients.
//
// Parameters: refer to flagsPlain.
func (d *Decoder) Flags(states *[9]uint8, contexts *[16]uint8, start, count int, list *[16]uint8) int {
	if !hasBMI2 || d.next+flagsReserve > len(d.data) || start <= 0 {
		return d.flagsPlain(states, contexts, start, count, list)
	}
	return flagsBMI2(d, states, contexts, start&15, count&15, list)
}

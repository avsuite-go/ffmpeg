// H.264: assembly code for arithmetic decoding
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

package h264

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
func symbolAsm(a *arithmetic, context int) int

// refillDecoder calls [arithmetic.refill] for symbolAsm at the end of the data.
//
// Parameters:
//   - a: the decoder.
func refillDecoder(a *arithmetic, _, _ int) { a.refill() }

// symbol reads one binary symbol.
//
// Parameters:
//   - context: the context.
func (a *arithmetic) symbol(context int) int { return symbolAsm(a, context) }

// positionsReserve is the number of bytes that positionsBMI2 can read. A block has no more than 126 symbols, and each symbol
// uses no more than 7 bits. The function can also read the subsequent bytes before it needs them.
const positionsReserve = 126 + 4

// positionsBMI2 is [arithmetic.positionsPlain] in assembly. It does not find the end of the data.
//
// Parameters:
//   - a: the decoder.
//   - significant, last: the first contexts.
//   - offsets, length, ends: the offsets of the contexts and their number.
//   - to: the function writes the positions here.
//
//go:noescape
func positionsBMI2(a *arithmetic, significant, last *uint8, offsets *uint8, length int, ends *uint8, to *uint8) int

// positions is [arithmetic.positionsPlain] in assembly, if the processor supports it.
//
// Parameters: refer to positionsPlain.
func (a *arithmetic) positions(significant, last int, offsets, ends []uint8, to *[64]uint8) int {
	if !hasBMI2 || a.next+positionsReserve > len(a.data) || len(offsets) == 0 {
		return a.positionsPlain(significant, last, offsets, ends, to)
	}
	ends = ends[:len(offsets)]
	return positionsBMI2(a, &a.states[significant], &a.states[last], &offsets[0], len(offsets), &ends[0], &to[0])
}

// levelReserve is the number of bytes that levelsBMI2 can read for each level. A level has no more than 14 symbols with
// contexts, and each of them uses no more than 7 bits. Then it has no more than 48 other bits.
const levelReserve = 19

// levelsBMI2 is [arithmetic.levelsPlain] in assembly. It does not find the end of the data.
//
// Parameters:
//   - a: the decoder.
//   - contexts: the first context.
//   - tables: refer to levelsPlain.
//   - count: the number of levels. It is not zero.
//   - to: the function writes the levels here.
//
//go:noescape
func levelsBMI2(a *arithmetic, contexts *uint8, tables *levelTables, count int, to *int32)

// levels is [arithmetic.levelsPlain] in assembly, if the processor supports it.
//
// Parameters: refer to levelsPlain.
func (a *arithmetic) levels(context int, tables *levelTables, to []int32) {
	if !hasBMI2 || len(to) == 0 || a.next+levelReserve*len(to)+8 > len(a.data) {
		a.levelsPlain(context, tables, to)
		return
	}
	levelsBMI2(a, &a.states[context], tables, len(to), &to[0])
}

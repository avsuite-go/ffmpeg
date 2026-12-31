// Arithmetic decoding (CABAC) for H.264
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

// Ported to Go from libavcodec/h264_cabac.c and cabac_functions.h in FFmpeg 9.1.

package h264

import "github.com/avsuite-go/ffmpeg/avcodec/cabac"

// arithmetic is the binary arithmetic decoder with the contexts of H.264.
type arithmetic struct {
	cabac.Decoder
	states [1024]uint8
}

// setStates calculates the start of each context.
//
// Parameters:
//   - table: the numbers for the type of the slice.
//   - qp: the quantizer from 0 to 51.
func (a *arithmetic) setStates(table *[1024][2]int8, qp int) {
	for i, numbers := range table {
		a.states[i] = cabac.InitialState(int(numbers[0]), int(numbers[1]), qp)
	}
}

// symbol reads one binary symbol.
//
// Parameters:
//   - context: the context.
func (a *arithmetic) symbol(context int) int { return a.Symbol(&a.states[context&1023]) }

// flag reads one binary symbol as a flag.
//
// Parameters:
//   - context: the context.
func (a *arithmetic) flag(context int) bool { return a.symbol(context) != 0 }

// arithmeticSymbols reads the elements of macroblocks with arithmetic decoding. It implements [symbols].
type arithmeticSymbols struct {
	arithmetic
	*slice
	list [64]int32 // The levels of the current block.
}

// owned tells if a macroblock is in the current slice.
//
// Parameters:
//   - mb: the position of the macroblock.
func (s *slice) owned(mb int) bool { return s.owner[mb] == s.number }

// skipped implements [symbols].
func (a *arithmeticSymbols) skipped() (bool, error) {
	if a.adaptive && a.y&1 == 1 && a.previousSkipped {
		return a.nextSkipped, nil
	}
	if !a.skipFlag(a.y) {
		return false, nil
	}
	if a.adaptive && a.y&1 == 0 {
		// The macroblock needs to know if it is from a field. The stream has this information in the subsequent macroblock.
		a.motion.types[a.mb] = typeSkip
		a.nextSkipped = a.skipFlag(a.y + 1)
		if !a.nextSkipped {
			a.field = a.fieldFlag()
		}
	}
	return true, nil
}

// skipFlag reads the flag for a macroblock without data.
//
// Parameters:
//   - y: the row of the macroblock.
func (a *arithmeticSymbols) skipFlag(y int) bool {
	types := a.motion.types
	left, top := a.mb-1, a.mb-a.stride
	if a.adaptive {
		mb := a.at(a.x, y&^1)
		left = mb - 1
		if y&1 == 1 && a.owned(left) && a.field == types[left].has(typeField) {
			left += a.stride
		}
		if a.field {
			top = mb - a.stride
			if y&1 == 0 && a.owned(top) && types[top].has(typeField) {
				top -= a.stride
			}
		} else {
			top = a.at(a.x, y-1)
		}
	} else if a.field {
		top -= a.stride
	}
	context := 11
	if a.owned(left) && !types[left].has(typeSkip) {
		context++
	}
	if a.owned(top) && !types[top].has(typeSkip) {
		context++
	}
	if a.slice.kind == bidirectionalSlice {
		context += 13
	}
	return a.flag(context)
}

// fieldFlag implements [symbols].
func (a *arithmeticSymbols) fieldFlag() bool {
	context := 70
	if a.field && a.x > 0 {
		context++
	}
	if above := a.mb - 2*a.stride; a.owned(above) && a.motion.types[above].has(typeField) {
		context++
	}
	return a.flag(context)
}

// kind implements [symbols].
func (a *arithmeticSymbols) kind() (interKind, int, error) {
	switch a.slice.kind {
	case intraSlice:
		context := 3
		for _, t := range [2]blockType{a.leftType[0], a.topType} {
			if t.has(typeIntra16x16 | typeRaw) {
				context++
			}
		}
		if !a.flag(context) {
			return interKind{}, 0, nil
		}
		return interKind{}, a.wholeKind(5, 1), nil
	case forwardSlice:
		if a.flag(14) {
			return interKind{}, a.intraKind(17), nil
		}
		if a.flag(15) {
			return forwardKinds[2-a.symbol(17)], -1, nil
		}
		return forwardKinds[3*a.symbol(16)], -1, nil
	}

	context := 27
	for _, t := range [2]blockType{a.leftType[0], a.topType} {
		if t != 0 && !t.has(typeDirect) {
			context++
		}
	}
	if !a.flag(context) {
		return bidirectionalKinds[0], -1, nil
	}
	if !a.flag(27 + 3) {
		return bidirectionalKinds[1+a.symbol(27+5)], -1, nil
	}
	number := a.symbol(27 + 4)
	for range 3 {
		number = number<<1 | a.symbol(27+5)
	}
	switch {
	case number < 8:
		number += 3
	case number == 13:
		return interKind{}, a.intraKind(32), nil
	case number == 14:
		number = 11
	case number == 15:
		number = 22
	default:
		number = number<<1 + a.symbol(27+5) - 4
	}
	return bidirectionalKinds[number], -1, nil
}

// intraKind reads the number of a type without motion in a slice with motion.
//
// Parameters:
//   - context: the first context.
func (a *arithmeticSymbols) intraKind(context int) int {
	if !a.flag(context) {
		return 0
	}
	return a.wholeKind(context, 0)
}

// wholeKind reads the number of a type for a block of 16x16 samples or for samples without compression.
//
// Parameters:
//   - context: the first context.
//   - step: one if some of the elements have separate contexts.
func (a *arithmeticSymbols) wholeKind(context, step int) int {
	if a.End() {
		return 25
	}
	number := 1 + 12*a.symbol(context+1)
	if a.flag(context + 2) {
		number += 4 + 4*a.symbol(context+2+step)
	}
	number += 2 * a.symbol(context+3+step)
	return number + a.symbol(context+3+2*step)
}

// rawSamples implements [symbols].
func (a *arithmeticSymbols) rawSamples(size int) ([]byte, error) {
	samples, ok := a.Skip(size)
	if !ok {
		return nil, invalid("size of samples without compression, or the data after them")
	}
	return samples, nil
}

// largeTransform implements [symbols].
func (a *arithmeticSymbols) largeTransform() bool { return a.flag(399 + a.largeNeighbors) }

// mode implements [symbols].
func (a *arithmeticSymbols) mode(predicted int8) int8 {
	if a.flag(68) {
		return predicted
	}
	mode := int8(a.symbol(69))
	mode += int8(2 * a.symbol(69))
	mode += int8(4 * a.symbol(69))
	if mode >= predicted {
		mode++
	}
	return mode
}

// chromaMode implements [symbols].
func (a *arithmeticSymbols) chromaMode() int {
	context := 64
	if a.leftType[0] != 0 && a.chromaModes[a.leftAt[0]] != 0 {
		context++
	}
	if a.topType != 0 && a.chromaModes[a.topAt] != 0 {
		context++
	}
	switch {
	case !a.flag(context):
		return 0
	case !a.flag(64 + 3):
		return 1
	}
	return 2 + a.symbol(64+3)
}

// quarterKind implements [symbols].
func (a *arithmeticSymbols) quarterKind() (interKind, error) {
	if a.slice.kind == forwardSlice {
		switch {
		case a.flag(21):
			return forwardQuarters[0], nil
		case !a.flag(22):
			return forwardQuarters[1], nil
		}
		return forwardQuarters[3-a.symbol(23)], nil
	}
	if !a.flag(36) {
		return bidirectionalQuarters[0], nil
	}
	if !a.flag(37) {
		return bidirectionalQuarters[1+a.symbol(39)], nil
	}
	number := 3
	if a.flag(38) {
		if a.flag(39) {
			return bidirectionalQuarters[11+a.symbol(39)], nil
		}
		number += 4
	}
	number += 2 * a.symbol(39)
	return bidirectionalQuarters[number+a.symbol(39)], nil
}

// reference implements [symbols].
func (a *arithmeticSymbols) reference(list, at, _ int) int {
	const direct = uint8(typeDirect >> 1)
	context := 0
	for i, neighbor := range [2]int{at - 1, at - cacheWidth} {
		if a.cache.references[list][neighbor] > 0 && (a.slice.kind != bidirectionalSlice || a.cache.directs[neighbor]&direct == 0) {
			context += 1 + i
		}
	}
	reference := 0
	for a.flag(54 + context) {
		reference++
		context = context>>2 + 4
		if reference >= 32 {
			return -1
		}
	}
	return reference
}

// difference implements [symbols].
func (a *arithmeticSymbols) difference(list, at int) (x, y int32, size difference, err error) {
	left, top := a.cache.differences[list][at-1], a.cache.differences[list][at-cacheWidth]
	x, sizeX, okX := a.component(40, int(left[0])+int(top[0]))
	y, sizeY, okY := a.component(47, int(left[1])+int(top[1]))
	if !okX || !okY {
		return 0, 0, size, invalid("motion vector")
	}
	return x, y, difference{sizeX, sizeY}, nil
}

// component reads one component of a difference between vectors. It returns the difference, its size for the contexts of
// the subsequent blocks, and if the data is correct.
//
// Parameters:
//   - context: the first context.
//   - near: the sum of the sizes in the neighbors.
func (a *arithmeticSymbols) component(context, near int) (int32, uint8, bool) {
	start := context
	if near > 2 {
		start++
	}
	if near > 32 {
		start++
	}
	if !a.flag(start) {
		return 0, 0, true
	}
	v := int32(1)
	context += 3
	for v < 9 && a.flag(context) {
		if v < 4 {
			context++
		}
		v++
	}
	if v >= 9 {
		k := 3
		for a.Direct() != 0 {
			v += 1 << k
			k++
			if k > 24 {
				return 0, 0, false
			}
		}
		for k > 0 {
			k--
			v += int32(a.Direct()) << k
		}
	}
	return a.Sign(v), uint8(min(v, 70)), true
}

// codedBlocks implements [symbols].
func (a *arithmeticSymbols) codedBlocks(blockType) (int, error) {
	// absent returns one if a part has no coefficients.
	absent := func(coded, part int) int { return 1 - coded>>part&1 }
	left, top := a.leftCoded, a.topCoded
	coded := a.symbol(73 + absent(left, 1) + 2*absent(top, 2))
	coded |= a.symbol(73+absent(coded, 0)+2*absent(top, 3)) << 1
	coded |= a.symbol(73+absent(left, 3)+2*absent(coded, 0)) << 2
	coded |= a.symbol(73+absent(coded, 2)+2*absent(coded, 1)) << 3
	if !a.hasSmallChroma() {
		return coded, nil
	}
	left, top = left>>4&3, top>>4&3
	if a.flag(77 + boolInt(left > 0) + 2*boolInt(top > 0)) {
		coded |= (1 + a.symbol(77+4+boolInt(left == 2)+2*boolInt(top == 2))) << 4
	}
	return coded, nil
}

// changeQP implements [symbols].
func (a *arithmeticSymbols) changeQP(blockType) error {
	if !a.flag(60 + boolInt(a.lastChange != 0)) {
		a.lastChange = 0
		return nil
	}
	v, context := 1, 60+2
	for a.flag(context) {
		context = 60 + 3
		v++
		if v > 2*a.quantizers.most {
			return invalid("change of the quantizer")
		}
	}
	change := (v + 1) >> 1
	if v&1 == 0 {
		change = -change
	}
	a.lastChange = change
	if !a.setQP(change) {
		return invalid("quantizer")
	}
	return nil
}

// coefficientContexts has the first contexts for one use of the coefficients.
type coefficientContexts struct {
	coded       int    // For the flag that shows that the block is not empty.
	significant [2]int // For the positions of the coefficients in frames and in fields.
	last        [2]int
	level       int
}

// coefficientTable has the contexts for each plane and each use. The planes of chroma have separate contexts only if they
// have the size of the luma plane.
var coefficientTable = [3][6]coefficientContexts{
	{
		{85, [2]int{105, 277}, [2]int{166, 338}, 227},
		{89, [2]int{120, 292}, [2]int{181, 353}, 237},
		{93, [2]int{134, 306}, [2]int{195, 367}, 247},
		{1012, [2]int{402, 436}, [2]int{417, 451}, 426},
		{},
		{},
	},
	{
		{460, [2]int{484, 776}, [2]int{572, 864}, 952},
		{464, [2]int{499, 791}, [2]int{587, 879}, 962},
		{468, [2]int{513, 805}, [2]int{601, 893}, 972},
		{1016, [2]int{660, 675}, [2]int{690, 699}, 708},
		{97, [2]int{149, 321}, [2]int{210, 382}, 257},
		{101, [2]int{152, 324}, [2]int{213, 385}, 266},
	},
	{
		{472, [2]int{528, 820}, [2]int{616, 908}, 982},
		{476, [2]int{543, 835}, [2]int{631, 923}, 992},
		{480, [2]int{557, 849}, [2]int{645, 937}, 1002},
		{1020, [2]int{718, 733}, [2]int{748, 757}, 766},
		{97, [2]int{149, 321}, [2]int{210, 382}, 257},
		{101, [2]int{152, 324}, [2]int{213, 385}, 266},
	},
}

// significantOffsets selects the context for each position in a block of 64 coefficients, in frames and in fields.
var significantOffsets = [2][63]uint8{
	{
		0, 1, 2, 3, 4, 5, 5, 4, 4, 3, 3, 4, 4, 4, 5, 5,
		4, 4, 4, 4, 3, 3, 6, 7, 7, 7, 8, 9, 10, 9, 8, 7,
		7, 6, 11, 12, 13, 11, 6, 7, 8, 9, 14, 10, 9, 8, 6, 11,
		12, 13, 11, 6, 9, 14, 10, 9, 11, 12, 13, 11, 14, 10, 12,
	},
	{
		0, 1, 1, 2, 2, 3, 3, 4, 5, 6, 7, 7, 7, 8, 4, 5,
		6, 9, 10, 10, 8, 11, 12, 11, 9, 9, 10, 10, 8, 11, 12, 11,
		9, 9, 10, 10, 8, 11, 12, 11, 9, 9, 10, 10, 8, 13, 13, 9,
		9, 10, 10, 8, 13, 13, 9, 9, 10, 10, 14, 14, 14, 14, 14,
	},
}

// tallOffsets selects the context for the first coefficients of a chroma plane in 4:2:2.
var tallOffsets = [7]uint8{0, 0, 1, 1, 2, 2, 2}

// plainOffsets selects a separate context for each position.
var plainOffsets = [15]uint8{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}

// levelContexts has the tables for most blocks, and for the first coefficients of a chroma plane in 4:2:2.
var levelContexts = func() (tables [2]cabac.LevelTables) {
	tables[0] = cabac.LevelTables{
		One:        [8]uint8{1, 2, 3, 4, 0, 0, 0, 0},
		Large:      [8]uint8{5, 5, 5, 5, 6, 7, 8, 9},
		AfterOne:   [8]uint8{1, 2, 3, 3, 4, 5, 6, 7},
		AfterLarge: [8]uint8{4, 4, 4, 4, 5, 6, 7, 7},
	}
	tables[1] = tables[0]
	tables[1].Large[7] = 8
	return tables
}()

// isCoded reads the flag that shows that a block contains coefficients.
//
// Parameters:
//   - kind: the use of the block.
//   - plane: the plane.
//   - index: the number of the block.
//   - context: the first context.
func (a *arithmeticSymbols) isCoded(kind coefficientKind, plane, index, context int) bool {
	if kind == lumaLarge && a.sps.ChromaFormat != 3 {
		return true
	}
	var left, top bool
	switch kind {
	case lumaFirsts:
		left, top = a.leftCoded>>(8+plane)&1 != 0, a.topCoded>>(8+plane)&1 != 0
	case chromaFirsts:
		left, top = a.leftCoded>>(5+plane)&1 != 0, a.topCoded>>(5+plane)&1 != 0
	default:
		at := int(cacheIndex[index])
		left, top = a.cache.counts[at-1] != 0, a.cache.counts[at-cacheWidth] != 0
	}
	return a.flag(context + boolInt(left) + 2*boolInt(top))
}

// coefficients implements [symbols].
func (a *arithmeticSymbols) coefficients(kind coefficientKind, plane, index int, block []int32, scan []uint8, scales []int32) error {
	contexts := &coefficientTable[plane][kind]
	at := int(cacheIndex[index])
	if !a.isCoded(kind, plane, index, contexts.coded) {
		if kind == lumaLarge {
			fillCache(a.cache.counts[at:], 2, 2, 0)
		} else {
			a.cache.counts[at] = 0
		}
		return nil
	}

	// Read the positions of the coefficients.
	field := boolInt(a.field)
	significant, last := contexts.significant[field], contexts.last[field]
	var offsets, ends []uint8
	large := 0
	switch len(scan) {
	case 64:
		offsets, ends = significantOffsets[field][:], lastOffsets[:]
	case 8:
		offsets, ends, large = tallOffsets[:], tallOffsets[:], 1
	default:
		offsets = plainOffsets[:len(scan)-1]
		ends = offsets
	}
	var positions [64]uint8
	count := a.Positions(a.states[significant:], a.states[last:], offsets, ends, &positions)

	switch kind {
	case lumaLarge:
		fillCache(a.cache.counts[at:], 2, 2, uint8(count))
	case lumaFirsts:
		a.coded[a.mb] |= 0x100 << plane
		a.cache.counts[at] = uint8(count)
	case chromaFirsts:
		a.coded[a.mb] |= 0x20 << plane
		a.cache.counts[at] = uint8(count)
	default:
		a.cache.counts[at] = uint8(count)
	}

	// The levels are in the opposite order.
	list := a.list[:min(count, len(a.list))]
	a.Levels(a.states[contexts.level:], &levelContexts[large], list)
	for i, level := range list {
		to := scan[positions[(count-1-i)&63]&63]
		if scales != nil {
			level = (level*scales[to] + 32) >> 6
		}
		block[to] = level << (a.emptyBits & 31) >> (a.emptyBits & 31)
	}
	return nil
}

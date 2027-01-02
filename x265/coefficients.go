// The symbols of the coefficients in the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder/entropy.cpp, common/quant.h and common/dct.cpp in x265 4.2, commit e444744c.

package x265

import "math/bits"

// flagContexts has the context for the flag of each coefficient in a group. The first index tells which adjacent groups have
// coefficients: bit 0 for the group at the right, and bit 1 for the group below. The last row is for transforms of 4x4.
var flagContexts = [5][coefficientGroup]uint8{
	{2, 1, 1, 0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0},
	{2, 2, 2, 2, 1, 1, 1, 1, 0, 0, 0, 0, 0, 0, 0, 0},
	{2, 1, 0, 0, 2, 1, 0, 0, 2, 1, 0, 0, 2, 1, 0, 0},
	{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2},
	{0, 1, 4, 5, 2, 3, 4, 5, 6, 6, 8, 8, 7, 7, 8, 8},
}

// adjacentGroups returns which adjacent groups have coefficients: bit 0 for the group at the right, and bit 1 for the group below.
//
// Parameters:
//   - flags: One bit for each group that has coefficients.
//   - group: The position of the group.
//   - log2Side: The logarithm of the number of groups in a row.
func adjacentGroups(flags uint64, group, log2Side int) int {
	side := 1 << log2Side
	next := int(flags >> group >> 1)
	pattern := 0
	if group&(side-1) != side-1 {
		pattern = next & 1
	}
	if group>>log2Side != side-1 {
		pattern |= next >> (side - 1) & 1 << 1
	}
	return pattern
}

// levelMap describes which coefficients of a transform are not zero.
type levelMap struct {
	last   int               // The position of the last coefficient in the order of the stream.
	signs  [maxGroups]uint16 // One bit for each coefficient that is not zero.
	flags  [maxGroups]uint16 // One bit for each coefficient. Bit 0 is for the last coefficient of the group.
	counts [maxGroups]uint8  // The number of coefficients that are not zero.
}

// find reads the coefficients.
//
// Parameters:
//   - order: The order of the coefficients.
//   - levels: The coefficients.
//   - count: The number of coefficients that are not zero. It must be more than zero.
func (m *levelMap) find(order *coefficientOrder, levels []int16, count int) {
	*m = levelMap{}
	if !findLevels(m, order, levels, count) {
		m.findPlain(order.scan, levels, count)
	}
}

// findPlain is find for all processors. The map must be empty.
//
// Parameters:
//   - scan: The order of the coefficients.
//   - levels, count: Refer to find.
func (m *levelMap) findPlain(scan []uint16, levels []int16, count int) {
	for at := 0; ; at += coefficientGroup {
		group, order := at>>log2CoefficientGroup, scan[at:][:coefficientGroup]
		var signs, flags uint16
		n := uint16(0)
		// The code has no branches for the values, because a processor cannot predict them.
		for _, position := range order {
			v := uint16(levels[position])
			set := (v | -v) >> 15
			flags = flags<<1 | set
			signs |= v >> 15 << (n & 15)
			n += set
		}
		if count -= int(n); count == 0 {
			after := bits.TrailingZeros16(flags)
			m.last, flags = at+coefficientGroup-1-after, flags>>after
		}
		m.signs[group], m.flags[group], m.counts[group] = signs, flags, uint8(n)
		if count == 0 {
			return
		}
	}
}

// codeCoefficients writes the coefficients of a transform.
//
// Parameters:
//   - c: The coding unit.
//   - levels: The coefficients.
//   - part: The position of the transform.
//   - log2Size: The logarithm of the size of the transform.
//   - plane: The number of the plane.
func (e *entropyCoder) codeCoefficients(c *cuData, levels []int16, part, log2Size, plane int) {
	luma, bypass, pps := plane == 0, c.bypass[part] != 0, c.slice.pps
	levels = levels[:1<<(2*log2Size)]
	count := countNonZero(levels)
	if log2Size == 2 && !bypass && pps.transformSkip {
		e.code(uint32(c.transformSkip[plane][part]), contextTransformSkip+toInt(!luma))
	}
	order := c.orderOf(part, log2Size, luma)
	var m levelMap
	m.find(&order, levels, count)
	last := int(order.scan[m.last])
	lastGroup := m.last >> log2CoefficientGroup
	var groups uint64
	for i := range lastGroup {
		if m.counts[i] != 0 {
			groups |= 1 << order.groups[i]
		}
	}
	e.codeLastPosition(last, log2Size, luma, order.kind == scanVertical)

	groupContext, flagContext, flagOffset := contextGroups, contextFlags, 3
	oneContext, twoContext := contextOne, contextTwo
	if !luma {
		groupContext, flagContext, flagOffset = contextGroups+groupContexts, contextFlags+flagContextsLuma, 0
		oneContext, twoContext = contextOne+oneContextsLuma, contextTwo+twoContextsLuma
	}
	scan4 := scanOrders[order.kind][0]
	log2Side := log2Size - 2
	c1 := 1
	var sizes [coefficientGroup]uint16 // The coefficients that are not zero, without the signs.
	sizes[0] = uint16(abs(levels[last]))
	found, start := 1, m.last&(coefficientGroup-1)-1
	flags := uint32(m.flags[lastGroup]) >> 1
	for i := lastGroup; i >= 0; i-- {
		group := int(order.groups[i])
		adjacent := adjacentGroups(groups, group, log2Side)
		if i == lastGroup || i == 0 {
			groups |= 1 << group
		} else {
			e.codeFlag(groups>>group&1 != 0, groupContext+toInt(adjacent != 0))
		}
		if start >= 0 && groups>>group&1 != 0 {
			// Write a flag for each coefficient of the group.
			first := int(order.scan[i<<log2CoefficientGroup])
			pattern, offset := adjacent, order.firstFlag
			if i > 0 {
				offset += flagOffset
			}
			if log2Size == 2 {
				pattern = 4
			}
			table, contexts := &flagContexts[pattern], (*[flagContextsLuma]uint8)(e.contexts[flagContext:])
			fraction := e.fraction
			for at := start; at >= 0; at-- {
				position := int(scan4[at]) & 15
				flag := flags & 1
				flags >>= 1
				if at != 0 || i == 0 || found != 0 {
					context := int(table[position]) + offset
					if at|i == 0 {
						context = 0
					}
					state := &contexts[context]
					if e.out == nil {
						old := *state & 127
						fraction += uint64(entropyBits[uint32(old)^flag])
						*state = nextStates[old][flag]
					} else {
						e.writeCode(flag, state)
					}
				}
				if flag != 0 {
					sizes[found&15] = uint16(abs(levels[first+position>>2<<log2Size+position&3]))
					found++
				}
			}
			e.fraction = fraction
		}
		if n := int(m.counts[i]); n > 0 {
			set := toInt(c1 == 0)
			if i > 0 && luma {
				set += 2
			}
			hide := 0
			if f := uint32(m.flags[i]); pps.signHiding && !bypass && bits.Len32(f)-1-bits.TrailingZeros32(f) >= signHidingDistance {
				hide = 1
			}
			c1 = e.codeSizes(sizes[:n], uint32(m.signs[i])>>hide, n-hide, oneContext+4*set, twoContext+set)
		}
		found, start = 0, coefficientGroup-1
		if i > 0 {
			flags = uint32(m.flags[i-1])
		}
	}
}

// codeSizes writes the coefficients of a group that are not zero.
//
// Parameters:
//   - sizes: The coefficients without the signs.
//   - signs, signCount: The signs that the stream must have, and their number.
//   - one, two: The first contexts for the flags of the coefficients larger than 1 and larger than 2.
//
// The function returns 0 if a coefficient with a flag is larger than 1.
func (e *entropyCoder) codeSizes(sizes []uint16, signs uint32, signCount, one, two int) int {
	c1, larger := 1, -1 // The position of the first coefficient larger than 1.
	for i, v := range sizes[:min(len(sizes), oneFlagLimit)] {
		flag := uint32(toInt(v > 1))
		e.code(flag, one+c1)
		switch {
		case flag != 0:
			c1 = 0
			if larger < 0 {
				larger = i
			}
		case c1 != 0:
			c1 = min(c1+1, 3)
		}
	}
	if larger >= 0 {
		e.codeFlag(sizes[larger] > 2, two)
	}
	e.codeEqual(signs, signCount)
	first := larger
	if first < 0 {
		first = oneFlagLimit
	}
	rice, base := 0, 3
	for i := first; i < len(sizes); i++ {
		if i >= oneFlagLimit {
			base = 1
		}
		if v := int(sizes[i]); v >= base {
			e.codeRemainder(uint32(v-base), rice)
			if v > riceLimit<<rice && rice < 4 {
				rice++
			}
		}
		base = 2
	}
	return c1
}

// codeRemainder writes the part of a coefficient that the flags do not give.
//
// Parameters:
//   - v: The remainder.
//   - rice: The number of bits that always have the lowest part.
func (e *entropyCoder) codeRemainder(v uint32, rice int) {
	prefix := int(v >> rice)
	if e.out == nil {
		if prefix < riceLimit {
			e.fraction += uint64(prefix+1+rice) << costScaleBits
		} else {
			length := bitLength(uint32(prefix - riceLimit + 1))
			e.fraction += uint64(riceLimit+1+rice+2*length) << costScaleBits
		}
		return
	}
	rest := v & (1<<rice - 1)
	if prefix < riceLimit {
		e.codeEqual((1<<(prefix+1)-2)<<rice+rest, prefix+1+rice)
		return
	}
	code := uint32(prefix - riceLimit)
	length := bitLength(code + 1)
	code -= 1<<length - 1
	e.codeEqual(1<<(riceLimit+length+1)-2, riceLimit+length+1)
	e.codeEqual(code<<rice+rest, length+rice)
}

// codeLastPosition writes the position of the last coefficient.
//
// Parameters:
//   - last: The position in the order of the rows.
//   - log2Size: The logarithm of the size of the transform.
//   - luma: True for the plane of the brightness.
//   - swap: True to exchange the row and the column.
func (e *entropyCoder) codeLastPosition(last, log2Size int, luma, swap bool) {
	x, y := last&(1<<log2Size-1), last>>log2Size
	if swap {
		x, y = y, x
	}
	context, shift := contextLast+lastContextsLuma, log2Size-2
	if luma {
		context, shift = contextLast+3*(log2Size-2)+toInt(log2Size == 5), toInt(log2Size > 2)
	}
	var suffix uint32
	length := 0
	for _, v := range [2]int{x, y} {
		prefix, n := int(lastCoefficients[v]&15), int(lastCoefficients[v]>>4)
		for i := range prefix {
			e.code(1, context+i>>shift)
		}
		if prefix < log2Size*2-1 {
			e.code(0, context+prefix>>shift)
		}
		suffix = suffix<<n | uint32(v&(1<<n-1))
		length += n
		context += lastContexts
	}
	e.codeEqual(suffix, length)
}

// coefficientCosts has the cost of the symbols of a transform in 1/32768 bits. The quantizer uses it.
type coefficientCosts struct {
	groups  [groupContexts][2]int
	flags   [2][42]int
	last    [2][10]int
	one     [oneContextsLuma][2]int
	two     [twoContextsLuma][2]int
	cbf     [cbfContexts][2]int
	rootCBF [2]int
}

// pair returns the cost of the two values of a symbol.
//
// Parameters:
//   - context: The number of the context.
func (e *entropyCoder) pair(context int) [2]int {
	return [2]int{e.bitCost(0, context), e.bitCost(1, context)}
}

// estimateCosts calculates the costs of the symbols from the current contexts.
//
// Parameters:
//   - log2Size: The logarithm of the size of the transform.
//   - luma: True for the plane of the brightness.
func (e *entropyCoder) estimateCosts(log2Size int, luma bool) {
	k := &e.costs
	for i := range k.cbf {
		k.cbf[i] = e.pair(contextCBF + i)
	}
	k.rootCBF = e.pair(contextRootCBF)
	groups, flags, one, two := contextGroups, contextFlags, contextOne, contextTwo
	ones, twos := oneContextsLuma, twoContextsLuma
	if !luma {
		groups, flags = groups+groupContexts, flags+flagContextsLuma
		one, two, ones, twos = one+oneContextsLuma, two+twoContextsLuma, oneContextsChroma, twoContextsChroma
	}
	for i := range k.groups {
		k.groups[i] = e.pair(groups + i)
	}
	first, count := 1, 8
	switch {
	case log2Size >= 4 && luma:
		first, count = 21, 6
	case log2Size >= 4:
		first, count = 12, 3
	case log2Size == 3 && luma:
		first, count = 9, 12
	case log2Size == 3:
		first, count = 9, 3
	}
	k.flags[0][0], k.flags[1][0] = e.bitCost(0, flags), e.bitCost(1, flags)
	for i := first; i < first+count; i++ {
		k.flags[0][i], k.flags[1][i] = e.bitCost(0, flags+i), e.bitCost(1, flags+i)
	}
	for i := range ones {
		k.one[i] = e.pair(one + i)
	}
	for i := range twos {
		k.two[i] = e.pair(two + i)
	}
	// These are the costs of the prefix for the position of the last coefficient.
	context, shift := contextLast+lastContextsLuma, log2Size-2
	if luma {
		context, shift = contextLast+3*(log2Size-2)+toInt(log2Size == 5), toInt(log2Size > 2)
	}
	limit := log2Size*2 - 1
	for i := range k.last {
		sum := 0
		for n := range limit {
			at := context + i*lastContexts + n>>shift
			k.last[i][n] = sum + e.bitCost(0, at)
			sum += e.bitCost(1, at)
		}
		k.last[i][limit] = sum
	}
}

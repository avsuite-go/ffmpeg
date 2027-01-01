// The quantizer with the smallest cost in the x265 encoder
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

// Ported to Go from common/quant.cpp and common/dct.cpp in x265 4.2, commit e444744c.

package x265

import (
	"math"
	"math/bits"
)

// costScale has the values that change a distortion and a number of bits to a cost.
type costScale struct {
	lambda2   int64
	scaleBits uint // The bits for the fraction of a distortion.
	psyScale  int64
	psyShift  uint
	round     int // The value to add before the shift, for the inverse of the quantizer.
	shift     uint
}

// bits returns the cost of symbols.
//
// Parameters:
//   - n: The cost of the symbols in 1/32768 bits.
func (s *costScale) bits(n int) int64 { return (s.lambda2 * int64(n)) >> 8 }

// total returns the cost of a distortion and symbols.
//
// Parameters:
//   - d: The difference between the two coefficients.
//   - n: The cost of the symbols in 1/32768 bits.
func (s *costScale) total(d, n int) int64 { return int64(d)*int64(d)<<s.scaleBits + s.bits(n) }

// psycho returns the value of the energy in a decoded coefficient.
//
// Parameters:
//   - v: The coefficient.
func (s *costScale) psycho(v int) int64 { return (s.psyScale * int64(v)) >> s.psyShift }

// levelRate has the contexts that give the cost of a coefficient.
type levelRate struct {
	one, two *[2]int
	base     int // The smallest coefficient that has a remainder.
	rice     int
	common   int // The cost of the flags for a coefficient with a remainder.
}

// cost returns the cost of a coefficient in 1/32768 bits, without the sign.
//
// Parameters:
//   - level: The coefficient, which is not 0.
func (r *levelRate) cost(level int) int {
	rest := level - r.base
	if rest < 0 {
		if level == 2 {
			return r.one[1] + r.two[0]
		}
		return r.one[0]
	}
	length := 0
	prefix := rest >> r.rice
	if prefix >= riceLimit {
		length = bitLength(uint32(prefix - riceLimit + 1))
		prefix = riceLimit + 2*length
	}
	return (prefix+1+r.rice)<<costScaleBits + r.common
}

// approximate returns an approximate cost of a coefficient for the selection of a hidden sign.
//
// Parameters:
//   - level: The coefficient, or 0.
//   - exact: True to include the flags and the largest coefficients.
func (r *levelRate) approximate(level int, exact bool) int {
	rest, rate := level-r.base, 0
	switch {
	case level == 0:
		return 0
	case rest < 0 && level == 2:
		return r.one[1] + r.two[0]
	case rest < 0:
		return r.one[0]
	}
	if limit := int(riceRanges[r.rice]); exact {
		if rest > limit {
			rate = (bitLength(uint32(rest-limit))*2 + 1) << costScaleBits
			rest = limit + 1
		}
		rate += r.common
	}
	return rate + min(rest>>r.rice+1+r.rice, 8)<<costScaleBits
}

// optimize selects the coefficients that have the smallest sum of the distortion and the cost of the bits. It returns the
// number of coefficients that are not zero.
//
// Parameters:
//   - c: The coding unit.
//   - levels: The output.
//   - log2Size: The logarithm of the size of the transform.
//   - plane: The number of the plane.
//   - part: The position of the transform in the coding unit.
//   - psy: True to prefer coefficients that keep the energy of the source.
func (q *quantizer[P]) optimize(c *cuData, levels []int16, log2Size, plane, part int, psy bool) int {
	size, luma, step := 1<<log2Size, plane == 0, &q.steps[plane]
	transformShift, list := q.transformShift(log2Size), listOf(c.isIntra(part), plane)
	residual := q.residual[:size*size]
	shiftBits := uint(quantShift + step.per + transformShift)
	count := levelKernels.Best.quantizeSizes(levels, residual, q.lists.quant[log2Size-2][list][step.rem], shiftBits, 1<<(shiftBits-1))
	if count == 0 {
		return 0
	}
	shift := inverseQuantShift - quantShift - transformShift + 4*toInt(q.lists.enabled)
	scale := costScale{
		lambda2: step.lambda2, scaleBits: uint(costScaleBits - 2*transformShift),
		psyScale: q.psyScale * step.lambda, psyShift: uint(max(0, 2*transformShift+1)), shift: uint(shift),
	}
	if shift > step.per {
		scale.round = 1 << (shift - step.per - 1)
	}
	factors := q.lists.inverse[log2Size-2][list][step.rem]
	order, costs, m := c.orderOf(part, log2Size, luma), &q.coder.costs, &q.levels
	m.find(order.scan, levels, count)
	lastGroup := m.last >> log2CoefficientGroup
	scan4, log2Side := scanOrders[order.kind][0], log2Size-2

	// The first sum is the cost if the stream has no coefficients. The second sum is the cost of the selected coefficients.
	var uncodedCost, codedCost int64
	for group := lastGroup + 1; group < 1<<(2*log2Side); group++ {
		n := q.skipGroup(int(order.scan[group<<log2CoefficientGroup]), size, psy, &scale)
		uncodedCost += n
		codedCost += n
	}
	var groups uint64
	var groupCost [maxGroups]int64
	c1 := 1
	for group := lastGroup; group >= 0; group-- {
		position := int(order.groups[group])
		adjacent := adjacentGroups(groups, position, log2Side)
		set, offset := 0, order.firstFlag
		if group > 0 && luma {
			set, offset = 2, offset+3
		}
		set += toInt(c1 == 0)
		c1 = 1
		start := group << log2CoefficientGroup
		pattern := adjacent
		if size == 4 {
			pattern = 4
		}
		table := &flagContexts[pattern]
		if group > 0 && m.counts[group] == 0 {
			first := int(order.scan[start])
			n := q.skipGroup(first, size, psy, &scale)
			uncodedCost += n
			codedCost += n
			// The next loop has the order of the rows. This is the same as in the C program.
			for i := range coefficientGroup {
				context, at := int(table[scan4[i]&15])+offset, first+i>>2*size+i&3
				q.flagCost[start+i] = scale.bits(costs.flags[0][context])
				q.coded[start+i] = q.uncoded[at]
				q.flagDelta[at] = int32(costs.flags[1][context] - costs.flags[0][context])
			}
			groupCost[group] = scale.bits(costs.groups[toInt(adjacent != 0)][0])
			codedCost += groupCost[group]
			continue
		}
		var codedGroup, uncodedGroup, flagsGroup int64
		hasMore := false // True if a coefficient after the first one of the group is not zero.
		flags := uint32(m.flags[group])
		ones, twos := 0, 0
		rice, threshold := 0, 3
		for i := coefficientGroup - 1; i >= 0; i-- {
			scan := start + i
			at := int(order.scan[scan])
			level, coefficient := int(levels[at]), int(residual[at])
			uncoded := int64(coefficient) * int64(coefficient) << scale.scaleBits
			usePsy := psy && scan != 0
			predicted := 0
			if usePsy {
				predicted = int(q.source[at]) - coefficient
				uncoded -= scale.psycho(predicted)
			}
			q.uncoded[at] = uncoded
			uncodedCost += uncoded
			if scan > m.last {
				q.coded[scan], q.flagCost[scan] = 0, 0
				codedCost += uncoded
				continue
			}
			one := &costs.one[4*set+c1]
			context := 0
			if at != 0 {
				context = int(table[scan4[i]&15]) + offset
			}
			flagCost := &q.flagCost[scan]
			present := flags & 1
			flags >>= 1
			if present == 0 {
				*flagCost = scale.bits(costs.flags[0][context])
				q.coded[scan] = uncoded + *flagCost
				q.flagDelta[at] = int32(costs.flags[1][context] - costs.flags[0][context])
				codedCost += q.coded[scan]
				q.rateUp[at] = int32(one[0])
				flagsGroup += *flagCost
				continue
			}
			rate := levelRate{one: one, two: &costs.two[set], base: 1, rice: rice}
			if ones < oneFlagLimit {
				rate.base, rate.common = 2, one[1]
				if twos == 0 {
					rate.base, rate.common = 3, one[1]+rate.two[1]
				}
			}
			best, selected, flagBits := int64(math.MaxInt64), 0, 0
			if scan == m.last {
				q.flagDelta[at] = 0
			} else {
				if level < 3 {
					*flagCost = scale.bits(costs.flags[0][context])
					best = uncoded + *flagCost
				}
				flagBits = costs.flags[1][context]
				q.flagDelta[at] = int32(flagBits - costs.flags[0][context])
			}
			// Examine the coefficient, and the coefficient that is smaller by 1.
			factor, magnitude := int(factors[at])<<step.per, abs(coefficient)
			for try := level; try >= max(level-1, 1); try-- {
				decoded := (try*factor + scale.round) >> scale.shift
				cost := scale.total(magnitude-decoded, flagBits+rate.cost(try)+equalBitCost)
				if usePsy {
					near := predicted
					if coefficient < 0 {
						near = -near
					}
					cost -= scale.psycho(abs(decoded + near))
				}
				if cost < best {
					best, selected = cost, try
					*flagCost = scale.bits(flagBits)
				}
			}
			levels[at], q.coded[scan] = int16(selected), best
			codedCost += best
			if c.slice.pps.signHiding && selected != 0 {
				low := selected - 1 - rate.base
				exact := low < 0 || low+2 > int(riceRanges[rice])
				current := rate.approximate(selected, exact)
				q.rateUp[at] = int32(rate.approximate(selected+1, exact) - current)
				q.rateDown[at] = int32(rate.approximate(selected-1, exact) - current)
			} else {
				q.rateUp[at], q.rateDown[at] = int32(one[0]), 0
			}
			// Change the state of the entropy coder.
			if selected >= rate.base && rice < 4 && selected > threshold {
				rice++
				threshold <<= 1
			}
			if selected != 0 {
				ones++
				groups |= 1 << position
				codedGroup += best - *flagCost
				uncodedGroup += uncoded
				hasMore = hasMore || i != 0
			}
			if selected > 1 {
				c1 = 0
				twos++
			} else if selected == 1 && (c1 == 1 || c1 == 2) {
				c1++
			}
			flagsGroup += *flagCost
		}
		if group == 0 || group == lastGroup {
			continue // The stream does not have a flag for these groups.
		}
		flag := &costs.groups[toInt(adjacent != 0)]
		if groups>>position&1 == 0 {
			groupCost[group] = scale.bits(flag[0])
			codedCost += groupCost[group] - flagsGroup
			continue
		}
		if !hasMore {
			// The decoder knows the flag of the first coefficient if all other flags are 0.
			codedCost -= q.flagCost[start]
			flagsGroup -= q.flagCost[start]
		}
		empty := codedCost + scale.bits(flag[0]) + uncodedGroup - codedGroup - flagsGroup
		groupCost[group] = scale.bits(flag[1])
		codedCost += groupCost[group]
		if empty < codedCost && q.params.RDOQ > 1 {
			groups &^= 1 << position
			codedCost = empty
			groupCost[group] = scale.bits(flag[0])
			fillBlock(levels[order.scan[start]:], size, 4, 4, 0)
		}
	}

	flag := &costs.rootCBF
	if c.isIntra(part) || !luma || c.tuDepth[part] != 0 {
		context := int(c.tuDepth[part]) + 2
		if luma {
			context = toInt(c.tuDepth[part] == 0)
		}
		flag = &costs.cbf[context]
	}
	last := q.selectLast(levels, order, log2Size, lastGroup, groups, &groupCost, uncodedCost+scale.bits(flag[0]), codedCost+scale.bits(flag[1]), &scale)
	count = 0
	for _, at := range order.scan[:last] {
		if levels[at] != 0 {
			count++
			if residual[at] < 0 {
				levels[at] = -levels[at]
			}
		}
	}
	for _, at := range order.scan[last:max(last, m.last+1)] {
		levels[at] = 0
	}
	if c.slice.pps.signHiding && count >= 2 {
		count = q.hideSignsByCost(levels, count, last, order, groups, factors, step.per, &scale, size)
	}
	return count
}

// skipGroup calculates the cost of a group that has no coefficients in the stream. It returns the sum of the costs.
//
// Parameters:
//   - first: The position of the first coefficient.
//   - size: The size of the transform.
//   - psy: True to include the energy of the source.
//   - scale: The values for the cost.
func (q *quantizer[P]) skipGroup(first, size int, psy bool, scale *costScale) (sum int64) {
	for y := range 4 {
		at := first + y*size
		for x := at; x < at+4; x++ {
			coefficient := int64(q.residual[x])
			cost := coefficient * coefficient << scale.scaleBits
			if psy {
				// The C program adds the cost to the sum two times here.
				sum += cost
				cost -= scale.psycho(int(q.source[x]) - int(coefficient))
			}
			q.uncoded[x] = cost
			sum += cost
		}
	}
	return sum
}

// selectLast finds the best position for the last coefficient. It returns the number of coefficients to keep.
//
// Parameters:
//   - levels: The coefficients without signs.
//   - order: The order of the coefficients.
//   - log2Size: The logarithm of the size of the transform.
//   - lastGroup: The number of the last group.
//   - groups: One bit for each group that has coefficients.
//   - groupCost: The cost of the flag for each group.
//   - best: The cost of a transform without coefficients.
//   - current: The cost of the coefficients.
//   - scale: The values for the cost.
func (q *quantizer[P]) selectLast(levels []int16, order coefficientOrder, log2Size, lastGroup int, groups uint64, groupCost *[maxGroups]int64, best, current int64, scale *costScale) int {
	keep := 0
	for group := lastGroup; group >= 0; group-- {
		if group != 0 && group != lastGroup {
			current -= groupCost[group]
			if groups>>order.groups[group]&1 == 0 {
				continue
			}
		}
		for i := coefficientGroup - 1; i >= 0; i-- {
			scan := group<<log2CoefficientGroup + i
			if scan > q.levels.last {
				continue
			}
			at := int(order.scan[scan])
			if levels[at] == 0 {
				current -= q.flagCost[scan]
				continue
			}
			x, y := at&(1<<log2Size-1), at>>log2Size
			if order.kind == scanVertical {
				x, y = y, x
			}
			n := q.coder.costs.last[0][lastCoefficients[x]&15] + q.coder.costs.last[1][lastCoefficients[y]&15]
			n += equalBitCost * int(lastCoefficients[x]>>4+lastCoefficients[y]>>4)
			if cost := current - q.flagCost[scan] + scale.bits(n); cost < best {
				keep, best = scan+1, cost
			}
			if levels[at] > 1 || q.params.RDOQ == 1 {
				return keep
			}
			current += q.uncoded[at] - q.coded[scan]
		}
	}
	return keep
}

// hideSignsByCost changes coefficients so that the sum of a group gives the sign of its first coefficient. It selects the
// change with the smallest cost. It returns the number of coefficients that are not zero.
//
// Parameters:
//   - levels: The coefficients with signs.
//   - count: The number of coefficients that are not zero.
//   - keep: The position after the last coefficient.
//   - order: The order of the coefficients.
//   - groups: One bit for each group that has coefficients.
//   - factors: The factors for the inverse of the quantizer.
//   - per: The number of bits for the inverse of the quantizer.
//   - scale: The values for the cost.
//   - size: The size of the transform.
func (q *quantizer[P]) hideSignsByCost(levels []int16, count, keep int, order coefficientOrder, groups uint64, factors []int32, per int, scale *costScale, size int) int {
	isLast := true
	for group := (keep - 1) >> log2CoefficientGroup; group >= 0; group-- {
		if groups>>order.groups[group]&1 == 0 {
			continue
		}
		scan := order.scan[group<<log2CoefficientGroup:][:coefficientGroup]
		var flags uint32
		sum := 0
		for i, at := range scan {
			if levels[at] != 0 {
				flags |= 1 << i
				sum += int(levels[at])
			}
		}
		lastGroup := isLast
		isLast = false
		first, last := bits.TrailingZeros32(flags), bits.Len32(flags)-1
		if last-first < signHidingDistance || (levels[scan[first]] < 0) == (sum&1 != 0) {
			continue
		}
		negative := levels[scan[first]] < 0
		best, position, change := int64(math.MaxInt64), 0, int16(0)
		adjust, start := int64(0), coefficientGroup-1
		if lastGroup {
			start = last
			if abs(levels[scan[last]]) == 1 {
				adjust = 4 * equalBitCost
			}
		}
		for n := start; n >= 0; n-- {
			at := int(scan[n])
			level, magnitude := abs(int(levels[at])), abs(int(q.residual[at]))
			step := int(factors[at]) << per
			distance := magnitude - (level*step+scale.round)>>scale.shift
			before := int64(distance) * int64(distance)
			costOf := func(level, rate int) int64 {
				d := int64(magnitude - (level*step+scale.round)>>scale.shift)
				return (d*d-before)<<scale.scaleBits + scale.bits(rate)
			}
			cost, direction := int64(math.MaxInt64), int16(0)
			if level != 0 {
				up := costOf(level+1, int(q.rateUp[at]))
				rate := int(q.rateDown[at])
				if level == 1 {
					rate -= equalBitCost + int(q.flagDelta[at])
				}
				down := costOf(level-1, rate) - adjust
				direction = -1
				if level != 1 || n != first {
					cost = down
				}
				if up < down {
					cost, direction = up, 1
				}
			} else if n >= first || negative == (q.residual[at] < 0) {
				cost, direction = costOf(1, int(q.rateUp[at])+equalBitCost+int(q.flagDelta[at])), 1
			}
			if cost < best {
				best, position, change = cost, at, direction
			}
			adjust = 0
		}
		if abs(int(levels[position])) >= 32767 {
			change = -1
		}
		count += countChange(levels[position], change)
		if q.residual[position] < 0 {
			change = -change
		}
		levels[position] += change
	}
	return count
}

// structureDistortion returns the distortion in a model of the visible structure.
//
// Parameters:
//   - c: The coding unit.
//   - source, strideS: The source and the distance between its rows.
//   - decoded, strideD: The decoded pixels and the distance between their rows.
//   - log2Size: The logarithm of the size of the block.
//   - plane: The number of the plane.
//   - part: The position of the block in the coding unit.
func (q *quantizer[P]) structureDistortion(c *cuData, source []P, strideS int, decoded []P, strideD, log2Size, plane, part int) uint64 {
	size, depth := 1<<log2Size, q.params.BitDepth
	shift, limit := depth-8, float64(int(1)<<depth-1)
	c1 := uint64(int(float64(.01*.01*limit*limit*64) + .5))
	c2 := uint64(int(float64(.03*.03*limit*limit*64*63) + .5))
	total, squares := structureDistance(source, strideS, decoded, strideD, size, shift)
	var first, firstSquares uint64 // The values for the first pixel of each block of 4x4 pixels.
	for y := 0; y < size; y += 4 {
		for x := 0; x < size; x += 4 {
			a := int(source[y*strideS+x])
			d := a - int(decoded[y*strideD+x])
			first += uint64(d * d)
			a >>= shift
			firstSquares += uint64(a * a)
		}
	}
	blocks := uint64(size>>2) * uint64(size>>2)
	dc := (2*firstSquares + uint64(size*size)*c1) / blocks
	squares -= firstSquares
	s := 1 + float64(0.005*float64(c.qp[part]))
	ac := (squares + uint64(s*float64(squares)) + c2) / blocks
	return first*c.dcNormal[plane]/dc + (total-first)*c.acNormal[plane]/ac
}

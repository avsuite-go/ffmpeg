// Coefficients of VVC blocks
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/cabac.c in FFmpeg 9.1.

package vvc

import "math"

// These are the sizes of the memory for the levels of a block. The levels have a border of zeros.
const (
	levelStride = 1 + 32 + 2
	levelOrigin = levelStride + 1
	levelCount  = levelStride * levelStride
)

// significant is the part of an element of [residual.known] that tells that the coefficient is not 0.
const significant = 1 << 8

// residual reads the coefficients of a transform block.
type residual struct {
	levels [levelCount]int32  // The absolute values of the coefficients.
	known  [levelCount]uint16 // The parts of the levels that have contexts. The value significant is the mark for a level that is not 0.
	signs  [levelCount]int8   // The signs of the coefficients of a block without a transform.
	groups [8 * 8]uint8       // The groups of coefficients that are not empty have the value 1.

	groupWidthBits, groupHeightBits uint
	columns, rows                   int        // The number of groups.
	groupScan, scan                 []position // The sequence of the groups, and of the coefficients in a group.
	typical                         int32      // The typical size of a level near the edges of the block.
	updatesTypical                  bool
	symbolsLeft                     int // The number of symbols with contexts that the block can have.
	state                           int // The state of the quantizer that depends on the previous coefficients.
}

// nextStates has the state of the quantizer after an even level and after an odd level.
var nextStates = [4][2]uint8{{0, 2}, {2, 0}, {1, 3}, {3, 1}}

// start prepares for a transform block.
//
// Parameters:
//   - widthBits, heightBits: the logarithm of the size of the part that can have coefficients.
func (r *residual) start(widthBits, heightBits uint) {
	r.groupWidthBits, r.groupHeightBits = 2, 2
	if min(widthBits, heightBits) < 2 {
		r.groupWidthBits, r.groupHeightBits = 1, 1
	}
	if widthBits+heightBits > 3 {
		if widthBits < 2 {
			r.groupWidthBits, r.groupHeightBits = widthBits, 4-widthBits
		} else if heightBits < 2 {
			r.groupWidthBits, r.groupHeightBits = 4-heightBits, heightBits
		}
	}
	r.columns, r.rows = 1<<(widthBits-r.groupWidthBits), 1<<(heightBits-r.groupHeightBits)
	r.groupScan = scanOf(widthBits-r.groupWidthBits, heightBits-r.groupHeightBits)
	r.scan = scanOf(r.groupWidthBits, r.groupHeightBits)
	r.symbolsLeft = (7 << (widthBits + heightBits)) >> 2
	r.state = 0
	clear(r.groups[:r.columns*r.rows])
	for y := range 1<<heightBits + 2 {
		row := levelOrigin + y*levelStride
		clear(r.levels[row : row+1<<widthBits+2])
		clear(r.known[row : row+1<<widthBits+2])
	}
}

// readResidual reads the coefficients of a transform block.
//
// Parameters:
//   - b: the block.
func (t *tree) readResidual(b *transformBlock) {
	r := &t.residual
	r.typical, r.updatesTypical = 0, t.PersistentRiceAdaptationEnabledFlag
	if r.updatesTypical {
		r.typical = 1 << uint(t.sizes[b.plane])
	}
	clear(b.coefficients)
	if b.isDirect && !t.slice.TSResidualCodingDisabledFlag {
		b.firstX, b.firstY = math.MaxInt, math.MaxInt
		r.start(b.widthBits, b.heightBits)
		groups := r.columns * r.rows
		isInferred := true
		for i := range groups {
			isInferred = t.readDirectGroup(b, i, i == groups-1, isInferred)
		}
		return
	}
	widthBits, heightBits := min(b.widthBits, 5), min(b.heightBits, 5)
	if t.MTSEnabledFlag && t.block.isHalfCoded && b.plane == planeY {
		if b.widthBits == 5 && b.heightBits < 6 {
			widthBits = 4
		}
		if b.widthBits < 6 && b.heightBits == 5 {
			heightBits = 4
		}
	}
	r.start(widthBits, heightBits)
	lastX, lastY := t.readLast(b, widthBits, heightBits)
	groupX, groupY := lastX>>r.groupWidthBits, lastY>>r.groupHeightBits
	group := findPosition(r.groupScan, groupX, groupY)
	last := findPosition(r.scan, lastX-groupX<<r.groupWidthBits, lastY-groupY<<r.groupHeightBits)

	isNarrow := b.widthBits < 2 || b.heightBits < 2
	if group == 0 && !isNarrow && !b.isDirect && last > 0 {
		t.onlyFirst = false
	}
	if group > 0 && !isNarrow || last > 7 && (b.widthBits == 2 || b.widthBits == 3) && b.widthBits == b.heightBits {
		t.allowsSecondary = false
	}
	if (group > 0 || last > 0) && b.plane == planeY {
		t.onlyFirstLuma = false
	}
	for i := group; i >= 0; i-- {
		isLast := i == group
		start := len(r.scan) - 1
		if isLast {
			start = last
		}
		t.readGroup(b, i, start, isLast)
	}
}

// findPosition returns the number of a position in a scan.
//
// Parameters:
//   - scan: the scan.
//   - x, y: the position. The scan must include it.
func findPosition(scan []position, x, y int) int {
	for i, p := range scan {
		if int(p.x) == x && int(p.y) == y {
			return i
		}
	}
	return 0
}

// readLast reads the position of the last coefficient.
//
// Parameters:
//   - b: the block.
//   - widthBits, heightBits: the logarithm of the size of the part that can have coefficients.
func (t *tree) readLast(b *transformBlock, widthBits, heightBits uint) (x, y int) {
	x = t.readLastPrefix(contextLastX, b.plane, b.widthBits, widthBits)
	y = t.readLastPrefix(contextLastY, b.plane, b.heightBits, heightBits)
	x = t.readLastSuffix(x)
	y = t.readLastSuffix(y)
	if t.slice.ReverseLastSigCoeffFlag {
		x, y = 1<<widthBits-1-x, 1<<heightBits-1-y
	}
	return x, y
}

// readLastPrefix reads the interval that contains one coordinate of the last coefficient.
//
// Parameters:
//   - context: the first context.
//   - plane: the plane of the block.
//   - sizeBits: the logarithm of the size of the block.
//   - codedBits: the logarithm of the size of the part that can have coefficients.
func (t *tree) readLastPrefix(context, plane int, sizeBits, codedBits uint) (count int) {
	if sizeBits == 0 {
		return 0
	}
	shift := uint(0)
	if plane == planeY {
		context += [...]int{0, 0, 3, 6, 10, 15}[sizeBits-1]
		shift = (sizeBits + 1) >> 2
	} else {
		context += 20
		shift = [...]uint{0, 0, 0, 1, 2, 2, 2}[sizeBits]
	}
	for count < int(codedBits)*2-1 && t.flag(context+count>>shift) {
		count++
	}
	return count
}

// readLastSuffix reads the position in the interval.
//
// Parameters:
//   - prefix: the number of the interval.
func (t *tree) readLastSuffix(prefix int) int {
	if prefix <= 3 {
		return prefix
	}
	size := prefix>>1 - 1
	return (2+prefix&1)<<uint(size) + t.number(size)
}

// riceParameters has the number of bits after the prefix of a level for the sum of the adjacent levels.
var riceParameters = [32]uint8{0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 3, 3, 3, 3}

// riceParameter calculates the number of bits after the prefix of a level.
//
// Parameters:
//   - b: the block.
//   - x, y: the position of the level.
//   - base: the usual size of the adjacent levels.
func (t *tree) riceParameter(b *transformBlock, x, y int, base int32) int {
	r := &t.residual
	at := levelOrigin + y*levelStride + x
	near := r.levels[at : at+2*levelStride+1 : at+2*levelStride+1]
	sum := near[1] + near[2] + near[levelStride] + near[levelStride+1] + near[2*levelStride]
	if r.typical != 0 {
		// The levels after the edges of the block have the typical size.
		if x >= b.width-2 {
			sum += r.typical
		}
		if x >= b.width-1 || y >= b.height-1 {
			sum += r.typical
		}
		if y >= b.height-2 {
			sum += r.typical
		}
	}
	shift := 0
	if t.RRCRiceExtensionFlag {
		shift = (logarithm(int(max(min(sum, 2048), 8))) - 3) &^ 1
	}
	return int(riceParameters[min(max(sum>>uint(shift)-5*base, 0), 31)]) + shift
}

// readLevel reads the part of a level that has no contexts.
//
// Parameters:
//   - rice: the number of bits after the prefix.
func (t *tree) readLevel(rice int) int32 {
	const longest = 6
	prefix := t.countOnes(longest)
	if prefix < longest {
		return int32(prefix<<uint(rice) + t.number(rice))
	}
	return int32(longest<<uint(rice) + t.limitedGolomb(rice+1, 26-t.rangeBits, t.rangeBits))
}

// updateTypical changes the typical size of the levels after the first level of a block without contexts.
//
// Parameters:
//   - plane: the plane of the block.
//   - level: the level.
//   - offset: the logarithm of the unit of the level.
func (t *tree) updateTypical(plane int, level int32, offset int) {
	if t.residual.updatesTypical && level > 0 {
		t.sizes[plane] = (t.sizes[plane] + logarithm(int(level)) + offset) >> 1
		t.residual.updatesTypical = false
	}
}

// remainderBase returns the usual size of the levels near a level that has a part with contexts.
func (t *tree) remainderBase() int32 {
	switch {
	case !t.RRCRiceExtensionFlag:
		return 4
	case t.depth <= 12:
		return int32(3 - boolean(t.slice.SliceType == sliceI))
	}
	return int32(2 - boolean(t.slice.SliceType == sliceI))
}

// readGroup reads a group of coefficients of a block with a transform.
//
// Parameters:
//   - b: the block.
//   - index: the number of the group.
//   - start: the number of the first coefficient. The sequence is from the last coefficient to the first one.
//   - isLast: true if the group has the last coefficient of the block.
func (t *tree) readGroup(b *transformBlock, index, start int, isLast bool) {
	r := &t.residual
	groupX, groupY := int(r.groupScan[index].x), int(r.groupScan[index].y)
	isInferred := false // The first coefficient is not 0 if all others are 0.
	if group := groupY*r.columns + groupX; !isLast && index > 0 {
		near := uint8(0)
		if groupX < r.columns-1 {
			near = r.groups[group+1]
		}
		if groupY < r.rows-1 {
			near |= r.groups[group+r.columns]
		}
		context := contextGroupCoded + int(near)
		if b.plane != planeY {
			context += 2
		}
		if !t.flag(context) {
			return
		}
		r.groups[group] = 1
		isInferred = true
	} else {
		r.groups[group] = 1
	}
	if (groupX > 3 || groupY > 3) && b.plane == planeY {
		t.allowsTransforms = false
	}

	startX, startY := groupX<<r.groupWidthBits, groupY<<r.groupHeightBits
	origin := levelOrigin + startY*levelStride + startX
	scan, startState := r.scan, r.state
	dependent := t.slice.DepQuantUsedFlag
	diagonal := startX + startY
	firstFound, lastFound := len(scan), -1
	var isLarger [16]bool // The level has a part without contexts.
	n := start
	for ; n >= 0 && r.symbolsLeft >= 4; n-- {
		x, y := int(scan[n].x), int(scan[n].y)
		at := origin + y*levelStride + x
		near := r.known[at : at+2*levelStride+1 : at+2*levelStride+1]
		sum := near[1] + near[2] + near[levelStride] + near[levelStride+1] + near[2*levelStride]
		total, distance := int(sum&0xFF), diagonal+x+y
		isEnd := isLast && n == start
		isSignificant := true
		if !isEnd && (n > 0 || !isInferred) {
			context := contextSignificant + min((total+1)>>1, 3)
			if b.plane == planeY {
				context += 12 * max(0, r.state-1)
				if distance < 2 {
					context += 8
				} else if distance < 5 {
					context += 4
				}
			} else {
				context += 36 + 8*max(0, r.state-1)
				if distance < 2 {
					context += 4
				}
			}
			isSignificant = t.flag(context)
			r.symbolsLeft--
			isInferred = isInferred && !isSignificant
		}
		level := 0
		if isSignificant {
			context := 0
			switch {
			case isEnd && b.plane != planeY:
				context = 21
			case isEnd:
			case b.plane == planeY:
				context = 1 + min(total-int(sum>>8), 4)
				switch {
				case distance == 0:
					context += 15
				case distance < 3:
					context += 10
				case distance < 10:
					context += 5
				}
			default:
				context = 22 + min(total-int(sum>>8), 4)
				if distance == 0 {
					context += 5
				}
			}
			level = 1
			r.symbolsLeft--
			if t.flag(contextLarger + context) {
				level = 2 + t.symbol(contextParity+context)
				if t.flag(contextLarger + 32 + context) {
					level += 2
					isLarger[n] = true
				}
				r.symbolsLeft -= 2
			}
			if lastFound < 0 {
				lastFound = n
			}
			firstFound = n
			near[0] = uint16(level) | significant
			r.levels[at] = int32(level)
		}
		if dependent {
			r.state = int(nextStates[r.state][level&1])
		}
	}
	base := int32(0)
	for i := start; i > n; i-- {
		if isLarger[i] {
			if base == 0 {
				base = t.remainderBase()
			}
			x, y := startX+int(scan[i].x), startY+int(scan[i].y)
			more := t.readLevel(t.riceParameter(b, x, y, base))
			t.updateTypical(b.plane, more, 2)
			r.levels[levelOrigin+y*levelStride+x] += 2 * more
		}
	}
	for ; n >= 0; n-- {
		x, y := startX+int(scan[n].x), startY+int(scan[n].y)
		rice := t.riceParameter(b, x, y, 0)
		level := t.readLevel(rice)
		t.updateTypical(b.plane, level, 0)
		// The code for 0 depends on the state, because 0 is less probable here.
		zero := int32(1) << uint(rice)
		if r.state >= 2 {
			zero *= 2
		}
		if level == zero {
			level = 0
		} else if level < zero {
			level++
		}
		if level > 0 {
			if lastFound < 0 {
				lastFound = n
			}
			firstFound = n
			r.levels[levelOrigin+y*levelStride+x] = level
		}
		if dependent {
			r.state = int(nextStates[r.state][level&1])
		}
	}
	isHidden := t.slice.SignDataHidingUsedFlag && lastFound-firstFound > 3
	if dependent {
		r.state = startState
	}
	parity := int32(0)
	for n = start; n >= 0; n-- {
		x, y := startX+int(scan[n].x), startY+int(scan[n].y)
		level := r.levels[levelOrigin+y*levelStride+x]
		if level > 0 {
			v := level
			if dependent && r.state > 1 {
				v = 2*level - 1
			} else if dependent {
				v = 2 * level
			}
			parity ^= level
			if !isHidden || n != firstFound {
				v = t.Sign(v)
			} else if parity&1 != 0 {
				v = -v
			}
			b.coefficients[y<<b.widthBits+x] = v
			b.lastX, b.lastY = max(b.lastX, x), max(b.lastY, y)
		}
		if dependent {
			r.state = int(nextStates[r.state][level&1])
		}
	}
}

// readDirectGroup reads a group of coefficients of a block without a transform. The result tells if all groups up to this one are
// empty.
//
// Parameters:
//   - b: the block.
//   - index: the number of the group.
//   - isLast: true if the group is the last one of the block.
//   - isInferred: true if all previous groups are empty.
func (t *tree) readDirectGroup(b *transformBlock, index int, isLast, isInferred bool) bool {
	r := &t.residual
	groupX, groupY := int(r.groupScan[index].x), int(r.groupScan[index].y)
	group := groupY*r.columns + groupX
	isCoded := true
	if !isLast || !isInferred {
		context := contextGroupCoded + 4
		if groupX > 0 {
			context += int(r.groups[group-1])
		}
		if groupY > 0 {
			context += int(r.groups[group-r.columns])
		}
		isCoded = t.flag(context)
	}
	r.groups[group] = uint8(boolean(isCoded))
	isPredicted := t.block.isDirect[b.plane]
	startX, startY := groupX<<r.groupWidthBits, groupY<<r.groupHeightBits
	origin := levelOrigin + startY*levelStride + startX
	scan := r.scan
	needsOne := true // The last coefficient is not 0 if all others are 0.
	var isLarger [16]bool
	first := 0 // The number of coefficients of the first pass.
	for ; first < len(scan) && r.symbolsLeft >= 4; first++ {
		at := origin + int(scan[first].y)*levelStride + int(scan[first].x)
		near := r.known[at-levelStride]>>8 + r.known[at-1]>>8
		isSignificant := isCoded
		if isCoded && (first != len(scan)-1 || !needsOne) {
			isSignificant = t.flag(contextSignificant + 60 + int(near))
			r.symbolsLeft--
			needsOne = needsOne && !isSignificant
		}
		r.signs[at], r.known[at] = 0, 0
		if !isSignificant {
			continue
		}
		r.signs[at] = int8(1 - 2*t.readDirectSign(at, isPredicted))
		context := contextLarger + 64 + int(near)
		if isPredicted {
			context = contextLarger + 67
		}
		level := uint16(1)
		if isLarger[first] = t.flag(context); isLarger[first] {
			level = 2 + uint16(t.symbol(contextParity+32))
			r.symbolsLeft--
		}
		r.symbolsLeft -= 2
		r.known[at] = level | significant
	}
	second := 0
	var levels [16]int32
	for i := range first {
		levels[i] = int32(r.known[origin+int(scan[i].y)*levelStride+int(scan[i].x)] & 0xFF)
	}
	for ; second < len(scan) && r.symbolsLeft >= 4; second++ {
		for j := 1; j < 5 && isLarger[second]; j++ {
			isLarger[second] = t.flag(contextLarger + 67 + j)
			levels[second] += int32(2 * boolean(isLarger[second]))
			r.symbolsLeft--
		}
	}
	rice := t.slice.TSResidualCodingRiceIdxMinus1 + 1
	for i, p := range scan {
		x, y := startX+int(p.x), startY+int(p.y)
		at := levelOrigin + y*levelStride + x
		level := levels[i]
		switch {
		case i < second && level >= 10, i >= second && i < first && level >= 2:
			level += 2 * t.readLevel(rice)
		case i >= second && i >= first && isCoded:
			r.signs[at] = 0
			if level = t.readLevel(rice); level != 0 {
				r.signs[at] = int8(t.Sign(1))
			}
		}
		if !isPredicted && i < first {
			// The most probable level is that of the adjacent coefficients.
			likely := max(r.levels[at-1], r.levels[at-levelStride])
			if level == 1 && likely > 0 {
				level = likely
			} else if level > 0 && level <= likely {
				level--
			}
		}
		r.levels[at] = level
		if level != 0 {
			b.coefficients[y<<b.widthBits+x] = int32(r.signs[at]) * level
			b.lastX, b.lastY = max(b.lastX, x), max(b.lastY, y)
			b.firstX, b.firstY = min(b.firstX, x), min(b.firstY, y)
		}
	}
	return isInferred && (!isCoded || isLast)
}

// readDirectSign reads the sign of a coefficient of a block without a transform.
//
// Parameters:
//   - at: the index of the coefficient.
//   - isPredicted: true if the block has the differences between adjacent samples.
func (t *tree) readDirectSign(at int, isPredicted bool) int {
	left, above := t.residual.signs[at-1], t.residual.signs[at-levelStride]
	context := contextSign
	switch {
	case left == -above:
	case left >= 0 && above >= 0:
		context++
	default:
		context += 2
	}
	if isPredicted {
		context += 3
	}
	return t.symbol(context)
}

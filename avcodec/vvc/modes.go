// Modes of the intra prediction of VVC
// Copyright (C) 2022 Nuo Mi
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

// Ported to Go from libavcodec/vvc/ctu.c in FFmpeg 9.1.

package vvc

import "slices"

// readIntra reads the modes of a block with intra prediction or with a palette.
func (t *tree) readIntra() error {
	b := &t.block
	if b.mode == modePalette {
		if b.tree != treeChroma {
			t.storeIntraMotion(listsPalette)
		}
		return t.readPalette()
	}
	if b.tree != treeChroma {
		t.readLumaMode()
		t.storeIntraMotion(listsNone)
	}
	if b.tree != treeLuma && t.planes > 1 {
		t.readChromaMode()
	}
	return nil
}

// readLumaMode reads the mode of the intra prediction for luma.
func (t *tree) readLumaMode() {
	b := &t.block
	largest := max(b.width, b.height)
	if t.BDPCMEnabledFlag && largest <= t.mostSkip && t.flag(contextDirectLuma) {
		b.isDirect[planeY] = true
		b.lumaMode = t.readDirection(contextDirectLumaUp)
		return
	}
	if t.MIPEnabledFlag {
		context := 3
		if b.width <= 2*b.height && b.height <= 2*b.width {
			context = t.countNear(func(c *cell) bool { return c.matrix != 0 })
		}
		if t.flag(contextMatrix + context) {
			b.isMatrix, b.isMatrixTransposed = true, t.Direct() != 0
			most := 5
			switch {
			case b.width == 4 && b.height == 4:
				most = 15
			case b.width == 4 || b.height == 4 || b.width == 8 && b.height == 8:
				most = 7
			}
			b.matrix = t.truncated(most)
			b.lumaMode = b.matrix
			return
		}
	}
	if t.MRLEnabledFlag && b.y > t.blockY {
		for b.line < 2 && t.flag(contextLine+b.line) {
			b.line++
		}
	}
	isDivided := t.ISPEnabledFlag && b.line == 0 && largest <= t.mostTransform && b.width*b.height > 16 && !b.isTransformed &&
		t.flag(contextParts)
	if b.x&63 == 0 && b.y&63 == 0 {
		t.parted64[b.y>>6*t.columns64+b.x>>6] = isDivided
	}
	if isDivided {
		b.parts = partsAbove + uint8(t.symbol(contextPartsVertical))
		b.partCount = 4
		if b.width*b.height == 32 {
			b.partCount = 2
		}
	}
	b.lumaMode = t.readAngle(isDivided)
}

// readDirection reads the direction of a block that has the differences between adjacent samples.
//
// Parameters:
//   - context: the number of the context.
func (t *tree) readDirection(context int) int {
	if t.flag(context) {
		return intraVertical
	}
	return intraHorizontal
}

// readAngle reads the mode for luma from the list of probable modes, or from the other modes.
//
// Parameters:
//   - isDivided: true if the block has parts.
func (t *tree) readAngle(isDivided bool) int {
	b := &t.block
	index := -1
	if b.line > 0 || t.flag(contextLikely) {
		if b.line == 0 && !t.flag(contextNotPlanar+boolean(!isDivided)) {
			return intraPlanar
		}
		index = t.countOnes(4)
	}
	rest := 0
	if index < 0 {
		rest = t.truncated(60)
	}
	list := t.probableModes()
	if index >= 0 {
		return list[index]
	}
	slices.Sort(list[:])
	mode := rest + 1
	for _, v := range list {
		if mode >= v {
			mode++
		}
	}
	return mode
}

// probableModes returns the most probable modes for luma, except the planar mode.
func (t *tree) probableModes() [5]int {
	b := &t.block
	modeAt := func(x, y int, isAvailable bool) int {
		at := y>>t.cellBits*t.cellColumns + x>>t.cellBits
		if !isAvailable || t.places[0][at].mode != modeIntra || t.cells[at].matrix != 0 {
			return intraPlanar
		}
		return int(t.cells[at].lumaMode)
	}
	left := modeAt(max(b.x-1, 0), b.y+b.height-1, t.near.left)
	above := modeAt(b.x+b.width-1, max(b.y-1, 0), b.y > t.blockY)
	// after returns the angle at a distance from another one.
	after := func(mode, distance int) int { return 2 + (mode-2+distance+64)%64 }
	low, high := min(left, above), max(left, above)
	switch {
	case high <= intraDC:
		return [5]int{intraDC, intraVertical, intraHorizontal, intraVertical - 4, intraVertical + 4}
	case left == above || low <= intraDC:
		return [5]int{high, after(high, -1), after(high, 1), after(high, -2), after(high, 2)}
	}
	switch difference := high - low; {
	case difference == 1:
		return [5]int{left, above, after(low, -1), after(high, 1), after(low, -2)}
	case difference >= 62:
		return [5]int{left, above, after(low, 1), after(high, -1), after(low, 2)}
	case difference == 2:
		return [5]int{left, above, after(low, 1), after(low, -1), after(high, 1)}
	}
	return [5]int{left, above, after(low, -1), after(low, 1), after(high, -1)}
}

// chromaModes has the four modes for chroma that have a number in the stream.
var chromaModes = [4]int{intraPlanar, intraVertical, intraHorizontal, intraDC}

// chromaModes422 has the mode for each mode of luma, if the chroma has half of the width of the luma and the same height.
var chromaModes422 = [intraLastDiagonal + 1]uint8{
	0, 1, 61, 62, 63, 64, 65, 66, 2, 3, 5, 6, 8, 10, 12, 13, 14, 16, 18, 20, 22, 23, 24, 26, 28, 30, 31, 33, 34, 35, 36, 37, 38, 39, 40,
	41, 41, 42, 43, 43, 44, 44, 45, 45, 46, 47, 48, 48, 49, 49, 50, 51, 51, 52, 52, 53, 54, 55, 55, 56, 56, 57, 57, 58, 59, 59, 60,
}

// readChromaMode reads the mode of the intra prediction for chroma.
func (t *tree) readChromaMode() {
	b := &t.block
	const sameAsLuma = 4
	number := 0
	if !b.isTransformed {
		if t.BDPCMEnabledFlag && max(b.width>>t.shiftX[planeCb], b.height>>t.shiftY[planeCb]) <= t.mostSkip && t.flag(contextDirectChroma) {
			b.isDirect[planeCb], b.isDirect[planeCr] = true, true
			b.chromaMode = t.readDirection(contextDirectChromaUp)
			return
		}
		if t.allowsFromLuma() && t.flag(contextFromLuma) {
			b.chromaMode = intraFromLuma
			if t.flag(contextFromLumaSide) {
				b.chromaMode += 1 + t.Direct()
			}
			return
		}
		number = sameAsLuma
		if t.flag(contextChromaMode) {
			number = t.number(2)
		}
	}
	is444 := t.shiftX[planeCb] == 0
	if b.tree == treeSingle && is444 && b.isMatrix && (number == sameAsLuma || b.isTransformed) {
		b.isChromaMatrix = true
		b.chromaMode = b.lumaMode
		return
	}
	luma := t.modeAtCenter()
	b.chromaMode = luma
	if !b.isTransformed && number != sameAsLuma {
		b.chromaMode = chromaModes[number]
		// This block would have the same mode as with the number sameAsLuma, thus it has a different mode.
		if luma == b.chromaMode {
			b.chromaMode = intraLastDiagonal
		}
	}
	if !b.isTransformed && is422(t.sequence) && b.chromaMode <= intraLastDiagonal && b.chromaMode >= 0 {
		b.chromaMode = int(chromaModes422[b.chromaMode])
	}
}

// is422 returns true if the chroma has half of the width of the luma and the same height.
//
// Parameters:
//   - s: the sequence.
func is422(s *sequence) bool { return s.shiftX[planeCb] == 1 && s.shiftY[planeCb] == 0 }

// modeAtCenter returns the mode for luma at the center of the block of chroma.
func (t *tree) modeAtCenter() int {
	b := &t.block
	mode, isMatrix, luma := b.mode, b.isMatrix, b.lumaMode
	if b.tree == treeChroma {
		at := (b.y+b.height/2)>>t.cellBits*t.cellColumns + (b.x+b.width/2)>>t.cellBits
		c := &t.cells[at]
		mode, isMatrix, luma = t.places[0][at].mode, c.matrix != 0, int(c.lumaMode)
	}
	switch {
	case isMatrix && b.tree == treeSingle && t.shiftX[planeCb] == 0:
		return intraInvalid
	case isMatrix:
		return intraPlanar
	case mode == modeCopy || mode == modePalette:
		return intraDC
	}
	return luma
}

// allowsFromLuma returns true if the prediction of chroma from luma is possible.
func (t *tree) allowsFromLuma() bool {
	if !t.CCLMEnabledFlag {
		return false
	}
	if !t.QTBTTDualTreeIntraFlag || t.slice.SliceType != sliceI || t.blockBits < 6 {
		return true
	}
	// The luma of the area of 64x64 samples must not have a dependency on a smaller part of the chroma.
	x, y, y32 := t.block.x&^63, t.block.y&^63, t.block.y&^31
	at := y>>t.cellBits*t.cellColumns + x>>t.cellBits
	leastDepth := int(t.blockBits) - 6
	chroma, part := &t.places[1][at], &t.places[1][y32>>t.cellBits*t.cellColumns+x>>t.cellBits]
	split, split32 := t.splits32[0][y>>5*t.columns32+x>>5], t.splits32[1][y32>>5*t.columns32+x>>5]
	depth := int(chroma.quadDepth)
	isAllowed := chroma.width == 64 && chroma.height == 64 || depth > leastDepth ||
		depth == leastDepth && split == splitTwoRows && (part.width == 64 && part.height == 32 || split32 == splitTwoSides)
	if !isAllowed {
		return false
	}
	luma := &t.places[0][at]
	isWhole := luma.width == 64 && luma.height == 64
	return !(isWhole && t.parted64[y>>6*t.columns64+x>>6] || (luma.width < 64 || luma.height < 64) && int(luma.quadDepth) == leastDepth)
}

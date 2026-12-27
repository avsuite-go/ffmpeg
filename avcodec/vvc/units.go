// Coding blocks and transform blocks of VVC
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

// readBlock decodes a coding block.
//
// Parameters:
//   - n: the leaf of the tree with the block.
func (t *tree) readBlock(n *node) error {
	t.block = block{rectangle: n.rectangle, tree: n.tree, quadDepth: n.quadDepth, partCount: 1}
	b := &t.block
	if b.tree == treeChroma {
		b.channel = 1
	}
	t.transforms, t.used, t.previousCoded = t.transforms[:0], 0, false
	p := place{x: uint16(b.x), y: uint16(b.y), width: uint8(b.width), height: uint8(b.height), quadDepth: uint8(b.quadDepth)}
	t.storePlace(b.channel, &p)
	t.near = t.findNeighbors(&b.rectangle)
	is128 := max(b.width, b.height) > 64
	modes := n.modes
	if t.slice.SliceType == sliceI && is128 {
		modes = onlyIntra
	}
	t.readMode(modes)
	p.mode = b.mode
	t.storePlace(b.channel, &p)
	if b.tree == treeSingle && t.planes > 1 {
		t.storePlace(1, &p)
	}
	if b.mode == modeIntra && t.ACTEnabledFlag && b.tree == treeSingle {
		b.isTransformed = t.flag(contextColorTransform)
	}
	isIntra := b.mode == modeIntra || b.mode == modePalette
	switch {
	case isIntra:
		if err := t.readIntra(); err != nil {
			return err
		}
	case b.tree != treeChroma:
		if err := t.readMotion(); err != nil {
			return err
		}
	}
	if isIntra || b.isMerged {
		b.hasResidual = !b.isSkipped && b.mode != modePalette
	} else {
		b.hasResidual = t.flag(contextCoded)
	}
	switch {
	case b.hasResidual:
		t.readHalves()
		if t.ACTEnabledFlag && b.mode != modeIntra && b.tree == treeSingle {
			b.isTransformed = t.flag(contextColorTransform)
		}
		t.onlyFirst, t.allowsSecondary, t.onlyFirstLuma, t.allowsTransforms = true, true, true, true
		if err := t.readTransforms(b.rectangle); err != nil {
			return err
		}
		t.readSecondary()
		t.readTransformPair()
		t.findChromaQuantizers()
	case b.mode != modePalette:
		if b.tree != treeChroma {
			if err := t.readQuantizer(b.x, b.y, false); err != nil {
				return err
			}
		}
		t.findChromaQuantizers()
		t.addTransforms(b.rectangle)
	}
	t.storeBlock(&p)
	t.findEdges()
	t.painter.paint(t)
	return nil
}

// storePlace writes the position of a coding block in the tables.
//
// Parameters:
//   - channel: 0 for luma or 1 for chroma.
//   - p: the place.
func (t *tree) storePlace(channel int, p *place) {
	eachRow(t.places[channel], t.cellColumns, &t.block.rectangle, t.cellBits, func(row []place) {
		for i := range row {
			row[i] = *p
		}
	})
}

// eachRow calls a function for each row of the elements of a table at a block.
//
// Parameters:
//   - table: the table.
//   - columns: the number of elements in a row of the table.
//   - r: the block.
//   - bits: the logarithm of the size of an element.
//   - do: the function.
func eachRow[T any](table []T, columns int, r *rectangle, bits uint, do func(row []T)) {
	start, width := r.y>>bits*columns+r.x>>bits, max(1, r.width>>bits)
	for range max(1, r.height>>bits) {
		do(table[start : start+width])
		start += columns
	}
}

// storeCell writes the properties of the luma of the coding block in the table.
func (t *tree) storeCell() {
	b := &t.block
	c := cell{
		quantizer: int8(b.quantizers[planeY]), lumaMode: uint8(b.lumaMode), motionModel: uint8(b.model),
		isSkipped: b.isSkipped, isSubMerged: b.isSubMerged, isAffine: b.isAffine && !b.isMerged,
	}
	if b.isMatrix {
		c.matrix = uint8(b.matrix<<2 | boolean(b.isMatrixTransposed)<<1 | 1)
	}
	eachRow(t.cells, t.cellColumns, &b.rectangle, t.cellBits, func(row []cell) {
		for i := range row {
			row[i] = c
		}
	})
}

// storeBlock writes the properties of the coding block and of its transform blocks in the tables.
//
// Parameters:
//   - p: the place of the block.
func (t *tree) storeBlock(p *place) {
	b := &t.block
	if b.tree != treeChroma {
		t.storeCell()
		if b.isDirect[planeY] {
			p.isDirect = true
			t.storePlace(0, p)
		}
	}
	if b.tree != treeLuma && t.planes > 1 {
		if p.isDirect = b.isDirect[planeCb]; p.isDirect {
			t.storePlace(1, p)
		}
	}
	for i := range t.transforms {
		u := &t.transforms[i]
		for j := range u.blocks[:u.count] {
			t.storeUnit(u, &u.blocks[j])
		}
	}
}

// storeUnit writes the properties of a transform block in the table.
//
// Parameters:
//   - u: the group of the block.
//   - b: the block.
func (t *tree) storeUnit(u *transformUnit, b *transformBlock) {
	area := rectangle{b.x, b.y, b.width << t.shiftX[b.plane], b.height << t.shiftY[b.plane]}
	quantizer := int8(0)
	if b.plane != planeY {
		if quantizer = int8(t.block.quantizers[b.plane]); u.isJoint && u.isCoded[planeCb] && u.isCoded[planeCr] {
			quantizer = int8(t.block.quantizers[planeJoint])
		}
	}
	eachRow(t.units, t.unitColumns, &area, unitBits, func(row []unit) {
		for i := range row {
			v := &row[i]
			v.isCoded[b.plane] = b.isCoded
			switch b.plane {
			case planeY:
				v.widths[0], v.heights[0] = uint8(b.width), uint8(b.height)
			case planeCb:
				v.widths[1], v.heights[1] = uint8(b.width), uint8(b.height)
				v.isJoint = u.isJoint
				v.quantizers[0] = quantizer
			default:
				v.quantizers[1] = quantizer
			}
		}
	})
}

// readMode reads the type of prediction of the coding block.
//
// Parameters:
//   - modes: the types that the tree permits.
func (t *tree) readMode(modes int) {
	b := &t.block
	isIntraSlice := t.slice.SliceType == sliceI
	is4x4, is128 := b.width == 4 && b.height == 4, max(b.width, b.height) == mostBlock
	b.mode = modeIntra
	left, above := t.nearPlaces(b.x, b.y, b.channel)
	near := func(mode uint8) (count int) {
		return boolean(left != nil && left.mode == mode) + boolean(above != nil && above.mode == mode)
	}
	if !isIntraSlice || t.IBCEnabledFlag {
		if b.tree != treeChroma && (!is4x4 && modes != onlyIntra || t.IBCEnabledFlag && !is128) {
			b.isSkipped = t.flag(contextSkip + t.countNear(func(c *cell) bool { return c.isSkipped }))
		}
		isIntra := true
		switch {
		case is4x4 || modes == onlyIntra || isIntraSlice:
		case modes == onlyInter || b.isSkipped:
			isIntra = false
		default:
			isIntra = t.flag(contextIntra + min(near(modeIntra), 1))
		}
		if !isIntra {
			b.mode = modeInter
		}
		isCopy := false
		switch {
		case (isIntraSlice && !b.isSkipped || !isIntraSlice && (!isIntra || (is4x4 || modes == onlyIntra) && !b.isSkipped)) &&
			!is128 && modes != onlyInter && t.IBCEnabledFlag && b.tree != treeChroma:
			isCopy = t.flag(contextCopy + near(modeCopy))
		case b.isSkipped && (is4x4 || modes == onlyIntra):
			isCopy = true
		case is128 || modes == onlyInter || b.tree == treeChroma:
		default:
			isCopy = isIntraSlice && t.IBCEnabledFlag
		}
		if isCopy {
			b.mode = modeCopy
		}
	}
	least := 16
	if b.tree == treeChroma {
		least = 16 << t.shiftX[planeCb] << t.shiftY[planeCb]
	}
	if b.mode == modeIntra && t.PaletteEnabledFlag && !is128 && !b.isSkipped && modes != onlyInter && b.width*b.height > least &&
		(modes != onlyIntra || b.tree != treeChroma) && t.flag(contextPalette) {
		b.mode = modePalette
	}
}

// countNear returns the number of adjacent blocks, to the left and above, that have a property.
//
// Parameters:
//   - has: tells if a block has the property.
func (t *tree) countNear(has func(c *cell) bool) (count int) {
	at := t.block.y>>t.cellBits*t.cellColumns + t.block.x>>t.cellBits
	if t.near.left && has(&t.cells[at-1]) {
		count++
	}
	if t.near.above && has(&t.cells[at-t.cellColumns]) {
		count++
	}
	return count
}

// readHalves reads which part of a block with inter prediction has a residual.
func (t *tree) readHalves() {
	b := &t.block
	if b.mode != modeInter || !t.SBTEnabledFlag || b.isCombined || max(b.width, b.height) > t.mostTransform {
		return
	}
	canBeside, canAbove := b.width >= 8, b.height >= 8
	if !canBeside && !canAbove || !t.flag(contextHalfCoded+boolean(b.width*b.height <= 256)) {
		return
	}
	b.isHalfCoded = true
	b.quarters = 2
	if (b.width >= 16 || b.height >= 16) && t.flag(contextQuarterCoded) {
		b.quarters = 1
		canBeside, canAbove = b.width >= 16, b.height >= 16
	}
	b.isHorizontal = canAbove
	if canBeside && canAbove {
		context := contextHalfHorizontal
		if b.width < b.height {
			context++
		} else if b.width > b.height {
			context += 2
		}
		b.isHorizontal = t.flag(context)
	}
	if b.isSecond = t.flag(contextHalfSecond); b.isSecond {
		b.quarters = 4 - b.quarters
	}
}

// divide divides an area that is too large for a transform.
//
// Parameters:
//   - r: the area. It becomes the first part.
//
// The result is the second part, and false if the area is small enough.
func (t *tree) divide(r *rectangle) (second rectangle, ok bool) {
	if max(r.width, r.height) <= t.mostTransform {
		return second, false
	}
	second = *r
	if r.width > t.mostTransform && r.width > r.height {
		r.width /= 2
		second.x, second.width = r.x+r.width, r.width
	} else {
		r.height /= 2
		second.y, second.height = r.y+r.height, r.height
	}
	return second, true
}

// readTransforms reads the residual of an area of the coding block.
//
// Parameters:
//   - r: the area.
func (t *tree) readTransforms(r rectangle) error {
	b := &t.block
	t.noneCoded = true
	first, last := r, r
	switch {
	case b.isHalfCoded && b.isHorizontal:
		first.height = r.height * b.quarters / 4
		last.y, last.height = r.y+first.height, r.height-first.height
	case b.isHalfCoded:
		first.width = r.width * b.quarters / 4
		last.x, last.width = r.x+first.width, r.width-first.width
	case b.parts != partsNone:
		for i := range b.partCount {
			part := r
			if b.parts == partsAbove {
				part.height /= b.partCount
				part.y += i * part.height
			} else {
				part.width /= b.partCount
				part.x += i * part.width
			}
			if err := t.readTransformUnit(part, i); err != nil {
				return err
			}
		}
		return nil
	default:
		second, ok := t.divide(&first)
		if !ok {
			return t.readTransformUnit(r, 0)
		}
		if err := t.readTransforms(first); err != nil {
			return err
		}
		return t.readTransforms(second)
	}
	if err := t.readTransformUnit(first, 0); err != nil {
		return err
	}
	return t.readTransformUnit(last, 1)
}

// addTransforms adds the transform blocks without a residual for an area.
//
// Parameters:
//   - r: the area.
func (t *tree) addTransforms(r rectangle) {
	if second, ok := t.divide(&r); ok {
		t.addTransforms(r)
		t.addTransforms(second)
		return
	}
	u := t.addUnit(&r)
	first, end := t.planesOf(t.block.tree)
	for plane := first; plane < end; plane++ {
		t.addTransform(u, r.x, r.y, r.width>>t.shiftX[plane], r.height>>t.shiftY[plane], plane)
	}
}

// planesOf returns the first plane of a tree, and the end.
//
// Parameters:
//   - tree: the type of the tree.
func (t *tree) planesOf(tree uint8) (first, end int) {
	switch tree {
	case treeLuma:
		return planeY, planeCb
	case treeChroma:
		return planeCb, max(t.planes, planeCb)
	}
	return planeY, t.planes
}

// addUnit adds a group of transform blocks.
//
// Parameters:
//   - r: its area.
func (t *tree) addUnit(r *rectangle) *transformUnit {
	n := len(t.transforms)
	if n == cap(t.transforms) {
		t.transforms = slices.Grow(t.transforms, 16)
	}
	t.transforms = t.transforms[:n+1]
	u := &t.transforms[n]
	u.x, u.y, u.width, u.height = r.x, r.y, r.width, r.height
	u.isCoded, u.isJoint, u.count = [3]bool{}, false, 0
	return u
}

// addTransform adds a transform block.
//
// Parameters:
//   - u: the group.
//   - x, y: the position in the luma plane.
//   - width, height: the size in the plane.
//   - plane: the plane.
func (t *tree) addTransform(u *transformUnit, x, y, width, height, plane int) *transformBlock {
	b := &u.blocks[u.count]
	u.count++
	size := width * height
	*b = transformBlock{
		plane: plane, x: x, y: y, width: width, height: height, widthBits: uint(logarithm(width)), heightBits: uint(logarithm(height)),
		coefficients: t.coefficients[t.used : t.used+size : t.used+size],
	}
	t.used += size
	return b
}

// readTransformUnit reads the residual of a group of transform blocks.
//
// Parameters:
//   - r: the area.
//   - part: the number of the part of the coding block.
func (t *tree) readTransformUnit(r rectangle, part int) error {
	b := &t.block
	u := t.addUnit(&r)
	is128 := max(b.width, b.height) > 64
	isDivided := b.parts != partsNone
	isLast := isDivided && part == b.partCount-1
	isEmpty := b.isHalfCoded && (part == 0) == b.isSecond
	hasChroma := b.tree != treeLuma && t.planes > 1 && (!isDivided || isLast)
	chroma := r
	if b.tree == treeSingle && isLast {
		chroma = b.rectangle // The chroma has only one part.
	}
	if hasChroma && !isEmpty {
		u.isCoded[planeCb] = t.flag(contextCodedCb + boolean(b.isDirect[planeCb]))
		context := contextCodedCr + boolean(u.isCoded[planeCb])
		if b.isDirect[planeCb] {
			context = contextCodedCr + 2
		}
		u.isCoded[planeCr] = t.flag(context)
	}
	isChromaCoded := u.isCoded[planeCb] || u.isCoded[planeCr]
	if b.tree != treeChroma {
		u.isCoded[planeY] = t.readLumaFlag(isEmpty, part, isChromaCoded)
		hasDifference := (is128 || u.isCoded[planeY] || isChromaCoded) && t.pps.CUQPDeltaEnabledFlag && !t.hasQuantizer
		if err := t.readQuantizer(r.x, r.y, hasDifference); err != nil {
			return err
		}
		t.addTransform(u, r.x, r.y, r.width, r.height, planeY)
	}
	if b.tree != treeLuma {
		t.readChromaOffsets(is128 || isChromaCoded)
		if hasChroma {
			width, height := chroma.width>>t.shiftX[planeCb], chroma.height>>t.shiftY[planeCb]
			t.addTransform(u, chroma.x, chroma.y, width, height, planeCb)
			t.addTransform(u, chroma.x, chroma.y, width, height, planeCr)
		}
	}
	areBothCoded := u.isCoded[planeCb] && u.isCoded[planeCr]
	if t.JointCbCrEnabledFlag && (areBothCoded || isChromaCoded && b.mode == modeIntra) {
		u.isJoint = t.flag(contextJoint + 2*boolean(u.isCoded[planeCb]) + boolean(u.isCoded[planeCr]) - 1)
	}
	for i := range u.blocks[:u.count] {
		from := &u.blocks[i]
		from.isCoded = u.isCoded[from.plane] && !(from.plane == planeCr && areBothCoded && u.isJoint)
		if from.isCoded {
			from.isDirect = b.isDirect[from.plane]
			isChroma := from.plane != planeY
			if t.TransformSkipEnabledFlag && !from.isDirect && max(from.width, from.height) <= t.mostSkip && !b.isHalfCoded &&
				(isChroma || !isDivided) {
				from.isDirect = t.flag(contextNoTransform + boolean(isChroma))
			}
			t.readResidual(from)
		} else if b.isTransformed {
			clear(from.coefficients)
		}
	}
	return nil
}

// readLumaFlag reads if a group of transform blocks has a residual for luma.
//
// Parameters:
//   - isEmpty: true if this part of the coding block has no residual.
//   - part: the number of the part.
//   - isChromaCoded: true if the group has a residual for chroma.
func (t *tree) readLumaFlag(isEmpty bool, part int, isChromaCoded bool) bool {
	b := &t.block
	isDivided := b.parts != partsNone
	isCoded := false
	if !isEmpty {
		hasFlag := part < b.partCount-1 || !t.noneCoded
		if !isDivided {
			hasFlag = b.mode == modeIntra && !b.isTransformed || isChromaCoded || max(b.width, b.height) > t.mostTransform
		}
		isCoded = true
		if hasFlag {
			context := contextCodedLuma
			if b.isDirect[planeY] {
				context++
			} else if isDivided {
				context += 2 + boolean(t.previousCoded)
			}
			isCoded = t.flag(context)
			t.previousCoded = isCoded
		}
	}
	if isDivided && isCoded {
		t.noneCoded = false
	}
	return isCoded
}

// readChromaOffsets reads the offsets of the quantizers for chroma.
//
// Parameters:
//   - isCoded: true if the block can have the element.
func (t *tree) readChromaOffsets(isCoded bool) {
	if !isCoded || !t.slice.CUChromaQPOffsetEnabledFlag || t.hasChromaOffsets {
		return
	}
	t.hasChromaOffsets = true
	t.blockOffsets = [3]int{}
	if !t.flag(contextChromaOffset) {
		return
	}
	index, list := 0, t.pps.QPOffsetList
	for index < len(list)-1 && t.flag(contextChromaNumber) {
		index++
	}
	if index < len(list) {
		t.blockOffsets = list[index].list()
	}
}

// readQuantizer finds the quantizer of the coding block for luma.
//
// Parameters:
//   - x, y: the position of the transform block.
//   - hasDifference: true if the stream has the difference between the quantizer and its prediction.
func (t *tree) readQuantizer(x, y int, hasDifference bool) error {
	if !t.pps.CUQPDeltaEnabledFlag {
		t.quantizer = t.slice.quantizer
	} else if t.isFirstGroup || t.groupX == x && t.groupY == y {
		t.quantizer = t.predictQuantizer()
		t.isFirstGroup = false
	}
	if hasDifference {
		difference, half := t.entropy.readQuantizer(), t.depthOffset/2
		if difference > 31+half || difference < -(32+half) {
			return invalid("quantizer")
		}
		t.hasQuantizer = true
		if difference != 0 {
			t.quantizer = (t.quantizer+difference+64+2*t.depthOffset)%(64+t.depthOffset) - t.depthOffset
		}
	}
	t.block.quantizers[planeY] = t.quantizer
	return nil
}

// predictQuantizer returns the quantizer of the adjacent blocks.
func (t *tree) predictQuantizer() int {
	at := t.block.y>>t.cellBits*t.cellColumns + t.block.x>>t.cellBits
	x, y := t.groupX-t.blockX, t.groupY-t.blockY // The position in the coding tree block.
	if t.near.above && x == 0 && y == 0 && t.column == t.tileLeft[t.column] {
		return int(t.cells[at-t.cellColumns].quantizer)
	}
	previous := t.quantizer
	if t.isFirstGroup {
		previous = t.slice.quantizer
	}
	left, above := previous, previous
	if t.near.above && y > 0 {
		above = int(t.cells[at-t.cellColumns].quantizer)
	}
	if t.near.left && x > 0 {
		left = int(t.cells[at-1].quantizer)
	}
	return (left + above + 1) >> 1
}

// findChromaQuantizers calculates the quantizers of the coding block for chroma.
func (t *tree) findChromaQuantizers() {
	b := &t.block
	if b.tree == treeLuma || t.planes == 1 {
		return
	}
	luma := t.quantizer
	if b.tree == treeChroma {
		luma = int(t.cells[(b.y+b.height/2)>>t.cellBits*t.cellColumns+(b.x+b.width/2)>>t.cellBits].quantizer)
	}
	luma = min(max(luma+t.depthOffset, 0), mostQuantizer+t.depthOffset)
	for i := range 2 + boolean(t.JointCbCrEnabledFlag) {
		v := int(t.chroma[i][luma]) + t.slice.chromaOffsets[i] + t.blockOffsets[i]
		b.quantizers[i+1] = min(max(v, -t.depthOffset), mostQuantizer) + t.depthOffset
	}
}

// readSecondary reads the number of the secondary transform.
func (t *tree) readSecondary() {
	b := &t.block
	if !t.LFNSTEnabledFlag || b.mode != modeIntra || max(b.width, b.height) > t.mostTransform || !t.allowsSecondary {
		return
	}
	for i := range t.transforms {
		u := &t.transforms[i]
		for j := range u.blocks[:u.count] {
			if from := &u.blocks[j]; u.isCoded[from.plane] && from.isDirect {
				return
			}
		}
	}
	width, height := b.width, b.height
	switch {
	case b.tree == treeChroma:
		width, height = width>>t.shiftX[planeCb], height>>t.shiftY[planeCb]
	case b.parts == partsBeside:
		width /= b.partCount
	case b.parts == partsAbove:
		height /= b.partCount
	}
	least := min(width, height)
	if b.tree != treeChroma && b.isMatrix && least < 16 || least < 4 || b.parts == partsNone && t.onlyFirst {
		return
	}
	if !t.flag(contextSecondary + boolean(b.tree != treeSingle)) {
		return
	}
	b.secondary = 1 + t.symbol(contextSecondary+2)
	b.hasSecondary = [3]bool{b.tree != treeChroma, b.tree == treeChroma, b.tree == treeChroma}
}

// readTransformPair reads the number of the pair of transforms for luma.
func (t *tree) readTransformPair() {
	b := &t.block
	if b.tree == treeChroma || b.secondary != 0 || t.transforms[0].blocks[0].isDirect || max(b.width, b.height) > 32 ||
		b.parts != partsNone || b.isHalfCoded || !t.allowsTransforms || t.onlyFirstLuma {
		return
	}
	if b.mode == modeInter && t.ExplicitMTSInterEnabledFlag || b.mode == modeIntra && t.ExplicitMTSIntraEnabledFlag {
		for b.transform < 4 && t.flag(contextTransform+b.transform) {
			b.transform++
		}
	}
}

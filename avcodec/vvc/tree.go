// The tree of VVC blocks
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

import "github.com/avsuite-go/ffmpeg/avcodec/cabac"

// These are the divisions of a block.
const (
	splitNone       = iota
	splitThreeRows  // The sizes are 1/4, 1/2 and 1/4.
	splitTwoRows    //
	splitThreeSides // The parts are side by side.
	splitTwoSides   //
	splitQuad       // Four parts.
)

// tree reads the blocks of a picture, and makes the samples.
type tree struct {
	*layout
	entropy
	residual residual
	picture  *picture
	slices   []*slice // Those of the picture.
	slice    *slice
	painter  painter

	// These tables apply to the full picture.
	places   [2][]place // For each cell, for luma and chroma.
	cells    []cell
	corners  [2][][3]vector // For each cell: the motion vectors of the corners of its block, for the two lists.
	units    []unit         // For each area of 4x4 samples.
	motion   []motion       // The same, without the refinement in the decoder.
	blocks   []treeBlock
	splits32 [2][]uint8    // The first two divisions of the blocks of 32x32 samples.
	edges    [2][]edgeUnit // For each area of 4x4 samples: the left edges and the upper edges.
	parted64 []bool        // For blocks of 64x64 samples: the luma block at its start has parts.

	// These are the properties of the current coding tree block.
	blockX, blockY                                 int
	column, row                                    int
	tileRight, tileBottom                          int // The limits for the adjacent samples.
	hasLeft, hasAbove, hasAboveRight, hasAboveLeft bool

	// These are the complete units of the coding tree block, for luma and chroma. Each bit is a unit.
	doneRows, doneColumns [2][mostUnits]uint32

	near         neighbors
	block        block
	transforms   []transformUnit // Those of the current block.
	coefficients [3 * mostBlock * mostBlock]int32
	used         int // The number of coefficients that the transform blocks use.
	transform    transformFunc
	turned       [64 * 64]int32 // The result of the first pass of a transform.

	// This is the state of the quantizers.
	isFirstGroup     bool
	quantizer        int
	groupX, groupY   int  // The position of the group of blocks that has the same prediction of the quantizer.
	hasQuantizer     bool // The group already has its difference of the quantizer.
	hasChromaOffsets bool
	blockOffsets     [3]int

	previousCoded bool // The previous part of the block has luma coefficients.
	noneCoded     bool // No part of the block has luma coefficients until now.

	// These conditions select the elements for the secondary transform and for the pair of transforms.
	onlyFirst, allowsSecondary, onlyFirstLuma, allowsTransforms bool

	predictor     predictor
	palette       palette
	paletteReader paletteReader

	history history
	recent  history // The same for blocks that copy a part of the current picture.
}

// prepare allocates the tables for a picture.
//
// Parameters:
//   - l: the layout.
//   - p: the picture.
func (t *tree) prepare(l *layout, p *picture) {
	t.layout, t.picture = l, p
	for i := range t.places {
		t.places[i] = cleared(t.places[i], l.cellColumns*l.cellRows)
		t.corners[i] = cleared(t.corners[i], l.cellColumns*l.cellRows)
		t.edges[i] = cleared(t.edges[i], l.unitColumns*l.unitRows)
		t.splits32[i] = cleared(t.splits32[i], l.columns32*l.rows32)
	}
	t.cells = cleared(t.cells, l.cellColumns*l.cellRows)
	t.units = cleared(t.units, l.unitColumns*l.unitRows)
	t.motion = cleared(t.motion, l.unitColumns*l.unitRows)
	t.blocks = cleared(t.blocks, l.columns*l.rows)
	t.parted64 = cleared(t.parted64, l.columns64*l.rows64)
}

// decodeSlice decodes a slice.
//
// Parameters:
//   - s: the slice.
//   - finish: the function receives the address of each complete coding tree block.
func (t *tree) decodeSlice(s *slice, finish func(address int)) error {
	t.slice = s
	var contexts [contextCount]cabac.Adaptive // The state after the first block of a row.
	var colors predictor
	for i := range s.segments {
		g := &s.segments[i]
		if !t.Open(g.data) {
			return invalid("size of a segment")
		}
		t.predictor.sizes = [3]int{}
		for index := g.start; index < g.end; index++ {
			address := s.addresses[index]
			column, row := address%t.columns, address/t.columns
			isTileStart := column == t.tileLeft[column]
			isNewTile := isTileStart && row == t.tileTop[row]
			if isTileStart {
				t.history.count, t.recent.count = 0, 0
				t.isFirstGroup = isNewTile || index == 0
			}
			switch {
			case index == 0 || isNewTile:
				if index > 0 && len(s.segments) == 1 {
					if _, ok := t.Skip(0); !ok {
						return invalid("size of a tile")
					}
				}
				t.startContexts(s, t.layout)
			case isTileStart && t.EntropyCodingSyncEnabledFlag:
				if len(s.segments) == 1 {
					return unsupported("rows of coding tree blocks without their positions")
				}
				t.contexts = contexts
				t.predictor = colors
				t.startSizes(t.layout)
			}
			if err := t.readTreeBlock(index, column, row); err != nil {
				return err
			}
			if isTileStart && t.EntropyCodingSyncEnabledFlag {
				contexts, colors = t.contexts, t.predictor
			}
			finish(address)
		}
	}
	return nil
}

// readTreeBlock decodes a coding tree block.
//
// Parameters:
//   - index: the number of the block in the slice.
//   - column, row: the position.
func (t *tree) readTreeBlock(index, column, row int) error {
	s := t.slice
	x, y := column<<t.blockBits, row<<t.blockBits
	t.findTreeNeighbors(column, row)
	t.blockOffsets = [3]int{}
	t.readOffsets(column, row)
	t.readFilters(column, row)
	t.painter.startTreeBlock(t)
	var err error
	if s.SliceType == sliceI && t.QTBTTDualTreeIntraFlag {
		err = t.readDualTree(x, y, t.blockSize, 0)
	} else {
		n := node{rectangle: rectangle{x, y, t.blockSize, t.blockSize}, startsGroup: true, startsChromaGroup: true}
		err = t.readNode(&n)
	}
	if err != nil {
		return err
	}
	if column != t.tileEnd(t.tileLeft, column) {
		return nil
	}
	if index == len(s.addresses)-1 || row == t.tileEnd(t.tileTop, row) || t.EntropyCodingSyncEnabledFlag {
		if !t.End() {
			return invalid("end of a segment")
		}
	}
	return nil
}

// tileEnd returns the last column or row of a tile if the position is there. If not, the result is a different position.
//
// Parameters:
//   - starts: the first position of the tile, for each position.
//   - at: the position.
func (t *tree) tileEnd(starts []int, at int) int {
	if starts[at+1] == at+1 {
		return at
	}
	return -1
}

// findTreeNeighbors finds which adjacent coding tree blocks the current one can use.
//
// Parameters:
//   - column, row: the position of the current block.
func (t *tree) findTreeNeighbors(column, row int) {
	t.column, t.row = column, row
	t.blockX, t.blockY = column<<t.blockBits, row<<t.blockBits
	address := row*t.columns + column
	owners := t.picture.owners
	t.tileRight, t.tileBottom = t.width, t.height
	if t.tileLeft[column+1] == column+1 {
		t.tileRight = min(t.blockX+t.blockSize, t.width)
	}
	if t.tileTop[row+1] == row+1 {
		t.tileBottom = min(t.blockY+t.blockSize, t.height)
	}
	t.hasLeft = column > t.tileLeft[column]
	t.hasAbove = row > t.tileTop[row] && owners[address] == owners[address-t.columns]
	t.hasAboveRight = t.hasAbove && t.tileLeft[column] == t.tileLeft[column+1]
	t.hasAboveLeft = t.hasLeft && t.hasAbove
}

// findNeighbors finds which adjacent blocks a coding block can use.
//
// Parameters:
//   - r: the coding block.
func (t *tree) findNeighbors(r *rectangle) neighbors {
	x, y := r.x-t.blockX, r.y-t.blockY
	n := neighbors{left: t.hasLeft || x > 0, above: t.hasAbove || y > 0, aboveLeft: t.hasAboveLeft}
	if x > 0 || y > 0 {
		n.aboveLeft = n.left && n.above
	}
	n.aboveRightSamples = n.above
	if x+r.width == t.blockSize {
		n.aboveRightSamples = t.hasAboveRight && y == 0
	}
	n.aboveRight = n.aboveRightSamples && r.x+r.width < t.tileRight
	return n
}

// readOffsets reads the parameters of the sample adaptive offset.
//
// Parameters:
//   - column, row: the position of the coding tree block.
func (t *tree) readOffsets(column, row int) {
	s := t.slice
	address := row*t.columns + column
	b := &t.blocks[address]
	b.offsets = [3]sampleOffsets{}
	var from *treeBlock
	if s.SAOLumaUsedFlag || s.SAOChromaUsedFlag {
		if t.hasLeft && t.flag(contextOffsetMerge) {
			from = &t.blocks[address-1]
		} else if t.hasAbove && t.flag(contextOffsetMerge) {
			from = &t.blocks[address-t.columns]
		}
	}
	for plane := range t.planes {
		isUsed := s.SAOLumaUsedFlag
		if plane > 0 {
			isUsed = s.SAOChromaUsedFlag
		}
		if !isUsed {
			continue
		}
		o := &b.offsets[plane]
		if from != nil {
			*o = from.offsets[plane]
			if plane == planeCr {
				o.kind = b.offsets[planeCb].kind
			}
			continue
		}
		if plane == planeCr {
			o.kind, o.class = b.offsets[planeCb].kind, b.offsets[planeCb].class
		} else if t.flag(contextOffsetKind) {
			o.kind = offsetBands + uint8(t.Direct())
		}
		if o.kind == offsetNone {
			continue
		}
		for i := range o.offsets {
			o.offsets[i] = int16(t.countOnes(1<<uint(min(t.depth, 10)-5) - 1))
		}
		if o.kind == offsetBands {
			for i, v := range o.offsets {
				if v != 0 {
					o.offsets[i] = int16(t.Sign(int32(v)))
				}
			}
			o.class = uint8(t.number(5))
		} else {
			o.offsets[2], o.offsets[3] = -o.offsets[2], -o.offsets[3]
			if plane != planeCr {
				o.class = uint8(t.number(2))
			}
		}
		for i := range o.offsets {
			o.offsets[i] <<= uint(t.depth - min(t.depth, 10))
		}
	}
}

// readFilters reads the parameters of the adaptive filter.
//
// Parameters:
//   - column, row: the position of the coding tree block.
func (t *tree) readFilters(column, row int) {
	s := t.slice
	address := row*t.columns + column
	b := &t.blocks[address]
	b.isFiltered, b.cross = [3]bool{}, [2]uint8{}
	var none treeBlock
	left, above := &none, &none
	if t.hasLeft {
		left = &t.blocks[address-1]
	}
	if t.hasAbove {
		above = &t.blocks[address-t.columns]
	}
	readFlag := func(plane int) bool {
		b.isFiltered[plane] = t.flag(contextFilter + 3*plane + boolean(left.isFiltered[plane]) + boolean(above.isFiltered[plane]))
		return b.isFiltered[plane]
	}
	if s.ALF.EnabledFlag {
		if readFlag(planeY) {
			if len(s.lumaFilters) > 0 && t.flag(contextFilterSet) {
				b.lumaSet = 16
				if len(s.lumaFilters) > 1 {
					b.lumaSet += t.truncated(len(s.lumaFilters) - 1)
				}
			} else {
				b.lumaSet = t.truncated(15)
			}
		}
		for i, isEnabled := range [2]bool{s.ALF.CbEnabledFlag, s.ALF.CrEnabledFlag} {
			b.alternative[i] = 0
			if isEnabled && readFlag(planeCb+i) {
				for b.alternative[i] < s.chromaFilters.chromaCount-1 && t.flag(contextFilterNumber+i) {
					b.alternative[i]++
				}
			}
		}
	}
	for i, filters := range s.crossFilters {
		if filters != nil {
			context := contextCrossFilter + 3*i + boolean(left.cross[i] != 0) + boolean(above.cross[i] != 0)
			b.cross[i] = uint8(t.afterFlag(context, filters.crossCounts[i]))
		}
	}
}

// node is a part of the tree of blocks.
type node struct {
	rectangle
	startsGroup, startsChromaGroup bool // The node can start a group of blocks with its own quantizer.
	subdivisions                   int
	quadDepth, depth               int // The number of divisions into four parts, and the number of other divisions after them.
	extraDepth                     int
	part                           int // The number of this part of the previous division.
	split                          int // The previous division.
	tree                           uint8
	modes                          int
}

// readDualTree divides a coding tree block until each part has its own trees for luma and chroma.
//
// Parameters:
//   - x, y, size: the block.
//   - depth: the number of divisions.
func (t *tree) readDualTree(x, y, size, depth int) error {
	subdivisions := 2 * depth
	if size <= 64 {
		n := node{rectangle: rectangle{x, y, size, size}, subdivisions: subdivisions, quadDepth: depth, tree: treeLuma, startsGroup: true}
		if err := t.readNode(&n); err != nil {
			return err
		}
		n.tree, n.startsGroup, n.startsChromaGroup = treeChroma, false, true
		return t.readNode(&n)
	}
	t.startGroup(x, y, subdivisions, true, true)
	half := size / 2
	for i := range 4 {
		partX, partY := x+i&1*half, y+i>>1*half
		if partX < t.width && partY < t.height {
			if err := t.readDualTree(partX, partY, half, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// startGroup starts a group of blocks with its own quantizer.
//
// Parameters:
//   - x, y: the position of the group.
//   - subdivisions: the number of divisions before this part of the tree.
//   - luma, chroma: true if a group can start here.
func (t *tree) startGroup(x, y, subdivisions int, luma, chroma bool) {
	if luma && t.pps.CUQPDeltaEnabledFlag && subdivisions <= t.slice.groupDepth {
		t.hasQuantizer = false
		t.groupX, t.groupY = x, y
	}
	if chroma && t.slice.CUChromaQPOffsetEnabledFlag && subdivisions <= t.slice.offsetDepth {
		t.hasChromaOffsets = false
		t.blockOffsets = [3]int{}
	}
}

// allowedSplits tells which divisions are possible.
type allowedSplits struct{ quad, twoSides, twoRows, threeSides, threeRows bool }

// allowSplits finds the possible divisions of a node.
//
// Parameters:
//   - n: the node.
func (t *tree) allowSplits(n *node) allowedSplits {
	a := allowedSplits{true, true, true, true, true}
	noTwo := func() { a.twoSides, a.twoRows = false, false }
	noThree := func() { a.threeSides, a.threeRows = false, false }
	channel := 0
	if n.tree == treeChroma {
		channel = 1
		width := n.width >> t.shiftX[planeCb]
		size := width * n.height >> t.shiftY[planeCb]
		if width == 8 {
			a.threeSides = false
		} else if width <= 4 {
			a.twoSides = a.twoSides && width != 4
			a.quad = false
		}
		if n.modes == onlyIntra {
			a.quad = false
			noTwo()
			noThree()
		}
		if size <= 32 {
			noThree()
			if size <= 16 {
				noTwo()
			}
		}
	}
	limits := &t.slice.limits[channel]
	if n.depth > 0 || n.width <= limits.leastQuad {
		a.quad = false
	}
	if n.modes == onlyInter {
		if n.width*n.height == 32 {
			noTwo()
		} else if n.width*n.height == 64 {
			noThree()
		}
	}
	largest := max(n.width, n.height)
	a.twoSides = a.twoSides && n.width > t.cellSize
	a.threeSides = a.threeSides && n.width > 2*t.cellSize
	a.twoRows = a.twoRows && n.height > t.cellSize
	a.threeRows = a.threeRows && n.height > 2*t.cellSize
	if largest > limits.mostBinary {
		noTwo()
	}
	if largest > min(64, limits.mostTernary) {
		noThree()
	}
	if n.depth >= limits.mostDepth+n.extraDepth {
		noTwo()
		noThree()
	}
	if n.x+n.width > t.width {
		noThree()
		if n.height > 64 {
			a.twoSides = false
		}
		if n.y+n.height <= t.height {
			a.twoRows = false
		} else if n.width > limits.leastQuad {
			noTwo()
		}
	}
	if n.y+n.height > t.height {
		a.twoSides = false
		noThree()
		if n.width > 64 {
			a.twoRows = false
		}
	}
	if n.depth > 0 && n.part == 1 {
		// The same division into three parts has another sequence of divisions.
		a.twoSides = a.twoSides && n.split != splitThreeSides
		a.twoRows = a.twoRows && n.split != splitThreeRows
	}
	if n.width <= 64 && n.height > 64 {
		a.twoSides = false
	}
	if n.width > 64 && n.height <= 64 {
		a.twoRows = false
	}
	return a
}

// nearPlaces returns the coding blocks to the left of a position and above it, or nil if the current block cannot use them.
//
// Parameters:
//   - x, y: the position.
//   - channel: 0 for luma or 1 for chroma.
func (t *tree) nearPlaces(x, y, channel int) (left, above *place) {
	at := y>>t.cellBits*t.cellColumns + x>>t.cellBits
	if t.hasLeft || x > t.blockX {
		left = &t.places[channel][at-1]
	}
	if t.hasAbove || y > t.blockY {
		above = &t.places[channel][at-t.cellColumns]
	}
	return left, above
}

// readSplit reads the division of a node.
//
// Parameters:
//   - n: the node.
func (t *tree) readSplit(n *node) int {
	a := t.allowSplits(n)
	channel := boolean(n.tree == treeChroma)
	left, above := t.nearPlaces(n.x, n.y, channel)
	sides, rows := boolean(a.twoSides)+boolean(a.threeSides), boolean(a.twoRows)+boolean(a.threeRows)
	if n.x+n.width <= t.width && n.y+n.height <= t.height {
		if sides+rows == 0 && !a.quad {
			return splitNone
		}
		context := (sides + rows + 2*boolean(a.quad) - 1) / 2 * 3
		if left != nil && int(left.height) < n.height {
			context++
		}
		if above != nil && int(above.width) < n.width {
			context++
		}
		if !t.flag(contextSplit + context) {
			return splitNone
		}
	}
	isQuad := sides+rows == 0
	if a.quad && !isQuad {
		context := 0
		if n.quadDepth >= 2 {
			context = 3
		}
		if left != nil && int(left.quadDepth) > n.quadDepth {
			context++
		}
		if above != nil && int(above.quadDepth) > n.quadDepth {
			context++
		}
		isQuad = t.flag(contextSplitQuad + context)
	}
	if isQuad {
		return splitQuad
	}
	isVertical := rows == 0
	if rows > 0 && sides > 0 {
		context := 0
		switch {
		case sides > rows:
			context = 4
		case sides < rows:
			context = 3
		case left != nil && above != nil && left.height > 0 && above.width > 0:
			ratioAbove, ratioLeft := n.width/int(above.width), n.height/int(left.height)
			if ratioAbove < ratioLeft {
				context = 1
			} else if ratioAbove > ratioLeft {
				context = 2
			}
		}
		isVertical = t.flag(contextSplitVertical + context)
	}
	hasTwo, hasThree := a.twoRows, a.threeRows
	if isVertical {
		hasTwo, hasThree = a.twoSides, a.threeSides
	}
	if hasTwo && hasThree {
		hasTwo = t.flag(contextSplitBinary + 2*boolean(isVertical) + boolean(n.depth <= 1))
	}
	switch {
	case isVertical && hasTwo:
		return splitTwoSides
	case isVertical:
		return splitThreeSides
	case hasTwo:
		return splitTwoRows
	}
	return splitThreeRows
}

// readModes finds the types of prediction for the parts of a small node. The smallest blocks of chroma would be too small, thus
// the chroma of these parts is in one block.
//
// Parameters:
//   - n: the node.
//   - split: the division of the node.
func (t *tree) readModes(n *node, split int) int {
	isIntra := t.slice.SliceType == sliceI
	if isIntra && t.QTBTTDualTreeIntraFlag || n.modes != allModes || t.planes == 1 || t.shiftX[planeCb] == 0 {
		return n.modes
	}
	size := n.width * n.height
	isThree, isTwo := split == splitThreeRows || split == splitThreeSides, split == splitTwoRows || split == splitTwoSides
	if size == 64 && (split == splitQuad || isThree) || size == 32 && isTwo {
		return onlyIntra
	}
	is420 := t.shiftY[planeCb] == 1
	if is420 && (size == 64 && isTwo || size == 128 && isThree) ||
		n.width == 8 && split == splitTwoSides || n.width == 16 && split == splitThreeSides {
		if isIntra {
			return onlyIntra
		}
		left, above := t.nearPlaces(n.x, n.y, boolean(n.tree == treeChroma))
		isNearIntra := left != nil && left.mode == modeIntra || above != nil && above.mode == modeIntra
		if t.flag(contextNoInter + boolean(isNearIntra)) {
			return onlyIntra
		}
		return onlyInter
	}
	return allModes
}

// readNode decodes a part of the tree of blocks.
//
// Parameters:
//   - n: the node.
func (t *tree) readNode(n *node) error {
	t.startGroup(n.x, n.y, n.subdivisions, n.startsGroup, n.startsChromaGroup)
	split := t.readSplit(n)
	if split == splitNone {
		return t.readBlock(n)
	}
	part := *n
	part.modes = t.readModes(n, split)
	if part.modes == onlyIntra {
		part.tree = treeLuma
	}
	if split != splitQuad && n.x&31 == 0 && n.y&31 == 0 && n.depth <= 1 {
		t.splits32[n.depth][n.y>>5*t.columns32+n.x>>5] = uint8(split)
	}
	if err := t.readParts(&part, split); err != nil {
		return err
	}
	if n.modes == allModes && part.modes == onlyIntra {
		chroma := *n
		chroma.startsGroup, chroma.extraDepth, chroma.part, chroma.split = false, 0, 0, split
		chroma.tree, chroma.modes = treeChroma, part.modes
		return t.readNode(&chroma)
	}
	return nil
}

// readParts decodes the parts of a node.
//
// Parameters:
//   - n: the node, with the properties for the parts.
//   - split: the division.
func (t *tree) readParts(n *node, split int) error {
	all := *n
	n.split = split
	read := func(part, x, y, width, height, subdivisions int) error {
		if x >= t.width || y >= t.height {
			return nil
		}
		p := *n
		p.rectangle, p.part, p.subdivisions = rectangle{x, y, width, height}, part, subdivisions
		return t.readNode(&p)
	}
	halfWidth, halfHeight := all.width/2, all.height/2
	switch split {
	case splitQuad:
		n.quadDepth, n.depth, n.extraDepth = all.quadDepth+1, 0, 0
		for i := range 4 {
			if err := read(i, all.x+i&1*halfWidth, all.y+i>>1*halfHeight, halfWidth, halfHeight, all.subdivisions+2); err != nil {
				return err
			}
		}
		return nil
	case splitTwoSides:
		n.depth++
		n.extraDepth += boolean(all.x+all.width > t.width)
		if err := read(0, all.x, all.y, halfWidth, all.height, all.subdivisions+1); err != nil {
			return err
		}
		return read(1, all.x+halfWidth, all.y, halfWidth, all.height, all.subdivisions+1)
	case splitTwoRows:
		n.depth++
		n.extraDepth += boolean(all.y+all.height > t.height)
		if err := read(0, all.x, all.y, all.width, halfHeight, all.subdivisions+1); err != nil {
			return err
		}
		return read(1, all.x, all.y+halfHeight, all.width, halfHeight, all.subdivisions+1)
	}
	n.depth++
	n.startsGroup = n.startsGroup && all.subdivisions+2 <= t.slice.groupDepth
	n.startsChromaGroup = n.startsChromaGroup && all.subdivisions+2 <= t.slice.offsetDepth
	for i := range 3 {
		start, size, subdivisions := 0, 1, all.subdivisions+2 // In quarters.
		if i == 1 {
			start, size, subdivisions = 1, 2, all.subdivisions+1
		} else if i == 2 {
			start = 3
		}
		var err error
		if split == splitThreeSides {
			err = read(i, all.x+start*all.width/4, all.y, size*all.width/4, all.height, subdivisions)
		} else {
			err = read(i, all.x, all.y+start*all.height/4, all.width, size*all.height/4, subdivisions)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

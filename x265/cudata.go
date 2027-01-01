// The data of the coding units in the x265 encoder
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

// Ported to Go from common/cudata.h and common/cudata.cpp in x265 4.2, commit e444744c.

package x265

// These are the numbers of the arrays in a coding unit that have one value for each unit of 4x4 pixels.
const (
	unitBytes  = 18 // The arrays without a sign.
	unitSigned = 3  // The arrays with a sign.
)

// cuData has the data of a coding unit. The picture has one for each coding tree unit, and the analysis has more
// for the smaller sizes. Each array has one value for each unit of 4x4 pixels, in the z order.
type cuData struct {
	data    *frameData
	slice   *slice
	ctu     *cuData // The coding tree unit in the picture that has this coding unit.
	address int     // The number of the coding tree unit in the picture.
	part    int     // The position of this coding unit in the coding tree unit.
	x, y    int     // The position in the picture, in pixels.
	count   int     // The number of units of 4x4 pixels.
	side    int     // The number of units in a row of the coding tree unit.
	format  int     // The format of the color planes.
	shiftX  int     // The logarithm of the width of a pixel in the color planes.
	shiftY  int

	firstRow, lastRow, lastCTU bool // The position in the slice.
	bufferLimited              bool // The rate buffer changed the quantizer.

	bytes  []uint8 // The arrays without a sign, one after the other.
	signed []int8  // The arrays with a sign, one after the other.

	qp            []int8
	ref           [2][]int8 // The index of the reference in each list, or -1.
	log2Size      []uint8
	lumaMode      []uint8
	bypass        []uint8
	depth         []uint8
	predMode      []uint8
	shape         []uint8
	merge         []uint8
	interDir      []uint8 // Bit 0 is for list 0, and bit 1 is for list 1.
	mvpIndex      [2][]uint8
	tuDepth       []uint8
	transformSkip [3][]uint8
	cbf           [3][]uint8 // One bit for each depth of the transform.
	chromaMode    []uint8

	mv     [2][]vector
	mvd    [2][]vector // The difference between a vector and its prediction.
	coeffs [3][]int16

	aboveLeft, aboveRight, above, left *cuData // The adjacent coding tree units, or nil.

	meanQP   float64
	acNormal [3]uint64 // The factors for the cost with a model of the visible structure.
	dcNormal [3]uint64
	tuDepths [maxGeometries]int8 // The depth of the transforms for each position in the coding tree unit, or -1.
}

// newCUData returns coding units of one size.
//
// Parameters:
//   - n: The number of coding units.
//   - depth: The number of times that the coding tree unit is divided.
//   - p: The settings.
func newCUData(n, depth int, p *Parameters) []cuData {
	count, format := p.partitions>>(depth*2), p.ColorSpace
	size := p.MaxCUSize >> depth
	luma, chroma := size*size, 0
	if format != chroma400 {
		chroma = luma >> (chromaShiftX(format) + chromaShiftY(format))
	}
	bytes, signed := make([]uint8, n*count*unitBytes), make([]int8, n*count*unitSigned)
	vectors, coeffs := make([]vector, n*count*4), make([]int16, n*(luma+2*chroma))
	list := make([]cuData, n)
	for i := range list {
		c := &list[i]
		c.count, c.side, c.format = count, 1<<p.unitDepth, format
		c.shiftX, c.shiftY = chromaShiftX(format), chromaShiftY(format)
		c.bytes, bytes = bytes[:count*unitBytes:count*unitBytes], bytes[count*unitBytes:]
		c.signed, signed = signed[:count*unitSigned:count*unitSigned], signed[count*unitSigned:]
		// The arrays from "depth" to the last array of "cbf" start with zeros.
		for k, array := range []*[]uint8{
			&c.log2Size, &c.lumaMode, &c.bypass, &c.chromaMode, &c.depth, &c.predMode, &c.shape, &c.merge, &c.interDir,
			&c.mvpIndex[0], &c.mvpIndex[1], &c.tuDepth, &c.transformSkip[0], &c.transformSkip[1], &c.transformSkip[2],
			&c.cbf[0], &c.cbf[1], &c.cbf[2],
		} {
			*array = c.bytes[k*count : (k+1)*count : (k+1)*count]
		}
		for k, array := range []*[]int8{&c.qp, &c.ref[0], &c.ref[1]} {
			*array = c.signed[k*count : (k+1)*count : (k+1)*count]
		}
		for k, array := range []*[]vector{&c.mv[0], &c.mv[1], &c.mvd[0], &c.mvd[1]} {
			*array = vectors[k*count : (k+1)*count : (k+1)*count]
		}
		vectors = vectors[4*count:]
		for plane, size := range [3]int{luma, chroma, chroma} {
			c.coeffs[plane], coeffs = coeffs[:size:size], coeffs[size:]
		}
	}
	return list
}

// initCTU sets the start values of a coding tree unit in the picture.
//
// Parameters:
//   - d: The data of the picture.
//   - address: The number of the coding tree unit in the picture.
//   - qp: The quantizer.
//   - firstRow, lastRow, lastCTU: The position in the slice.
func (c *cuData) initCTU(d *frameData, address, qp int, firstRow, lastRow, lastCTU bool) {
	c.data, c.slice, c.ctu, c.address, c.part = d, d.slice, c, address, 0
	width, p := c.slice.sps.cusInWidth, d.params
	column := address % width
	c.x, c.y = column<<p.log2CUSize, (address/width)<<p.log2CUSize
	c.firstRow, c.lastRow, c.lastCTU = firstRow, lastRow, lastCTU
	c.reset(qp, p.log2CUSize, 0)
	for i := range c.tuDepths {
		c.tuDepths[i] = -1
	}
	c.bufferLimited = false
	c.left, c.above, c.aboveLeft, c.aboveRight = nil, nil, nil, nil
	if column > 0 {
		c.left = &d.ctus[address-1]
	}
	if address >= width && !firstRow {
		c.above = &d.ctus[address-width]
		if c.left != nil {
			c.aboveLeft = &d.ctus[address-width-1]
		}
		if column < width-1 {
			c.aboveRight = &d.ctus[address-width+1]
		}
	}
}

// reset sets the start values of all arrays.
//
// Parameters:
//   - qp: The quantizer.
//   - log2Size: The logarithm of the size of the coding unit.
//   - depth: The number of times that the coding tree unit is divided.
func (c *cuData) reset(qp, log2Size, depth int) {
	fill(c.qp, int8(qp))
	fill(c.signed[c.count:], -1)
	fill(c.log2Size, uint8(log2Size))
	fill(c.lumaMode, modeUnset)
	fill(c.bypass, uint8(toInt(c.data.params.Lossless)))
	fill(c.chromaMode, modeUnset)
	fill(c.depth, uint8(depth))
	clear(c.bytes[5*c.count:])
}

// place copies the position and the adjacent units from the coding tree unit.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position in the coding tree unit.
func (c *cuData) place(ctu *cuData, g *geometry) {
	c.data, c.slice, c.ctu, c.address, c.part = ctu.data, ctu.slice, ctu.ctu, ctu.address, g.part
	c.x, c.y = ctu.ctu.x+int(zscanToX[g.part]), ctu.ctu.y+int(zscanToY[g.part])
	c.left, c.above, c.aboveLeft, c.aboveRight = ctu.left, ctu.above, ctu.aboveLeft, ctu.aboveRight
	c.firstRow, c.lastRow, c.lastCTU = ctu.firstRow, ctu.lastRow, ctu.lastCTU
}

// initSub sets the start values of a coding unit for the analysis.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position in the coding tree unit.
//   - qp: The quantizer.
func (c *cuData) initSub(ctu *cuData, g *geometry, qp int) {
	c.place(ctu, g)
	c.acNormal, c.dcNormal = ctu.acNormal, ctu.dcNormal
	c.reset(qp, g.log2Size, g.depth)
}

// copyUnits copies all arrays and the coefficients from one coding unit to a different one.
//
// Parameters:
//   - from: The source.
//   - at: The position of the first unit in the source.
//   - to: The position of the first unit in this coding unit.
//   - n: The number of units.
func (c *cuData) copyUnits(from *cuData, at, to, n int) {
	for k := range unitBytes {
		copy(c.bytes[k*c.count+to:][:n], from.bytes[k*from.count+at:][:n])
	}
	for k := range unitSigned {
		copy(c.signed[k*c.count+to:][:n], from.signed[k*from.count+at:][:n])
	}
	for list := range c.mv {
		copy(c.mv[list][to:][:n], from.mv[list][at:][:n])
		copy(c.mvd[list][to:][:n], from.mvd[list][at:][:n])
	}
}

// copyCoeffs copies the coefficients from one coding unit to a different one.
//
// Parameters:
//   - from, at, to, n: Refer to copyUnits.
func (c *cuData) copyCoeffs(from *cuData, at, to, n int) {
	const shift = 2 * log2UnitSize
	copy(c.coeffs[0][to<<shift:][:n<<shift], from.coeffs[0][at<<shift:])
	if c.format != chroma400 {
		chroma := c.shiftX + c.shiftY
		for plane := 1; plane < 3; plane++ {
			copy(c.coeffs[plane][to<<shift>>chroma:][:n<<shift>>chroma], from.coeffs[plane][at<<shift>>chroma:])
		}
	}
}

// copyPart copies the result for one of the four parts to this coding unit.
//
// Parameters:
//   - sub: The result for the part.
//   - g: The position of the part.
//   - index: The number of the part.
func (c *cuData) copyPart(sub *cuData, g *geometry, index int) {
	c.firstRow, c.lastCTU = sub.firstRow, sub.lastCTU
	c.copyUnits(sub, 0, g.partitions*index, g.partitions)
	c.copyCoeffs(sub, 0, g.partitions*index, g.partitions)
}

// setEmptyPart sets the size of a part that is out of the picture.
//
// Parameters:
//   - g: The position of the part.
//   - index: The number of the part.
func (c *cuData) setEmptyPart(g *geometry, index int) {
	at := g.partitions * index
	fill(c.depth[at:at+g.partitions], uint8(g.depth))
	fill(c.log2Size[at:at+g.partitions], uint8(g.log2Size))
}

// initLossless copies a coding unit and selects the mode without loss.
//
// Parameters:
//   - from: The source.
//   - g: The position in the coding tree unit.
func (c *cuData) initLossless(from *cuData, g *geometry) {
	c.place(from, g)
	c.copyUnits(from, 0, 0, c.count)
	fill(c.bypass, 1)
	fill(c.predMode, from.predMode[0]&(modeIntra|modeInter))
	c.clearResidual()
	if c.format != chroma400 {
		fill(c.chromaMode, modeUnset)
	}
}

// clearResidual removes the data of the transforms.
func (c *cuData) clearResidual() {
	clear(c.bytes[11*c.count:])
}

// copyToPicture copies the result to the coding tree unit in the picture.
func (c *cuData) copyToPicture() {
	c.ctu.copyUnits(c, 0, c.part, c.count)
	c.ctu.copyCoeffs(c, 0, c.part, c.count)
}

// copyFromPicture copies the predictions of a coding unit from the coding tree unit. The residual is empty.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position in the coding tree unit.
func (c *cuData) copyFromPicture(ctu *cuData, g *geometry) {
	c.place(ctu, g)
	c.copyUnits(ctu, c.part, 0, c.count)
	fill(c.predMode, ctu.predMode[c.part]&(modeIntra|modeInter))
	c.clearResidual()
}

// updatePicture copies the values that the code of the residual can change to the coding tree unit in the picture.
func (c *cuData) updatePicture() {
	ctu, at, n := c.ctu, c.part, c.count
	copy(ctu.qp[at:][:n], c.qp)
	copy(ctu.predMode[at:][:n], c.predMode)
	copy(ctu.chromaMode[at:][:n], c.chromaMode)
	for k := 11; k < unitBytes; k++ {
		copy(ctu.bytes[k*ctu.count+at:][:n], c.bytes[k*n:][:n])
	}
	ctu.copyCoeffs(c, 0, at, n)
}

// setCBF sets the flags for the coefficients of a part.
//
// Parameters:
//   - value: The flags.
//   - plane: The number of the plane.
//   - part: The position of the part.
//   - depth: The depth of the part in the coding tree unit.
func (c *cuData) setCBF(value uint8, plane, part, depth int) {
	fill(c.cbf[plane][part:part+c.data.params.partitions>>(depth*2)], value)
}

// units returns the part of an array for a depth.
//
// Parameters:
//   - array: The array.
//   - part: The position of the part.
//   - depth: The depth of the part in the coding tree unit.
func (c *cuData) units(array []uint8, part, depth int) []uint8 {
	return array[part : part+c.data.params.partitions>>(depth*2)]
}

// clearCBF removes the flags for the coefficients of all planes.
func (c *cuData) clearCBF() { clear(c.bytes[15*c.count:]) }

// hasCBF returns 1 if a part has coefficients at a depth of the transform.
//
// Parameters:
//   - part: The position of the part.
//   - plane: The number of the plane.
//   - depth: The depth of the transform.
func (c *cuData) hasCBF(part, plane, depth int) int { return int(c.cbf[plane][part]>>depth) & 1 }

// hasRootCBF returns true if a coding unit has coefficients in a plane.
//
// Parameters:
//   - part: The position of the coding unit.
func (c *cuData) hasRootCBF(part int) bool {
	return c.cbf[0][part]|c.cbf[1][part]|c.cbf[2][part] != 0
}

// isIntra returns true if a part has a prediction from the same picture.
//
// Parameters:
//   - part: The position of the part.
func (c *cuData) isIntra(part int) bool { return c.predMode[part] == modeIntra }

// isInter returns true if a part has a prediction from other pictures.
//
// Parameters:
//   - part: The position of the part.
func (c *cuData) isInter(part int) bool { return c.predMode[part]&modeInter != 0 }

// isSkipped returns true if a part has the mode "skip".
//
// Parameters:
//   - part: The position of the part.
func (c *cuData) isSkipped(part int) bool { return c.predMode[part] == modeSkip }

// isBipredRestricted returns true if the prediction units are too small for predictions from two lists.
func (c *cuData) isBipredRestricted() bool { return c.log2Size[0] == 3 && c.shape[0] != size2Nx2N }

// partsInter returns the number of prediction units.
//
// Parameters:
//   - part: The position of the coding unit.
func (c *cuData) partsInter(part int) int { return partCounts[c.shape[part]] }

// partOffset returns the position of a prediction unit in a coding unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
//   - part: The position of the coding unit.
func (c *cuData) partOffset(pu, part int) int {
	return partOffsets[c.shape[part]][pu] << ((c.data.params.unitDepth - int(c.depth[part])) * 2) >> 4
}

// partSize returns the position and the size of a prediction unit.
//
// Parameters:
//   - pu: The number of the prediction unit.
func (c *cuData) partSize(pu int) (part, width, height int) {
	size := 1 << c.log2Size[0]
	fraction := partSizes[c.shape[0]][pu][0]
	return partOffsets[c.shape[0]][pu] * c.count >> 4, (fraction >> 4) * size >> 2, (fraction & 15) * size >> 2
}

// run is a range of units, in parts of 1/16 of the coding unit.
type run struct{ at, count int }

// partRuns has the ranges of the units for each shape and prediction unit, relative to the first unit.
var partRuns = [8][4][]run{
	size2Nx2N: {{{0, 16}}},
	size2NxN:  {{{0, 8}}, {{0, 8}}},
	sizeNx2N:  {{{0, 4}, {8, 4}}, {{0, 4}, {8, 4}}},
	sizeNxN:   {{{0, 4}}, {{0, 4}}, {{0, 4}}, {{0, 4}}},
	size2NxnU: {{{0, 2}, {4, 2}}, {{0, 2}, {4, 10}}},
	size2NxnD: {{{0, 10}, {12, 2}}, {{0, 2}, {4, 2}}},
	sizenLx2N: {{{0, 1}, {2, 1}, {8, 1}, {10, 1}}, {{0, 1}, {2, 5}, {8, 1}, {10, 5}}},
	sizenRx2N: {{{0, 5}, {6, 1}, {8, 5}, {14, 1}}, {{0, 1}, {2, 1}, {8, 1}, {10, 1}}},
}

// setPart sets the values of an array for one prediction unit.
//
// Parameters:
//   - c: The coding unit.
//   - array: The array.
//   - value: The value.
//   - part: The position of the prediction unit.
//   - pu: The number of the prediction unit.
func setPart[T any](c *cuData, array []T, value T, part, pu int) {
	for _, r := range partRuns[c.shape[part]][pu] {
		at := part + r.at*c.count>>4
		fill(array[at:at+r.count*c.count>>4], value)
	}
}

// bestReferences returns a bit for each reference of a part. The bits for list 1 start at bit 16.
//
// Parameters:
//   - part: The position of the part.
func (c *cuData) bestReferences(part int) uint32 {
	dir, mask := uint32(c.interDir[part]), uint32(0)
	if dir&1 != 0 {
		mask |= 1 << uint(c.ref[0][part])
	}
	if dir&2 != 0 {
		mask |= 1 << uint(c.ref[1][part]+16)
	}
	return mask
}

// setQPUntilCoded sets the quantizer of the coding units before the first one that has coefficients.
// It returns true if it found a coding unit with coefficients.
//
// Parameters:
//   - qp: The quantizer.
//   - part: The position of the first coding unit.
//   - depth: The depth of the part.
func (c *cuData) setQPUntilCoded(qp int8, part, depth int) bool {
	count := c.data.params.partitions >> (depth * 2)
	if int(c.depth[part]) > depth {
		for i := range 4 {
			if c.setQPUntilCoded(qp, part+i*count>>2, depth+1) {
				return true
			}
		}
		return false
	}
	if c.hasRootCBF(part) {
		return true
	}
	fill(c.qp[part:part+count], qp)
	return false
}

// coefficientOrder has the order of the coefficients of a transform and the first context for their flags.
type coefficientOrder struct {
	scan      []uint16
	groups    []uint16
	kind      int // Refer to scanDiagonal.
	firstFlag int
}

// orderOf selects the order of the coefficients of a transform.
//
// Parameters:
//   - part: The position of the transform.
//   - log2Size: The logarithm of the size of the transform.
//   - luma: True for the plane of the brightness.
func (c *cuData) orderOf(part, log2Size int, luma bool) coefficientOrder {
	kind := scanDiagonal
	if c.isIntra(part) && (log2Size <= 3-c.shiftX || luma && log2Size == 3) {
		mode := c.lumaMode[part]
		if !luma {
			mode = c.chromaMode[part]
			if mode == modeFromLuma {
				if c.format != chroma444 {
					part &= 0xFC
				}
				mode = c.lumaMode[part]
				if c.format == chroma422 {
					mode = chroma422Angles[mode]
				}
			}
		}
		if mode >= 22 && mode <= 30 {
			kind = scanHorizontal
		} else if mode >= 6 && mode <= 14 {
			kind = scanVertical
		}
	}
	first := 0
	switch {
	case log2Size == 2:
	case log2Size == 3 && kind != scanDiagonal && luma:
		first = 15
	case log2Size == 3:
		first = 9
	case luma:
		first = 21
	default:
		first = 12
	}
	return coefficientOrder{scanOrders[kind][log2Size-2], scanGroupOrders[kind][log2Size-2], kind, first}
}

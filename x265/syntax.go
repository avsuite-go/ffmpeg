// The symbols of the coding units in the x265 encoder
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

// Ported to Go from encoder/entropy.cpp in x265 4.2, commit e444744c.

package x265

const (
	deltaQPLimit = 5 // The largest part of a change of the quantizer that uses contexts.
	unitShift    = 2 * log2UnitSize
)

// encodeCTU writes a coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - list: The positions of the coding units.
func (e *entropyCoder) encodeCTU(c *cuData, list *geometryList) {
	needQP := c.slice.pps.deltaQP
	e.encodeCU(c, list, &list[0], 0, 0, &needQP)
}

// encodeCU writes a coding unit and the coding units in it.
//
// Parameters:
//   - c, list: Refer to encodeCTU.
//   - g: The position of the coding unit.
//   - part: The position in the order of the units.
//   - depth: The depth of the coding unit.
//   - needQP: True if the stream does not have the quantizer of the current group.
func (e *entropyCoder) encodeCU(c *cuData, list *geometryList, g *geometry, part, depth int, needQP *bool) {
	pps := c.slice.pps
	mandatory := g.flags&geometrySplitMandatory != 0
	if !mandatory && g.flags&geometryLeaf == 0 {
		e.codeSplit(c, part, depth)
	}
	if mandatory || depth < int(c.depth[part]) && depth < c.data.params.cuDepth {
		if depth == pps.maxDeltaQPDepth && pps.deltaQP {
			*needQP = true
		}
		for i := range 4 {
			if child := list.part(g, i); !mandatory || child.flags&geometryPresent != 0 {
				e.encodeCU(c, list, child, part+i*g.partitions>>2, depth+1, needQP)
			}
		}
		return
	}
	if depth <= pps.maxDeltaQPDepth && pps.deltaQP {
		*needQP = true
	}
	if pps.bypass {
		e.code(uint32(c.bypass[part]), contextBypass)
	}
	if !c.slice.isIntra() {
		e.codeSkip(c, part)
		if c.isSkipped(part) {
			e.codeMergeIndex(c, part)
			e.finishCU(c, part, depth, *needQP)
			return
		}
		e.codePredMode(c, part)
	}
	e.codeShape(c, part, depth)
	e.codePrediction(c, part)
	low, high := c.transformRange(part, c.isIntra(part))
	e.codeResidual(c, part, needQP, low, high)
	e.finishCU(c, part, depth, *needQP)
}

// finishCU writes the end of a coding unit. It also sets the quantizer of a coding unit without coefficients.
//
// Parameters:
//   - c, part, depth: Refer to encodeCU.
//   - needQP: True if the stream does not have the quantizer of the coding unit.
func (e *entropyCoder) finishCU(c *cuData, part, depth int, needQP bool) {
	s, p := c.slice, c.data.params
	size := 1 << c.log2Size[part]
	right, bottom := c.x+int(zscanToX[part])+size, c.y+int(zscanToY[part])+size
	if s.pps.deltaQP {
		qp := c.qp[part]
		if needQP {
			qp = int8(c.predictedQP(part))
		}
		fill(c.qp[part:part+p.partitions>>(depth*2)], qp)
	}
	mask := p.MaxCUSize - 1
	if (right&mask == 0 || right == s.sps.width) && (bottom&mask == 0 || bottom == s.sps.height) {
		last := c.lastCTU || c.address*p.partitions+part+p.partitions>>(depth<<1) == s.endAddress
		if !last {
			e.terminate(0)
		}
		if e.out == nil {
			e.resetBits()
		}
	}
}

// codeSplit writes the flag that divides a coding unit.
//
// Parameters:
//   - c, part, depth: Refer to encodeCU.
func (e *entropyCoder) codeSplit(c *cuData, part, depth int) {
	e.codeFlag(int(c.depth[part]) > depth, contextSplit+c.splitContext(part, depth))
}

// codeSkip writes the flag for the mode "skip".
//
// Parameters:
//   - c: The coding unit.
//   - part: The position in the coding unit.
func (e *entropyCoder) codeSkip(c *cuData, part int) {
	e.codeFlag(c.isSkipped(part), contextSkip+c.skipContext(part))
}

// codePredMode writes the type of the prediction.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codePredMode(c *cuData, part int) {
	e.codeFlag(c.isIntra(part), contextPredMode)
}

// interModeBits returns the number of bits for the type and the shape of a prediction from other pictures.
//
// Parameters:
//   - c: The coding unit.
//   - depth: The depth of the coding unit.
func (e *entropyCoder) interModeBits(c *cuData, depth int) int {
	n := e.bitsOf(0, contextSkip+c.skipContext(0)) + e.bitsOf(0, contextPredMode)
	shape := c.shape[0]
	across, symmetric := false, uint8(size2NxN)
	switch shape {
	case size2Nx2N:
		return n + e.bitsOf(1, contextShape)
	case sizeNx2N, sizenLx2N, sizenRx2N:
		across, symmetric = true, sizeNx2N
	}
	n += e.bitsOf(0, contextShape) + e.bitsOf(uint32(toInt(!across)), contextShape+1)
	if across && depth == c.data.params.cuDepth && c.log2Size[0] != 3 {
		n += e.bitsOf(1, contextShape+2)
	}
	if c.slice.sps.maxAMPDepth > depth {
		n += e.bitsOf(uint32(toInt(shape == symmetric)), contextShape+3) + toInt(shape != symmetric)
	}
	return n
}

// intraModeBits returns the number of bits for the type of a prediction from the same picture.
//
// Parameters:
//   - c: The coding unit.
func (e *entropyCoder) intraModeBits(c *cuData) int {
	return e.bitsOf(0, contextSkip+c.skipContext(0)) + e.bitsOf(1, contextPredMode)
}

// codeShape writes the shape of the prediction units.
//
// Parameters:
//   - c, part, depth: Refer to encodeCU.
func (e *entropyCoder) codeShape(c *cuData, part, depth int) {
	shape, smallest := c.shape[part], depth == c.data.params.cuDepth
	if c.isIntra(part) {
		if smallest {
			e.codeFlag(shape == size2Nx2N, contextShape)
		}
		return
	}
	e.codeFlag(shape == size2Nx2N, contextShape)
	across, symmetric := false, uint8(size2NxN)
	switch shape {
	case size2Nx2N:
		return
	case sizeNx2N, sizenLx2N, sizenRx2N:
		across, symmetric = true, sizeNx2N
	}
	e.codeFlag(!across, contextShape+1)
	if across && smallest && c.log2Size[part] != 3 {
		e.code(1, contextShape+2)
	}
	if c.slice.sps.maxAMPDepth > depth {
		e.codeFlag(shape == symmetric, contextShape+3)
		if shape != symmetric {
			e.codeEqual(uint32(toInt(shape == size2NxnD || shape == sizenRx2N)), 1)
		}
	}
}

// codePrediction writes the modes or the vectors of a coding unit.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codePrediction(c *cuData, part int) {
	if !c.isIntra(part) {
		e.codeInter(c, part)
		return
	}
	e.codeLumaModes(c, part, true)
	if c.format == chroma400 {
		return
	}
	e.codeChromaMode(c, part)
	if c.format == chroma444 && c.shape[part] != size2Nx2N {
		step := 1 << ((c.log2Size[part] - 1 - log2UnitSize) * 2)
		for i := 1; i < 4; i++ {
			e.codeChromaMode(c, part+i*step)
		}
	}
}

// codeInter writes the vectors of all prediction units.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codeInter(c *cuData, part int) {
	for pu := range c.partsInter(part) {
		at := part + c.partOffset(pu, part)
		e.code(uint32(c.merge[at]), contextMerge)
		if c.merge[at] != 0 {
			e.codeMergeIndex(c, at)
			continue
		}
		if c.slice.isB() {
			e.codeDirection(c, at)
		}
		for list := range 2 {
			if c.interDir[at]>>list&1 != 0 {
				e.codeReference(c, at, list)
				e.codeVector(c.mvd[list][at])
				e.code(uint32(c.mvpIndex[list][at]), contextVectorIndex)
			}
		}
	}
}

// codeUnary writes the last part of a small number. Each bit has equal probabilities.
//
// Parameters:
//   - v: The number, which is not 0.
//   - limit: The largest number that is possible.
func (e *entropyCoder) codeUnary(v, limit uint32) {
	last := uint32(toInt(v == limit))
	e.codeEqual((1<<v-2)>>last, int(v-last))
}

// codeMergeIndex writes the number of the candidate that gives the motion.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codeMergeIndex(c *cuData, part int) {
	if limit := uint32(c.slice.mergeLimit); limit > 1 {
		index := uint32(c.mvpIndex[0][part])
		e.codeFlag(index != 0, contextMergeIndex)
		if index != 0 {
			e.codeUnary(index, limit-1)
		}
	}
}

// codeLumaModes writes the modes for the prediction of the brightness.
//
// Parameters:
//   - c, part: Refer to codeSkip.
//   - all: True to write the modes of all prediction units.
func (e *entropyCoder) codeLumaModes(c *cuData, part int, all bool) {
	count, step := 1, 1<<((c.log2Size[part]-1-log2UnitSize)*2)
	if all && c.shape[part] != size2Nx2N {
		count = 4
	}
	var modes [4]int
	var predicted [4][3]int
	var index [4]int
	for i := range count {
		at := part + i*step
		modes[i], index[i] = int(c.lumaMode[at]), -1
		predicted[i], _ = c.predictedModes(at)
		for k, mode := range predicted[i] {
			if mode == modes[i] {
				index[i] = k
			}
		}
		e.codeFlag(index[i] >= 0, contextLumaMode)
	}
	for i := range count {
		if index[i] >= 0 {
			more := toInt(index[i] != 0)
			e.codeEqual(uint32(index[i]+more), 1+more)
			continue
		}
		mode := modes[i]
		for _, p := range predicted[i] {
			if modes[i] > p {
				mode--
			}
		}
		e.codeEqual(uint32(mode), 5)
	}
}

// codeChromaMode writes the mode for the prediction of the color planes.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codeChromaMode(c *cuData, part int) {
	mode := int(c.chromaMode[part])
	e.codeFlag(mode != modeFromLuma, contextChromaMode)
	if mode != modeFromLuma {
		list := c.chromaModeList(part)
		for i, other := range list[:chromaModes-1] {
			if mode == other {
				mode = i
				break
			}
		}
		e.codeEqual(uint32(mode), 2)
	}
}

// codeDirection writes the lists that a prediction unit uses.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codeDirection(c *cuData, part int) {
	direction := uint32(c.interDir[part]) - 1
	if c.shape[part] == size2Nx2N || c.log2Size[part] != 3 {
		e.codeFlag(direction == 2, contextDirection+int(c.depth[part]))
	}
	if direction < 2 {
		e.code(direction, contextDirection+4)
	}
}

// codeReference writes the number of the reference picture.
//
// Parameters:
//   - c, part: Refer to codeSkip.
//   - list: The number of the list.
func (e *entropyCoder) codeReference(c *cuData, part, list int) {
	limit := uint32(c.slice.count[list]) - 1
	if limit == 0 {
		return
	}
	ref := uint32(c.ref[list][part])
	e.codeFlag(ref > 0, contextReference)
	if ref > 0 && limit > 1 {
		e.codeFlag(ref > 1, contextReference+1)
		if ref > 1 {
			e.codeUnary(ref-1, limit-1)
		}
	}
}

// codeVector writes the difference between a vector and its prediction.
//
// Parameters:
//   - d: The difference.
func (e *entropyCoder) codeVector(d vector) {
	x, y := uint32(abs(d.x)), uint32(abs(d.y))
	e.codeFlag(x != 0, contextVector)
	e.codeFlag(y != 0, contextVector)
	if x != 0 {
		e.codeFlag(x > 1, contextVector+1)
	}
	if y != 0 {
		e.codeFlag(y > 1, contextVector+1)
	}
	if x != 0 {
		if x > 1 {
			e.codeGolomb(x-2, 1)
		}
		e.codeEqual(uint32(toInt(d.x < 0)), 1)
	}
	if y != 0 {
		if y > 1 {
			e.codeGolomb(y-2, 1)
		}
		e.codeEqual(uint32(toInt(d.y < 0)), 1)
	}
}

// codeGolomb writes a number with an exp-Golomb code. Each bit has equal probabilities.
//
// Parameters:
//   - v: The number.
//   - n: The number of bits of the smallest numbers.
func (e *entropyCoder) codeGolomb(v uint32, n int) {
	prefix, count := uint32(0), 0
	for v >= 1<<n {
		prefix = prefix*2 + 1
		count++
		v -= 1 << n
		n++
	}
	e.codeEqual((prefix*2)<<n|v, count+1+n)
}

// codeDeltaQP writes the difference between the quantizer and its prediction.
//
// Parameters:
//   - c, part: Refer to codeSkip.
func (e *entropyCoder) codeDeltaQP(c *cuData, part int) {
	offset := 6 * (c.data.params.BitDepth - 8)
	delta := int(c.qp[part]) - c.predictedQP(part)
	delta = (delta+78+offset+offset/2)%(52+offset) - 26 - offset/2
	size := abs(delta)
	short := min(size, deltaQPLimit)
	e.codeFlag(short != 0, contextDeltaQP)
	if short == 0 {
		return
	}
	for range short - 1 {
		e.code(1, contextDeltaQP+1)
	}
	if short < deltaQPLimit {
		e.code(0, contextDeltaQP+1)
	} else {
		e.codeGolomb(uint32(size-deltaQPLimit), 0)
	}
	e.codeEqual(uint32(toInt(delta < 0)), 1)
}

// codeChromaCBF writes the flags for the coefficients of a color plane.
//
// Parameters:
//   - c, part: Refer to codeSkip.
//   - plane: The number of the plane.
//   - depth: The depth of the transform.
//   - lowest: True if the transform is not divided.
func (e *entropyCoder) codeChromaCBF(c *cuData, part, plane, depth int, lowest bool) {
	context, log2Size := contextCBF+2+depth, int(c.log2Size[part])-depth
	small := log2Size-c.shiftX <= 2
	if !lowest && small {
		depth++ // A transform that cannot be divided uses the flag of the larger transform.
	}
	if c.format == chroma422 && (lowest || small) {
		half := 1 << ((log2Size-log2UnitSize)*2 - 1)
		e.code(uint32(c.hasCBF(part, plane, depth+1)), context)
		e.code(uint32(c.hasCBF(part+half, plane, depth+1)), context)
		return
	}
	e.code(uint32(c.hasCBF(part, plane, depth)), context)
}

// codeLumaCBF writes the flag for the coefficients of the brightness.
//
// Parameters:
//   - flag: The flag.
//   - depth: The depth of the transform.
func (e *entropyCoder) codeLumaCBF(flag uint32, depth int) {
	e.code(flag, contextCBF+toInt(depth == 0))
}

// codeResidual writes the transforms of a coding unit.
//
// Parameters:
//   - c, part: Refer to codeSkip.
//   - needQP: True if the stream does not have the quantizer of the current group.
//   - low, high: The logarithms of the smallest and the largest transform.
func (e *entropyCoder) codeResidual(c *cuData, part int, needQP *bool, low, high int) {
	if !c.isIntra(part) {
		root := c.hasRootCBF(part)
		if c.merge[part] == 0 || c.shape[part] != size2Nx2N {
			e.codeFlag(root, contextRootCBF)
		}
		if !root {
			return
		}
	}
	e.codeTransform(c, part, 0, int(c.log2Size[part]), needQP, low, high)
}

// codeTransform writes a transform and the transforms in it.
//
// Parameters:
//   - c, part, needQP, low, high: Refer to codeResidual.
//   - depth: The depth of the transform.
//   - log2Size: The logarithm of the size of the transform.
func (e *entropyCoder) codeTransform(c *cuData, part, depth, log2Size int, needQP *bool, low, high int) {
	divided, shape := int(c.tuDepth[part]) > depth, c.shape[part]
	switch {
	case c.isIntra(part) && shape != size2Nx2N && log2Size == 3,
		c.isInter(part) && shape != size2Nx2N && depth == 0 && c.slice.sps.interDepth == 1,
		log2Size > high, log2Size == c.slice.sps.log2MinTUSize, log2Size == low:
		// The stream does not have the flag, because the decoder knows it.
	default:
		e.codeFlag(divided, contextTransform+5-log2Size)
	}
	color := c.format != chroma400
	small := log2Size-c.shiftX < 2
	if color && (depth == 0 || !small) {
		parent := part & (0xFF << ((log2Size + 1 - log2UnitSize) * 2))
		for plane := 1; plane < 3; plane++ {
			if depth == 0 || c.hasCBF(parent, plane, depth-1) != 0 {
				e.codeChromaCBF(c, part, plane, depth, !divided)
			}
		}
	}
	if divided {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		for i := range 4 {
			e.codeTransform(c, part+i*step, depth+1, log2Size-1, needQP, low, high)
		}
		return
	}
	chroma := part // The position of the transforms for the colors.
	flags := [3]int{c.hasCBF(part, 0, depth)}
	if color {
		if small {
			chroma &= 0xFC
		}
		flags[1], flags[2] = c.hasCBF(chroma, 1, depth), c.hasCBF(chroma, 2, depth)
	}
	if c.isIntra(chroma) || depth != 0 || color && flags[1]|flags[2] != 0 {
		e.codeLumaCBF(uint32(flags[0]), depth)
	}
	if flags[0]|flags[1]|flags[2] == 0 {
		return
	}
	if c.slice.pps.deltaQP && *needQP {
		e.codeDeltaQP(c, part&(0xFF<<((c.log2Size[part]-log2UnitSize)*2)))
		*needQP = false
	}
	if flags[0] != 0 {
		e.codeCoefficients(c, c.coeffs[0][part<<unitShift:], part, log2Size, 0)
	}
	if flags[1]|flags[2] == 0 || small && part&3 != 3 {
		return
	}
	log2Chroma, units := log2Size-c.shiftX, 1<<((log2Size-log2UnitSize)*2)
	if small {
		log2Chroma, units = 2, 4
	}
	first := chroma << (unitShift - c.shiftX - c.shiftY)
	halves := 1 + toInt(c.format == chroma422)
	for plane := 1; plane < 3; plane++ {
		for half := range halves {
			at := chroma + half*units/2
			if c.hasCBF(at, plane, depth+halves-1) != 0 {
				e.codeCoefficients(c, c.coeffs[plane][first+half<<(2*log2Chroma):], at, log2Chroma, plane)
			}
		}
	}
}

// codeSAO writes the parameters of the filter "sample adaptive offset" for one plane.
//
// Parameters:
//   - s: The parameters.
//   - plane: The number of the plane.
//   - depth: The number of bits of a pixel.
func (e *entropyCoder) codeSAO(s *saoUnit, plane, depth int) {
	if plane != 2 {
		e.codeFlag(s.kind >= 0, contextSAOType)
		if s.kind >= 0 {
			e.codeEqual(uint32(toInt(s.kind < saoBand)), 1)
		}
	}
	if s.kind < 0 {
		return
	}
	limit := 1<<min(depth-5, 5) - 1
	if s.kind == saoBand {
		for _, v := range s.offsets {
			e.codeOffset(abs(v), limit)
		}
		for _, v := range s.offsets {
			if v != 0 {
				e.codeEqual(uint32(toInt(v < 0)), 1)
			}
		}
		e.codeEqual(uint32(s.band), 5)
		return
	}
	for i, v := range s.offsets {
		if i > 1 {
			v = -v
		}
		e.codeOffset(v, limit)
	}
	if plane != 2 {
		e.codeEqual(uint32(s.kind), 2)
	}
}

// codeOffset writes the size of an offset.
//
// Parameters:
//   - v: The size.
//   - limit: The largest size that is possible.
func (e *entropyCoder) codeOffset(v, limit int) {
	e.codeEqual(uint32(toInt(v != 0)), 1)
	if v != 0 {
		more := toInt(limit > v)
		e.codeEqual((1<<(v-1)-1)<<more, v-1+more)
	}
}

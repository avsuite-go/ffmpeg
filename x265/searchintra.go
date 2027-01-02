// The evaluation of the predictions from the same picture in the x265 encoder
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

// Ported to Go from encoder/search.cpp in x265 4.2, commit e444744c.

package x265

const log2SkipSize = 2 // The largest block that can omit the transform has 4 pixels on each side.

// writeIntraHeader writes the mode of a coding unit before the first transform of the brightness.
//
// Parameters:
//   - c: The coding unit.
//   - g: The position of the coding unit.
//   - depth: The depth of the transform.
//   - part: The position of the transform in the coding unit.
func (s *searcher[P]) writeIntraHeader(c *cuData, g *geometry, depth, part int) {
	if part == 0 {
		if !s.slice.isIntra() {
			s.writeBypass(c)
			s.coder.codeSkip(c, 0)
			s.coder.codePredMode(c, 0)
		}
		s.coder.codeShape(c, 0, g.depth)
	}
	quarter := g.partitions >> 2
	switch {
	case c.shape[0] == size2Nx2N:
		if part == 0 {
			s.coder.codeLumaModes(c, 0, false)
		}
	case depth == 0:
		for i := range 4 {
			s.coder.codeLumaModes(c, i*quarter, false)
		}
	case part&(quarter-1) == 0:
		s.coder.codeLumaModes(c, part, false)
	}
}

// setTransform sets the depth of a transform of the brightness and removes its flag for the omission of the transform.
//
// Parameters:
//   - c: The coding unit.
//   - part: The position of the transform in the coding unit.
//   - depth: The depth of the transform.
//   - fullDepth: The depth of the transform in the coding tree unit.
func setTransform(c *cuData, part, depth, fullDepth int) {
	fill(c.units(c.transformSkip[0], part, fullDepth), 0)
	fill(c.units(c.tuDepth, part, fullDepth), uint8(depth))
}

// predictBlock makes the prediction of a block of the brightness from the same picture.
//
// Parameters:
//   - c: The coding unit.
//   - b: The blocks.
//   - depth: The depth of the transform.
func (s *searcher[P]) predictBlock(c *cuData, b *transformBlock[P], depth int) {
	var near intraNeighbors
	mode := int(c.lumaMode[b.part])
	findNeighbors(c, b.part, depth, true, &near)
	s.prepareLuma(c, b.part, &near, mode)
	s.predictLuma(mode, b.prediction, b.stride, 1<<b.log2Size)
}

// encodeIntraLuma finds the best transforms for a prediction of the brightness.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - depth: The depth of the transform.
//   - part: The position of the transform in the coding unit.
//   - split: True if the encoder can divide the transform when that is not necessary.
//   - out: The function adds the costs to this value.
//   - low, high: The logarithms of the smallest and the largest transform.
func (s *searcher[P]) encodeIntraLuma(m *mode[P], g *geometry, depth, part int, split bool, out *transformCost, low, high int) {
	c, e, fullDepth, log2Size := m.cu, &s.coder, g.depth+depth, g.log2Size-depth
	whole := log2Size <= high
	divide := log2Size > low && (split || !whole)
	if s.params.RDPenalty == 2 && !s.slice.isIntra() && log2Size == 5 && low <= 4 {
		whole, divide = false, true
	}
	full, flag, size := transformCost{rate: maxCost}, uint8(0), 1<<log2Size
	layer, states := &s.layers[log2Size-2], &s.layers[fullDepth]
	recon, stride := layer.recon.from(0, part), layer.recon.size
	if whole {
		if divide {
			states.root.load(e)
		}
		b := s.transformBlock(m, g.depth, 0, part, log2Size)
		s.predictBlock(c, &b, depth)
		setTransform(c, part, depth, fullDepth)
		if s.params.RDOQ != 0 {
			e.estimateCosts(log2Size, true)
		}
		levels := layer.levels[0][part<<unitShift:]
		count := s.reconstruct(c, &b, levels, recon, stride, false)
		coded := toInt(count != 0)
		flag = uint8(coded << depth)
		c.setCBF(flag, 0, part, fullDepth)
		full.distortion = fastest[P]().sse(recon, stride, b.source, b.stride, size, size)
		e.resetBits()
		s.writeIntraHeader(c, g, depth, part)
		if log2Size != low {
			e.code(0, contextTransform+5-log2Size)
		}
		e.codeLumaCBF(uint32(coded), depth)
		if coded != 0 {
			e.codeCoefficients(c, levels, part, log2Size, 0)
		}
		full.bits = s.bits()
		if s.params.RDPenalty != 0 && log2Size == 5 && !s.slice.isIntra() {
			full.bits *= 4
		}
		full.energy = s.energyChange(c, b.source, b.stride, recon, stride, log2Size, 0, part)
		full.rate = s.rates.total(full.distortion, full.bits, full.energy)
	}
	if divide {
		if whole {
			states.test.load(e)
			e.load(&states.root)
		}
		cost := s.encodeIntraParts(m, g, depth, part, split, low, high)
		if whole && log2Size != low {
			e.resetBits()
			e.code(1, contextTransform+5-log2Size)
			cost.bits += s.bits()
			cost.rate = s.rates.total(cost.distortion, cost.bits, cost.energy)
		}
		if cost.rate < full.rate {
			out.add(&cost)
			return
		}
		e.load(&states.test)
		setTransform(c, part, depth, fullDepth)
		c.setCBF(flag, 0, part, fullDepth)
	}
	s.showRecon(c, 0, part, size, recon, stride)
	out.add(&full)
}

// encodeIntraParts divides a transform of the brightness and encodes the four parts. It returns the costs.
//
// Parameters:
//   - m, g, depth, part, split, low, high: Refer to encodeIntraLuma.
func (s *searcher[P]) encodeIntraParts(m *mode[P], g *geometry, depth, part int, split bool, low, high int) (cost transformCost) {
	c, log2Size := m.cu, g.log2Size-depth-1
	skip := s.slice.pps.transformSkip && log2Size <= log2SkipSize && c.bypass[0] == 0
	if s.params.TransformSkipFast && c.shape[0] == size2Nx2N {
		skip = false
	}
	step, flags := 1<<((log2Size-log2UnitSize)*2), 0
	for i := range 4 {
		at := part + i*step
		if skip {
			s.encodeIntraSmall(m, g, depth+1, at, &cost)
		} else {
			s.encodeIntraLuma(m, g, depth+1, at, split, &cost, low, high)
		}
		flags |= c.hasCBF(at, 0, depth+1)
	}
	c.cbf[0][part] |= uint8(flags << depth)
	return cost
}

// encodeIntraSmall encodes a small block of the brightness with and without a transform, and selects the better result.
//
// Parameters:
//   - m, g, depth, part, out: Refer to encodeIntraLuma.
func (s *searcher[P]) encodeIntraSmall(m *mode[P], g *geometry, depth, part int, out *transformCost) {
	c, e, fullDepth, log2Size := m.cu, &s.coder, g.depth+depth, g.log2Size-depth
	size, best, omitted, flag := 1<<log2Size, transformCost{rate: maxCost}, false, uint8(0)
	layer, states := &s.layers[log2Size-2], &s.layers[fullDepth]
	recon, stride := layer.recon.from(0, part), layer.recon.size
	levels := layer.levels[0][part<<unitShift:]
	b := s.transformBlock(m, g.depth, 0, part, log2Size)
	s.predictBlock(c, &b, depth)
	fill(c.units(c.tuDepth, part, fullDepth), uint8(depth))
	states.root.load(e)
	if s.params.RDOQ != 0 {
		e.estimateCosts(log2Size, true)
	}
	tested := false // True if the block without a transform has coefficients.
	for _, skip := range [2]bool{false, true} {
		to, toStride, toLevels := recon, stride, levels
		if skip {
			to, toStride, toLevels = s.skipRecon[:], size, s.skipLevels[:]
		}
		count := s.reconstruct(c, &b, toLevels, to, toStride, skip)
		if skip && count == 0 {
			break
		}
		tested = skip
		coded := toInt(count != 0)
		cost := transformCost{distortion: fastest[P]().sse(to, toStride, b.source, b.stride, size, size)}
		fill(c.units(c.transformSkip[0], part, fullDepth), uint8(toInt(skip)))
		c.setCBF(uint8(coded<<depth), 0, part, fullDepth)
		if skip {
			e.load(&states.root)
		}
		e.resetBits()
		s.writeIntraHeader(c, g, depth, part)
		e.code(0, contextTransform+5-log2Size)
		e.codeLumaCBF(uint32(coded), depth)
		if coded != 0 {
			e.codeCoefficients(c, toLevels, part, log2Size, 0)
		}
		cost.bits = s.bits()
		if !skip {
			states.temp.load(e)
		}
		cost.energy = s.energyChange(c, b.source, b.stride, to, toStride, log2Size, 0, part)
		cost.rate = s.rates.total(cost.distortion, cost.bits, cost.energy)
		if cost.rate < best.rate {
			best, omitted, flag = cost, skip, uint8(coded<<depth)
		}
	}
	if omitted {
		copy(levels[:size*size], s.skipLevels[:])
		copyBlock(recon, stride, s.skipRecon[:], size, size, size)
	} else if tested {
		fill(c.units(c.transformSkip[0], part, fullDepth), 0)
		c.setCBF(flag, 0, part, fullDepth)
		e.load(&states.temp)
	}
	s.showRecon(c, 0, part, size, recon, stride)
	out.add(&best)
}

// quantIntraLuma encodes the brightness of a coding unit with the smallest possible number of transforms. It does not
// calculate the costs, and it writes the decoded pixels to the picture.
//
// Parameters:
//   - m, g, depth, part, low, high: Refer to encodeIntraLuma.
func (s *searcher[P]) quantIntraLuma(m *mode[P], g *geometry, depth, part, low, high int) {
	c, fullDepth, log2Size := m.cu, g.depth+depth, g.log2Size-depth
	if log2Size > high || s.params.RDPenalty == 2 && log2Size == 5 && low <= 4 {
		step, flags := 1<<((log2Size-1-log2UnitSize)*2), 0
		for i := range 4 {
			s.quantIntraLuma(m, g, depth+1, part+i*step, low, high)
			flags |= c.hasCBF(part+i*step, 0, depth+1)
		}
		c.cbf[0][part] |= uint8(flags << depth)
		return
	}
	b := s.transformBlock(m, g.depth, 0, part, log2Size)
	s.predictBlock(c, &b, depth)
	fill(c.units(c.tuDepth, part, fullDepth), uint8(depth))
	to := &s.recon.planes[0]
	count := s.reconstruct(c, &b, c.coeffs[0][part<<unitShift:], to.pix[s.reconAt(c, 0, part):], to.stride, false)
	c.setCBF(uint8(toInt(count != 0)<<depth), 0, part, fullDepth)
}

// takeIntraLuma copies the coefficients and the decoded pixels of the selected transforms to the mode.
//
// Parameters:
//   - m, depth, part: Refer to encodeIntraLuma.
func (s *searcher[P]) takeIntraLuma(m *mode[P], depth, part int) {
	c := m.cu
	log2Size := int(c.log2Size[0]) - depth
	if depth != int(c.tuDepth[part]) {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		for i := range 4 {
			s.takeIntraLuma(m, depth+1, part+i*step)
		}
		return
	}
	layer, size, at := &s.layers[log2Size-2], 1<<log2Size, part<<unitShift
	copy(c.coeffs[0][at:at+size*size], layer.levels[0][at:])
	copyBlock(m.recon.from(0, part), m.recon.size, layer.recon.from(0, part), layer.recon.size, size, size)
}

// spreadFlags changes the flags of two blocks of a 4:2:2 picture to the flags of a transform with two parts.
//
// Parameters:
//   - flags: The flags of the two blocks.
func spreadFlags(flags *[2]uint8) {
	both := flags[0] | flags[1]
	flags[0], flags[1] = flags[0]<<1|both, flags[1]<<1|both
}

// spreadCBF moves the flags of two blocks in a color plane of a 4:2:2 picture to the next depth, and sets the flag for the
// two blocks.
//
// Parameters:
//   - c: The coding unit.
//   - plane: The number of the plane.
//   - depth: The depth of the transform.
//   - part: The position of the transform in the coding unit.
func spreadCBF(c *cuData, plane, depth, part int) {
	log2Size := max(int(c.log2Size[0])-depth, 3)
	half := 1 << ((log2Size-log2UnitSize)*2 - 1)
	flags := [2]uint8{uint8(c.hasCBF(part, plane, depth)), uint8(c.hasCBF(part+half, plane, depth))}
	spreadFlags(&flags)
	for i, f := range flags {
		fill(c.cbf[plane][part+i*half:][:half], f<<depth)
	}
}

// chromaTransform is the position and the size of a transform of the color planes.
type chromaTransform struct {
	log2Size int
	depth    int // The depth that selects the adjacent samples.
	sections int // A 4:2:2 picture has two square transforms, one below the other.
	units    int // The number of units of 4x4 pixels in each section.
}

// chromaTransformOf returns the transform of the color planes for a transform of the brightness. The result is false if the
// transform for a different position has the colors.
//
// Parameters:
//   - c: The coding unit.
//   - g: The position of the coding unit.
//   - depth: The depth of the transform of the brightness.
//   - part: The position of the transform in the coding unit.
func chromaTransformOf(c *cuData, g *geometry, depth, part int) (t chromaTransform, ok bool) {
	t = chromaTransform{log2Size: g.log2Size - depth - c.shiftX, depth: depth, sections: 1}
	ok = c.format != chroma400
	if t.log2Size < 2 {
		// Four small transforms of the brightness share one transform of the colors.
		t.log2Size, t.depth = 2, depth-1
		ok = ok && part&3 == 0
	}
	if c.format == chroma422 {
		t.sections = 2
	}
	t.units = g.partitions >> (t.depth * 2) / t.sections
	return t, ok
}

// chromaLevelAt returns the position of a transform in the coefficients of a color plane.
//
// Parameters:
//   - part: The position of the transform in the coding unit.
func (c *cuData) chromaLevelAt(part int) int { return part << (unitShift - c.shiftX - c.shiftY) }

// chromaModeOf returns the mode for the prediction of a color plane, without the value modeFromLuma.
//
// Parameters:
//   - part: The position in the coding unit.
func (c *cuData) chromaModeOf(part int) int {
	mode := c.chromaMode[part]
	if mode == modeFromLuma {
		if c.format != chroma444 {
			part = 0
		}
		mode = c.lumaMode[part]
	}
	if c.format == chroma422 {
		mode = chroma422Angles[mode]
	}
	return int(mode)
}

// forChromaBlocks makes the prediction of each block in the color planes for one transform of the brightness, and calls a
// function for the block.
//
// Parameters:
//   - m, g, depth, part: Refer to encodeIntraLuma.
//   - t: The transform of the color planes.
//   - encode: The function.
func (s *searcher[P]) forChromaBlocks(m *mode[P], g *geometry, depth, part int, t *chromaTransform, encode func(b *transformBlock[P])) {
	c := m.cu
	for i := range t.sections {
		at := part + i*t.units
		var near intraNeighbors
		findNeighbors(c, at, t.depth, false, &near)
		for plane := 1; plane < 3; plane++ {
			b := &s.intraChroma
			*b = s.transformBlock(m, g.depth, plane, at, t.log2Size)
			s.prepareChroma(c, at, &near, plane)
			s.predictChroma(c.chromaModeOf(at), b.prediction, b.stride, 1<<t.log2Size, c.format == chroma444)
			encode(b)
		}
	}
	if t.sections == 2 {
		spreadCBF(c, 1, depth, part)
		spreadCBF(c, 2, depth, part)
	}
}

// forChromaParts calls a function for the four parts of a divided transform of the color planes, and sets the flags for the
// coefficients of the full transform.
//
// Parameters:
//   - c: The coding unit.
//   - depth, part: Refer to encodeIntraLuma.
//   - encode: The function. Its parameter is the position of the part.
func forChromaParts(c *cuData, depth, part int, encode func(part int)) {
	step := 1 << ((int(c.log2Size[0]) - depth - 1 - log2UnitSize) * 2)
	var flags [3]int
	for i := range 4 {
		at := part + i*step
		encode(at)
		flags[1] |= c.hasCBF(at, 1, depth+1)
		flags[2] |= c.hasCBF(at, 2, depth+1)
	}
	c.cbf[1][part] |= uint8(flags[1] << depth)
	c.cbf[2][part] |= uint8(flags[2] << depth)
}

// encodeIntraChroma encodes the color planes with the transforms that the brightness has.
//
// Parameters:
//   - m, g, depth, part, out: Refer to encodeIntraLuma.
func (s *searcher[P]) encodeIntraChroma(m *mode[P], g *geometry, depth, part int, out *transformCost) {
	c := m.cu
	if depth < int(c.tuDepth[part]) {
		forChromaParts(c, depth, part, func(part int) { s.encodeIntraChroma(m, g, depth+1, part, out) })
		return
	}
	t, ok := chromaTransformOf(c, g, depth, part)
	if !ok {
		return
	}
	if s.params.RDOQ != 0 {
		s.coder.estimateCosts(t.log2Size, false)
	}
	log2Size := g.log2Size - depth
	layer, size := &s.layers[log2Size-2], 1<<t.log2Size
	skip := s.slice.pps.transformSkip && t.log2Size <= log2SkipSize && c.bypass[0] == 0
	if s.params.TransformSkipFast && (log2Size > log2SkipSize || c.transformSkip[0][part] == 0) {
		skip = false
	}
	if skip {
		states := &s.layers[g.depth+depth]
		states.root.load(&s.coder)
		s.forChromaBlocks(m, g, depth, part, &t, func(b *transformBlock[P]) { s.encodeIntraSmallChroma(m, g, depth, &t, b, out) })
		s.coder.load(&states.root)
		return
	}
	s.forChromaBlocks(m, g, depth, part, &t, func(b *transformBlock[P]) {
		recon, stride := layer.recon.from(b.plane, b.part), layer.recon.strides[b.plane]
		fill(c.transformSkip[b.plane][b.part:][:t.units], 0)
		count := s.reconstruct(c, b, layer.levels[b.plane][c.chromaLevelAt(b.part):], recon, stride, false)
		fill(c.cbf[b.plane][b.part:][:t.units], uint8(toInt(count != 0)<<depth))
		out.distortion += s.rates.scaleChroma(b.plane, fastest[P]().sse(recon, stride, b.source, b.stride, size, size))
		out.energy += s.energyChange(c, b.source, b.stride, recon, stride, t.log2Size, b.plane, b.part)
		s.showRecon(c, b.plane, b.part, size, recon, stride)
	})
}

// encodeIntraSmallChroma encodes a small block of a color plane with and without a transform, and selects the better result.
//
// Parameters:
//   - m, g, depth, out: Refer to encodeIntraLuma.
//   - t: The transform of the color planes.
//   - b: The blocks.
func (s *searcher[P]) encodeIntraSmallChroma(m *mode[P], g *geometry, depth int, t *chromaTransform, b *transformBlock[P], out *transformCost) {
	c, e, plane, part := m.cu, &s.coder, b.plane, b.part
	size, layer, states := 1<<t.log2Size, &s.layers[g.log2Size-depth-2], &s.layers[g.depth+depth]
	recon, stride := layer.recon.from(plane, part), layer.recon.strides[plane]
	levels := layer.levels[plane][c.chromaLevelAt(part):]
	flags, omissions := c.cbf[plane][part:][:t.units], c.transformSkip[plane][part:][:t.units]
	best, omitted, flag := transformCost{rate: maxCost}, false, uint8(0)
	for _, skip := range [2]bool{false, true} {
		to, toStride, toLevels := recon, stride, levels
		if skip {
			to, toStride, toLevels = s.skipRecon[:], size, s.skipLevels[:]
		}
		count := s.reconstruct(c, b, toLevels, to, toStride, skip)
		if skip && count == 0 {
			break
		}
		coded := uint8(toInt(count != 0) << depth)
		fill(flags, coded)
		cost := transformCost{distortion: s.rates.scaleChroma(plane, fastest[P]().sse(to, toStride, b.source, b.stride, size, size))}
		fill(omissions, uint8(toInt(skip)))
		if count != 0 {
			e.load(&states.root)
			e.resetBits()
			e.codeCoefficients(c, toLevels, part, t.log2Size, plane)
			cost.bits = s.bits()
		}
		// The original encoder always uses the block with a transform for this value.
		cost.energy = s.energyChange(c, b.source, b.stride, recon, stride, t.log2Size, plane, part)
		cost.rate = s.rates.total(cost.distortion, cost.bits, cost.energy)
		if cost.rate < best.rate {
			best, omitted, flag = cost, skip, coded
		}
	}
	if omitted {
		copy(levels[:size*size], s.skipLevels[:])
		copyBlock(recon, stride, s.skipRecon[:], size, size, size)
	}
	fill(flags, flag)
	fill(omissions, uint8(toInt(omitted)))
	s.showRecon(c, plane, part, size, recon, stride)
	out.distortion += best.distortion
	out.energy += best.energy
}

// quantIntraChroma encodes the color planes with the transforms that the brightness has. It does not calculate the costs,
// and it writes the decoded pixels to the picture.
//
// Parameters:
//   - m, g, depth, part: Refer to encodeIntraLuma.
func (s *searcher[P]) quantIntraChroma(m *mode[P], g *geometry, depth, part int) {
	c := m.cu
	if depth < int(c.tuDepth[part]) {
		forChromaParts(c, depth, part, func(part int) { s.quantIntraChroma(m, g, depth+1, part) })
		return
	}
	t, ok := chromaTransformOf(c, g, depth, part)
	if !ok {
		return
	}
	s.forChromaBlocks(m, g, depth, part, &t, func(b *transformBlock[P]) {
		to := &s.recon.planes[b.plane]
		count := s.reconstruct(c, b, c.coeffs[b.plane][c.chromaLevelAt(b.part):], to.pix[s.reconAt(c, b.plane, b.part):], to.stride, false)
		fill(c.cbf[b.plane][b.part:][:t.units], uint8(toInt(count != 0)<<depth))
	})
}

// takeIntraChroma copies the coefficients and the decoded pixels of the color planes to the mode.
//
// Parameters:
//   - m, depth, part: Refer to encodeIntraLuma.
func (s *searcher[P]) takeIntraChroma(m *mode[P], depth, part int) {
	c := m.cu
	lumaDepth, log2Size := int(c.tuDepth[part]), int(c.log2Size[0])-depth
	log2Chroma := log2Size - c.shiftX
	if lumaDepth != depth && log2Chroma != 2 {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		for i := range 4 {
			s.takeIntraChroma(m, depth+1, part+i*step)
		}
		return
	}
	layer := &s.layers[log2Size-2-(lumaDepth-depth)]
	at, count := c.chromaLevelAt(part), 1<<(log2Chroma*2+toInt(c.format == chroma422))
	for plane := 1; plane < 3; plane++ {
		copy(c.coeffs[plane][at:at+count], layer.levels[plane][at:])
	}
	copyPlanes(m.recon, part, layer.recon, part, 1<<log2Size, 1, 3)
}

// writeChromaFlags writes the flags for the coefficients of the color planes.
//
// Parameters:
//   - c: The coding unit.
//   - depth, part: Refer to encodeIntraLuma.
func (s *searcher[P]) writeChromaFlags(c *cuData, depth, part int) {
	divided, log2Size := depth < int(c.tuDepth[part]), int(c.log2Size[0])-depth
	s.writeChromaCBF(c, depth, part, log2Size, divided)
	if divided {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		for i := range 4 {
			s.writeChromaFlags(c, depth+1, part+i*step)
		}
	}
}

// writeChromaCBF writes the flags for the coefficients of the color planes for one transform.
//
// Parameters:
//   - c: The coding unit.
//   - depth, part: Refer to encodeIntraLuma.
//   - log2Size: The logarithm of the size of the transform.
//   - divided: True if the transform is divided.
func (s *searcher[P]) writeChromaCBF(c *cuData, depth, part, log2Size int, divided bool) {
	if log2Size-c.shiftX < 2 {
		return
	}
	parent := part & (0xFF << ((log2Size + 1 - log2UnitSize) * 2))
	for plane := 1; plane < 3; plane++ {
		if depth == 0 || c.hasCBF(parent, plane, depth-1) != 0 {
			s.coder.codeChromaCBF(c, part, plane, depth, !divided)
		}
	}
}

// writeChromaLevels writes the coefficients of a color plane.
//
// Parameters:
//   - c: The coding unit.
//   - depth, part: Refer to encodeIntraLuma.
//   - plane: The number of the plane.
func (s *searcher[P]) writeChromaLevels(c *cuData, depth, part, plane int) {
	if c.hasCBF(part, plane, depth) == 0 {
		return
	}
	log2Size := int(c.log2Size[0]) - depth
	if depth < int(c.tuDepth[part]) {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		for i := range 4 {
			s.writeChromaLevels(c, depth+1, part+i*step, plane)
		}
		return
	}
	log2Chroma := log2Size - c.shiftX
	if log2Chroma < 2 {
		if part&3 != 0 {
			return
		}
		log2Chroma = 2
	}
	levels := s.layers[log2Size-2].levels[plane][c.chromaLevelAt(part):]
	if c.format != chroma422 {
		s.coder.codeCoefficients(c, levels, part, log2Chroma, plane)
		return
	}
	units := 2 << ((log2Chroma - log2UnitSize) * 2)
	for i := range 2 {
		if at := part + i*units; c.hasCBF(at, plane, depth+1) != 0 {
			s.coder.codeCoefficients(c, levels[i<<(2*log2Chroma):], at, log2Chroma, plane)
		}
	}
}

// finishIntra calculates the cost of a mode with a prediction from the same picture, after the evaluation of the transforms.
//
// Parameters:
//   - m, g, low, high: Refer to encodeIntraLuma.
func (s *searcher[P]) finishIntra(m *mode[P], g *geometry, low, high int) {
	c, e := m.cu, &s.coder
	m.distortion = m.lumaDistortion + m.chromaDistortion
	e.resetBits()
	s.writeBypass(c)
	skipBits := uint32(0)
	if !s.slice.isIntra() {
		e.codeSkip(c, 0)
		skipBits = s.bits()
		e.codePredMode(c, 0)
	}
	e.codeShape(c, 0, g.depth)
	e.codePrediction(c, 0)
	m.vectorBits = s.bits() - skipBits
	needQP := s.slice.pps.deltaQP
	e.codeResidual(c, 0, &needQP, low, high)
	m.contexts.load(e)
	m.bits = s.bits()
	m.coefficientBits = m.bits - m.vectorBits - skipBits
	m.energy = s.energyChange(c, m.source.planes[0], m.source.size, m.recon.planes[0], m.recon.size, g.log2Size, 0, 0)
	m.residualEnergy = lumaError(m.source, m.prediction)
	s.updateCost(m)
	s.checkDeltaQP(m, g)
}

// checkIntra finds the best modes for a coding unit with a prediction from the same picture, and calculates the cost.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - shape: The shape of the prediction units.
func (s *searcher[P]) checkIntra(m *mode[P], g *geometry, shape int) {
	c := m.cu
	fill(c.shape, uint8(shape))
	fill(c.predMode, modeIntra)
	low, high := c.transformRange(0, true)
	m.modeCosts = modeCosts{}
	m.lumaDistortion = s.selectLumaModes(m, g, low, high)
	if c.format != chroma400 {
		m.chromaDistortion = s.selectChromaModes(m, g)
	}
	s.finishIntra(m, g, low, high)
}

// encodeIntraInInter encodes a coding unit in a P frame or a B frame after checkIntraInInter selected the mode of the
// brightness. It also selects the mode of the color planes.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) encodeIntraInInter(m *mode[P], g *geometry) {
	low, high := m.cu.transformRange(0, true)
	s.coder.load(&s.layers[g.depth].current)
	var cost transformCost
	s.encodeIntraLuma(m, g, 0, 0, false, &cost, low, high)
	s.takeIntraLuma(m, 0, 0)
	m.lumaDistortion, m.chromaDistortion = cost.distortion, 0
	if m.cu.format != chroma400 {
		m.chromaDistortion = s.selectChromaModes(m, g)
	}
	s.finishIntra(m, g, low, high)
}

// lumaModeBits returns the number of bits for each mode of the brightness.
//
// Parameters:
//   - c: The coding unit.
//   - g: The position of the coding unit.
//   - part: The position of the prediction unit.
//
// The function also returns the most probable mode.
func (s *searcher[P]) lumaModeBits(c *cuData, g *geometry, part int) (bits [intraModes]uint32, first int) {
	s.coder.loadLumaMode(&s.layers[g.depth].current)
	predicted, _ := c.predictedModes(part)
	fill(bits[:], uint32(s.coder.bitsOf(0, contextLumaMode)+5))
	probable := uint32(s.coder.bitsOf(1, contextLumaMode))
	bits[predicted[1]], bits[predicted[2]] = probable+2, probable+2
	bits[predicted[0]] = probable + 1
	return bits, predicted[0]
}

// checkIntraInInter selects the mode of the brightness from the transformed differences. It does not keep the prediction.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) checkIntraInInter(m *mode[P], g *geometry) {
	c := m.cu
	fill(c.shape, size2Nx2N)
	fill(c.predMode, modeIntra)
	var near intraNeighbors
	findNeighbors(c, 0, 0, true, &near)
	s.prepareLuma(c, 0, &near, -1)
	source, stride, size, shift := m.source.planes[0], m.source.size, 1<<g.log2Size, 0
	if size > maxTUSize {
		shrinkBlock(s.scaled[:], source, stride)
		shrinkEdges(s.edge[1][1:], s.edge[0][1:])
		copy(s.edge[0][1:], s.edge[1][1:129])
		s.edge[1][0] = s.edge[0][0]
		source, stride, size, shift = s.scaled[:], maxTUSize, maxTUSize, 2
	}
	bits, _ := s.lumaModeBits(c, g, 0)
	type result struct {
		cost       uint64
		mode       int
		distortion int
	}
	try := func(mode int, best *result) {
		s.predictLuma(mode, s.trial[:], size, size)
		d := fastest[P]().sa8d(source, stride, s.trial[:], size, size, size) << shift
		if cost := s.rates.sadCost(uint32(d), bits[mode]); cost < best.cost {
			*best = result{cost, mode, d}
		}
	}
	best := result{cost: maxCost}
	try(modeDC, &best)
	try(modePlanar, &best)
	if s.params.FastIntra {
		// Examine each fifth angle, and then the angles near the best one.
		angle := result{cost: maxCost, mode: 5}
		for mode := 5; mode < intraModes; mode += 5 {
			try(mode, &angle)
		}
		for distance := 2; distance >= 1; distance-- {
			lower, higher := angle.mode-distance, angle.mode+distance
			try(lower, &angle)
			try(higher, &angle)
		}
		if angle.mode == 33 {
			try(34, &angle)
		}
		if angle.cost < best.cost {
			best = angle
		}
	} else {
		for mode := 2; mode < intraModes; mode++ {
			try(mode, &best)
		}
	}
	fill(c.lumaMode, uint8(best.mode))
	m.modeCosts = modeCosts{bits: bits[best.mode], sa8dBits: bits[best.mode], sa8d: best.cost, distortion: uint64(best.distortion)}
}

// candidateModes has the modes that the encoder evaluates with transforms.
type candidateModes struct {
	modes [16]int
	costs [16]uint64
}

// add replaces the worst candidate if the new one is better.
//
// Parameters:
//   - mode: The mode.
//   - cost: Its cost.
//   - limit: The number of candidates.
func (l *candidateModes) add(mode int, cost uint64, limit int) {
	worst := 0
	for i, c := range l.costs[:limit] {
		if c > l.costs[worst] {
			worst = i
		}
	}
	if cost < l.costs[worst] {
		l.modes[worst], l.costs[worst] = mode, cost
	}
}

// selectLumaModes finds the best mode for the brightness of each prediction unit. It returns the squared error.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - low, high: The logarithms of the smallest and the largest transform.
func (s *searcher[P]) selectLumaModes(m *mode[P], g *geometry, low, high int) (distortion uint64) {
	c, current := m.cu, &s.layers[g.depth].current
	depth := toInt(c.shape[0] != size2Nx2N)
	count, step, size := 1<<(2*depth), g.partitions>>2, 1<<(g.log2Size-depth)
	skip := s.slice.pps.transformSkip && c.bypass[0] == 0 && depth != 0
	encode := func(part, mode int, split bool) (cost transformCost) {
		s.coder.load(current)
		fill(c.units(c.lumaMode, part, g.depth+depth), uint8(mode))
		if skip {
			s.encodeIntraSmall(m, g, depth, part, &cost)
		} else {
			s.encodeIntraLuma(m, g, depth, part, split, &cost, low, high)
		}
		return cost
	}
	for pu := range count {
		part, best := pu*step, 0
		if known := c.lumaMode[pu]; known != modeUnset {
			best = int(known)
		} else {
			list, limit := s.lumaCandidates(m, g, part, depth, size)
			cost := uint64(maxCost)
			for i, mode := range list.modes[:limit] {
				if list.costs[i] == maxCost {
					break
				}
				if result := encode(part, mode, false); result.rate < cost {
					cost, best = result.rate, mode
				}
			}
		}
		result := encode(part, best, true)
		distortion += result.distortion
		s.takeIntraLuma(m, depth, part)
		if pu != count-1 {
			s.showRecon(c, 0, part, size, m.recon.from(0, part), m.recon.size)
		}
	}
	if count > 1 {
		flags := 0
		for i := range 4 {
			flags |= c.hasCBF(i*step, 0, 1)
		}
		c.cbf[0][0] |= uint8(flags)
	}
	s.coder.load(current)
	return distortion
}

// lumaCandidates selects the modes of the brightness with small transformed differences. It returns the modes and the
// largest number of modes.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - part: The position of the prediction unit.
//   - depth: The depth of the prediction unit in the coding unit.
//   - size: The size of the prediction unit.
func (s *searcher[P]) lumaCandidates(m *mode[P], g *geometry, part, depth, size int) (list candidateModes, limit int) {
	c := m.cu
	var near intraNeighbors
	findNeighbors(c, part, depth, true, &near)
	s.prepareLuma(c, part, &near, -1)
	bits, first := s.lumaModeBits(c, g, part)
	source := m.source.from(0, part)
	var costs [intraModes]uint64
	best := uint64(maxCost)
	for mode := range costs {
		s.predictLuma(mode, s.trial[:], size, size)
		costs[mode] = s.rates.sadCost(uint32(fastest[P]().sa8d(source, m.source.size, s.trial[:], size, size, size)), bits[mode])
		best = min(best, costs[mode])
	}
	// Use the modes with a cost near the best one, and the most probable mode.
	limit = 2 + s.params.RD + (g.depth+depth)>>1
	fill(list.costs[:], maxCost)
	for mode, cost := range costs {
		if cost < best+best>>2 || mode == first {
			list.add(mode, cost, limit)
		}
	}
	return list, limit
}

// guessChromaMode selects the mode of the color planes from the transformed differences.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) guessChromaMode(m *mode[P], g *geometry) {
	c := m.cu
	log2Size, depth, shift := g.log2Size-c.shiftX, 0, 0
	if log2Size > maxLog2TUSize {
		log2Size, depth, shift = maxLog2TUSize, 1, 2
	}
	var near intraNeighbors
	findNeighbors(c, 0, depth, false, &near)
	size, best, bestMode := 1<<log2Size, uint64(maxCost), 0
	for _, mode := range c.chromaModeList(0) {
		angle := mode
		if angle == modeFromLuma {
			angle = int(c.lumaMode[0])
		}
		if c.format == chroma422 {
			angle = int(chroma422Angles[angle])
		}
		cost := uint64(0)
		for plane := 1; plane < 3; plane++ {
			source, prediction, stride := m.source.planes[plane], m.prediction.planes[plane], m.source.strides[plane]
			s.prepareChroma(c, 0, &near, plane)
			s.predictChroma(angle, prediction, stride, size, c.format == chroma444)
			cost += uint64(fastest[P]().sa8d(source, stride, prediction, stride, size, size) << shift)
		}
		if cost < best {
			best, bestMode = cost, mode
		}
	}
	fill(c.chromaMode, uint8(bestMode))
}

// selectChromaModes finds the best mode for the color planes of each prediction unit. It returns the squared error.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) selectChromaModes(m *mode[P], g *geometry) (distortion uint64) {
	c, e, current := m.cu, &s.coder, &s.layers[g.depth].current
	depth := toInt(c.shape[0] != size2Nx2N && c.format == chroma444)
	count, step, size := 1<<(2*depth), g.partitions>>(2*depth), 1<<(g.log2Size-depth)
	for pu := range count {
		part := pu * step
		list := c.chromaModeList(part)
		modes := list[:]
		if known := c.chromaMode[0]; known != modeUnset && depth == 0 {
			modes = modes[:1]
			modes[0] = int(known)
		}
		best, bestMode, bestDistortion := uint64(maxCost), 0, uint64(0)
		for _, mode := range modes {
			e.load(current)
			fill(c.units(c.chromaMode, part, g.depth+depth), uint8(mode))
			var cost transformCost
			s.encodeIntraChroma(m, g, depth, part, &cost)
			if s.slice.pps.transformSkip {
				e.load(current)
			}
			e.resetBits()
			e.codeChromaMode(c, part)
			s.writeChromaFlags(c, depth, part)
			s.writeChromaLevels(c, depth, part, 1)
			s.writeChromaLevels(c, depth, part, 2)
			if rate := s.rates.total(cost.distortion, s.bits(), cost.energy); rate < best {
				best, bestMode, bestDistortion = rate, mode, cost.distortion
				s.takeIntraChroma(m, depth, part)
				for i := range 2 {
					copy(s.flags[0][i][:step], c.cbf[i+1][part:])
					copy(s.flags[1][i][:step], c.transformSkip[i+1][part:])
				}
			}
		}
		for i := range 2 {
			if pu != count-1 {
				s.showRecon(c, i+1, part, size, m.recon.from(i+1, part), m.recon.strides[i+1])
			}
			copy(c.cbf[i+1][part:][:step], s.flags[0][i][:])
			copy(c.transformSkip[i+1][part:][:step], s.flags[1][i][:])
		}
		fill(c.units(c.chromaMode, part, g.depth+depth), uint8(bestMode))
		distortion += bestDistortion
	}
	if depth != 0 {
		var flags [3]int
		for i := range 4 {
			flags[1] |= c.hasCBF(i*step, 1, 1)
			flags[2] |= c.hasCBF(i*step, 2, 1)
		}
		c.cbf[1][0] |= uint8(flags[1])
		c.cbf[2][0] |= uint8(flags[2])
	}
	e.load(current)
	return distortion
}

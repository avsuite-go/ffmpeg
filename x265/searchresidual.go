// The evaluation of the residual of a motion prediction in the x265 encoder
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

// transformResult is the result of the evaluation of one transform.
type transformResult struct {
	count      int // The number of coefficients.
	coded      bool
	skip       bool // The encoder omits the transform.
	bits       uint32
	distortion uint64
	energy     uint32
	cost       uint64 // The cost that the block without a transform must improve.
}

// residualBlock has the position and the data of one transform of a motion prediction.
type residualBlock[P sample] struct {
	plane, part, depth int
	log2Size           int
	levels             []int16 // The output for the coefficients.
	to                 []int16 // The output for the decoded residual, and the distance between its rows.
	stride             int
	result             *transformResult
}

// coefficient flags of a part, one for each plane.
type planeFlags [3]int

// collect adds the flags of a part.
//
// Parameters:
//   - c: The coding unit.
//   - part: The position of the part.
//   - depth: The depth of the part.
func (f *planeFlags) collect(c *cuData, part, depth int) {
	f[0] |= c.hasCBF(part, 0, depth)
	if c.format != chroma400 {
		f[1] |= c.hasCBF(part, 1, depth)
		f[2] |= c.hasCBF(part, 2, depth)
	}
}

// store adds the flags to the larger transform.
//
// Parameters:
//   - c: The coding unit.
//   - part: The position of the larger transform.
//   - depth: The depth of the larger transform.
func (f *planeFlags) store(c *cuData, part, depth int) {
	for plane, v := range f {
		c.cbf[plane][part] |= uint8(v << depth)
	}
}

// encodeSkipped calculates the cost of a coding unit without a residual.
//
// Parameters:
//   - m: The mode.
func (s *searcher[P]) encodeSkipped(m *mode[P]) {
	c, e := m.cu, &s.coder
	fill(c.predMode, modeSkip)
	c.clearCBF()
	clear(c.tuDepth)
	m.recon.copyAll(m.prediction)
	m.lumaDistortion = lumaError(m.source, m.recon)
	m.distortion = m.lumaDistortion
	if c.format != chroma400 {
		m.chromaDistortion = s.chromaError(m.source, m.recon)
		m.distortion += m.chromaDistortion
	}
	e.load(&s.layers[c.depth[0]].current)
	e.resetBits()
	s.writeBypass(c)
	e.codeSkip(c, 0)
	skipBits := s.bits()
	e.codeMergeIndex(c, 0)
	m.bits = s.bits()
	m.vectorBits, m.coefficientBits = m.bits-skipBits, 0
	m.energy = s.energyChange(c, m.source.planes[0], m.source.size, m.recon.planes[0], m.recon.size, int(c.log2Size[0]), 0, 0)
	m.residualEnergy = lumaError(m.source, m.prediction)
	s.updateCost(m)
	m.contexts.load(e)
}

// encodeInter finds the best transforms for the residual of a coding unit, and calculates the cost.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) encodeInter(m *mode[P], g *geometry) {
	c, e, layer := m.cu, &s.coder, &s.layers[g.depth]
	subtractBlocks(layer.tempResidual, m.source, m.prediction)
	low, high := c.transformRange(0, false)
	e.load(&layer.current)
	saved := s.maxTransformDepth
	switch {
	case s.limitNeighbors:
		if saved != -1 {
			largest := min(high, g.log2Size-toInt(c.shape[0] != size2Nx2N))
			s.maxTransformDepth = clip3(g.log2Size-largest, g.log2Size-low, saved)
		}
	case s.limitDepth:
		s.maxTransformDepth = -1
	case s.limitBreadth:
		s.cached = [16]cachedTransform{}
	}
	var cost transformCost
	s.encodeTransform(m, g, 0, 0, &cost, low, high, -1)
	if s.limitNeighbors {
		s.maxTransformDepth = saved
	}
	source, stride := m.source.planes[0], m.source.size
	if c.bypass[0] == 0 {
		// Compare the cost with the cost of a coding unit without a residual.
		distortion := lumaError(m.source, m.prediction) + s.chromaError(m.source, m.prediction)
		e.load(&layer.current)
		e.resetBits()
		e.code(0, contextRootCBF)
		energy := s.energyChange(c, source, stride, m.prediction.planes[0], m.prediction.size, g.log2Size, 0, 0)
		if s.rates.total(distortion, s.bits(), energy) < cost.rate {
			c.clearCBF()
			clear(c.tuDepth)
		}
	}
	coded := c.hasRootCBF(0)
	if coded {
		s.takeResidual(c, layer.tempResidual, 0, 0)
	}
	e.load(&layer.current)
	e.resetBits()
	s.writeBypass(c)
	if c.merge[0] != 0 && c.shape[0] == size2Nx2N && !coded {
		fill(c.predMode, modeSkip)
		e.codeSkip(c, 0)
		skipBits := s.bits()
		e.codeMergeIndex(c, 0)
		m.bits = s.bits()
		m.vectorBits, m.coefficientBits = m.bits-skipBits, 0
	} else {
		e.codeSkip(c, 0)
		skipBits := s.bits()
		e.codePredMode(c, 0)
		e.codeShape(c, 0, g.depth)
		e.codePrediction(c, 0)
		m.vectorBits = s.bits() - skipBits
		needQP := s.slice.pps.deltaQP
		e.codeResidual(c, 0, &needQP, low, high)
		m.bits = s.bits()
		m.coefficientBits = m.bits - m.vectorBits - skipBits
	}
	m.contexts.load(e)
	if coded {
		addBlocks(m.recon, m.prediction, layer.tempResidual, s.limit)
	} else {
		m.recon.copyAll(m.prediction)
	}
	m.lumaDistortion = lumaError(m.source, m.recon)
	m.distortion = m.lumaDistortion
	if c.format != chroma400 {
		m.chromaDistortion = s.chromaError(m.source, m.recon)
		m.distortion += m.chromaDistortion
	}
	m.energy = s.energyChange(c, source, stride, m.recon.planes[0], m.recon.size, g.log2Size, 0, 0)
	m.residualEnergy = lumaError(m.source, m.prediction)
	s.updateCost(m)
	s.checkDeltaQP(m, g)
}

// quantInter encodes the residual of a coding unit with the smallest possible number of transforms. It does not calculate
// the costs. The decoded residual replaces the residual.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - part: The position of the transform in the coding unit.
//   - depth: The depth of the transform.
//   - low, high: The logarithms of the smallest and the largest transform.
func (s *searcher[P]) quantInter(m *mode[P], g *geometry, part, depth, low, high int) {
	c, log2Size := m.cu, g.log2Size-depth
	if log2Size > high || c.shape[0] != size2Nx2N && depth == 0 && log2Size > low {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		var flags planeFlags
		for i := range 4 {
			s.quantInter(m, g, part+i*step, depth+1, low, high)
			flags.collect(c, part+i*step, depth+1)
		}
		flags.store(c, part, depth)
		return
	}
	setTransform(c, part, depth, g.depth+depth)
	residual := s.layers[g.depth].tempResidual
	encode := func(plane, part, log2Size int, levels []int16) bool {
		block, stride, size := residual.from(plane, part), residual.strides[plane], 1<<log2Size
		count := s.quant.forward(c, m.source.from(plane, part), m.source.strides[plane], block, stride, levels, log2Size, plane, part, false)
		if count != 0 {
			s.quant.inverse(c, block, stride, levels, log2Size, plane, false, false, count)
		} else {
			fillBlock(block, stride, size, size, 0)
		}
		return count != 0
	}
	flag := uint8(toInt(encode(0, part, log2Size, c.coeffs[0][part<<unitShift:])) << depth)
	c.setCBF(flag, 0, part, g.depth+depth)
	t, ok := chromaTransformOf(c, g, depth, part)
	if !ok {
		return
	}
	for i := range t.sections {
		at := part + i*t.units
		for plane := 1; plane < 3; plane++ {
			fill(c.transformSkip[plane][at:][:t.units], 0)
			coded := encode(plane, at, t.log2Size, c.coeffs[plane][c.chromaLevelAt(at):])
			fill(c.cbf[plane][at:][:t.units], uint8(toInt(coded)<<depth))
		}
	}
	if t.sections == 2 {
		spreadCBF(c, 1, depth, part)
		spreadCBF(c, 2, depth, part)
	}
}

// cbfContext returns the context for the flag of the coefficients of a transform.
//
// Parameters:
//   - plane: The number of the plane.
//   - depth: The depth of the transform.
func cbfContext(plane, depth int) int {
	if plane == 0 {
		return contextCBF + toInt(depth == 0)
	}
	return contextCBF + 2 + depth
}

// scaledError returns the squared error of a block, in units of the brightness.
//
// Parameters:
//   - plane: The number of the plane.
//   - a, strideA: The first block and the distance between its rows.
//   - b, strideB: The second block and the distance between its rows.
//   - size: The size of the blocks.
func (s *searcher[P]) scaledError(plane int, a []P, strideA int, b []P, strideB, size int) uint64 {
	distortion := fastest[P]().sse(a, strideA, b, strideB, size, size)
	if plane != 0 {
		return s.rates.scaleChroma(plane, distortion)
	}
	return distortion
}

// tryTransform encodes one block of the residual with a transform, and compares the cost with a block without a residual.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - b: The block.
//   - before: The number of bits in the entropy coder before the block.
//   - emptyDepth: The depth that gives the context for a block without coefficients.
func (s *searcher[P]) tryTransform(m *mode[P], g *geometry, b *residualBlock[P], before uint32, emptyDepth int) {
	c, e, plane, part, r, size := m.cu, &s.coder, b.plane, b.part, b.result, 1<<b.log2Size
	source, strideS := m.source.from(plane, part), m.source.strides[plane]
	prediction, strideP := m.prediction.from(plane, part), m.prediction.strides[plane]
	residual := s.layers[g.depth].tempResidual
	r.count = s.quant.forward(c, source, strideS, residual.from(plane, part), residual.strides[plane], b.levels, b.log2Size, plane, part, false)
	if r.count != 0 {
		e.codeCoefficients(c, b.levels, part, b.log2Size, plane)
	}
	bits := s.bits() - before
	empty := transformResult{count: r.count}
	empty.distortion = s.scaledError(plane, source, strideS, prediction, strideP, size)
	empty.energy = s.energyChange(c, source, strideS, prediction, strideP, b.log2Size, plane, part)
	emptyCost := func(depth int) uint64 {
		return s.rates.total(empty.distortion, uint32(e.bitsOf(0, cbfContext(plane, depth))), empty.energy)
	}
	if r.count == 0 {
		empty.cost = emptyCost(emptyDepth)
	} else {
		s.quant.inverse(c, b.to, b.stride, b.levels, b.log2Size, plane, false, false, r.count)
		layer := &s.layers[g.log2Size-b.depth-2]
		recon, strideR := layer.recon.from(plane, part), layer.recon.strides[plane]
		fastest[P]().addResidual(recon, strideR, prediction, strideP, b.to, b.stride, size, size, s.limit)
		coded := transformResult{count: r.count, coded: true, bits: bits}
		coded.distortion = s.scaledError(plane, source, strideS, recon, strideR, size)
		coded.energy = s.energyChange(c, source, strideS, recon, strideR, b.log2Size, plane, part)
		coded.cost = s.rates.total(coded.distortion, bits+uint32(e.bitsOf(1, cbfContext(plane, b.depth))), coded.energy)
		if c.bypass[0] == 0 {
			empty.cost = emptyCost(b.depth)
		} else {
			empty.cost = maxCost
		}
		if empty.cost >= coded.cost || c.bypass[0] != 0 {
			*r = coded
			return
		}
	}
	*r = empty
	fillBlock(b.to, b.stride, size, size, 0)
}

// tryOmission encodes one small block of the residual without a transform, and keeps the result if the cost is lower.
//
// Parameters:
//   - m, g, b: Refer to tryTransform.
//   - flags: The flags of the block for the omission of the transform.
func (s *searcher[P]) tryOmission(m *mode[P], g *geometry, b *residualBlock[P], flags []uint8) {
	c, e, plane, part, r, size := m.cu, &s.coder, b.plane, b.part, b.result, 1<<b.log2Size
	source, strideS := m.source.from(plane, part), m.source.strides[plane]
	prediction, strideP := m.prediction.from(plane, part), m.prediction.strides[plane]
	residual, levels := s.layers[g.depth].tempResidual, s.skipLevels[:]
	fill(flags, 1)
	if s.params.RDOQ != 0 && plane != 2 {
		e.estimateCosts(b.log2Size, plane == 0)
	}
	count := s.quant.forward(c, source, strideS, residual.from(plane, part), residual.strides[plane], levels, b.log2Size, plane, part, true)
	e.resetBits()
	if plane != 0 {
		r.bits = 0 // The original encoder also changes this value if it does not use the block.
	}
	if count != 0 {
		e.code(1, cbfContext(plane, b.depth))
		e.codeCoefficients(c, levels, part, b.log2Size, plane)
		bits := s.bits()
		if plane != 0 {
			r.bits = bits
		}
		s.quant.inverse(c, s.skipResidual[:], size, levels, b.log2Size, plane, false, true, count)
		fastest[P]().addResidual(s.skipRecon[:], size, prediction, strideP, s.skipResidual[:], size, size, size, s.limit)
		distortion := s.scaledError(plane, source, strideS, s.skipRecon[:], size, size)
		energy := s.energyChange(c, source, strideS, s.skipRecon[:], size, b.log2Size, plane, part)
		if r.cost >= s.rates.total(distortion, bits, energy) {
			r.distortion, r.energy, r.coded, r.skip = distortion, energy, true, true
			if plane == 0 && s.params.LimitTU != 0 {
				r.count = count
			}
			copy(b.levels[:size*size], levels)
			copyBlock(b.to, b.stride, s.skipResidual[:], size, size, size)
			return
		}
	}
	fill(flags, 0)
}

// isResidualFlat returns true if a smaller transform cannot improve the result.
//
// Parameters:
//   - r: The result for the brightness.
//   - levels: The coefficients.
func isResidualFlat(r *transformResult, levels []int16) bool {
	if !r.coded {
		return true
	}
	if r.count >= len(levels)/64 {
		return false
	}
	sum := 0
	for _, v := range levels {
		sum += abs(int(v))
	}
	return sum == r.count
}

// encodeWhole evaluates a transform that is not divided.
//
// Parameters:
//   - m, g, part, depth: Refer to encodeTransform.
//   - t: The transform of the color planes.
//   - chroma: True if the transform has the color planes.
//   - writeDivision: True if the stream has the flag for the division.
//   - results: The output for each plane and section.
func (s *searcher[P]) encodeWhole(m *mode[P], g *geometry, part, depth int, t *chromaTransform, chroma, writeDivision bool, results *[3][2]transformResult) (cost transformCost) {
	c, e, log2Size, fullDepth := m.cu, &s.coder, g.log2Size-depth, g.depth+depth
	layer, root := &s.layers[log2Size-2], &s.layers[fullDepth].root
	setTransform(c, part, depth, fullDepth)
	if s.params.RDOQ != 0 {
		e.estimateCosts(log2Size, true)
	}
	luma := residualBlock[P]{
		part: part, depth: depth, log2Size: log2Size, result: &results[0][0],
		levels: layer.levels[0][part<<unitShift:], to: layer.transformed.from(0, part), stride: layer.transformed.size,
	}
	e.resetBits()
	if writeDivision {
		e.code(0, contextTransform+5-log2Size)
	}
	s.tryTransform(m, g, &luma, 0, depth)
	c.setCBF(uint8(toInt(results[0][0].coded)<<depth), 0, part, fullDepth)
	blocks := func(yield func(b *residualBlock[P], cbf, omission []uint8)) {
		for plane := 1; plane < 3; plane++ {
			for i := range t.sections {
				at := part + i*t.units
				s.interChroma = residualBlock[P]{
					plane: plane, part: at, depth: depth, log2Size: t.log2Size, result: &results[plane][i],
					levels: layer.levels[plane][c.chromaLevelAt(at):],
					to:     layer.transformed.from(plane, at), stride: layer.transformed.strides[plane],
				}
				yield(&s.interChroma, c.cbf[plane][at:][:t.units], c.transformSkip[plane][at:][:t.units])
			}
		}
	}
	if chroma {
		blocks(func(b *residualBlock[P], cbf, omission []uint8) {
			fill(omission, 0)
			if s.params.RDOQ != 0 && b.plane == 1 {
				e.estimateCosts(b.log2Size, false)
			}
			s.tryTransform(m, g, b, s.bits(), t.depth)
			fill(cbf, uint8(toInt(b.result.coded)<<depth))
		})
	}
	if s.slice.pps.transformSkip && c.bypass[0] == 0 {
		if log2Size <= log2SkipSize {
			e.load(root)
			s.tryOmission(m, g, &luma, c.units(c.transformSkip[0], part, fullDepth))
			c.setCBF(uint8(toInt(results[0][0].coded)<<depth), 0, part, fullDepth)
		}
		if chroma && t.log2Size <= log2SkipSize {
			e.load(root)
			blocks(func(b *residualBlock[P], cbf, omission []uint8) {
				s.tryOmission(m, g, b, omission)
				fill(cbf, uint8(toInt(b.result.coded)<<depth))
			})
		}
	}
	e.load(root)
	e.resetBits()
	if chroma {
		for plane := 1; plane < 3; plane++ {
			if t.sections == 2 {
				spreadCBF(c, plane, depth, part)
			}
			for i := range t.sections {
				e.codeFlag(results[plane][i].coded, cbfContext(plane, depth))
			}
		}
	}
	e.codeLumaCBF(uint32(toInt(results[0][0].coded)), depth)
	if writeDivision {
		cost.bits = s.bits()
	}
	for plane := range results {
		for i := range results[plane] {
			cost.bits += results[plane][i].bits
			cost.distortion += results[plane][i].distortion
		}
	}
	cost.energy = results[0][0].energy
	cost.rate = s.rates.total(cost.distortion, cost.bits, cost.energy)
	return cost
}

// encodeTransform finds the best transforms for the residual of a motion prediction.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - part: The position of the transform in the coding unit.
//   - depth: The depth of the transform.
//   - out: The function adds the costs to this value.
//   - low, high: The logarithms of the smallest and the largest transform.
//   - pass: The pass of the method that limits the depth by breadth, or -1. In pass 0, the function keeps the result of a
//     transform that is not divided. In pass 1, it uses this result and divides the transform.
func (s *searcher[P]) encodeTransform(m *mode[P], g *geometry, part, depth int, out *transformCost, low, high, pass int) {
	c, e, fullDepth, log2Size := m.cu, &s.coder, g.depth+depth, g.log2Size-depth
	split, whole := log2Size > low, log2Size <= high
	save, load := false, false
	var cached *cachedTransform
	if s.limitBreadth && pass >= 0 {
		if split && whole && depth != 0 {
			cached = &s.cached[(fullDepth-1)*4+part>>((log2Size-log2UnitSize)*2)&3]
			load, save = pass != 0, pass == 0
			whole, split = !load, !save
		}
	} else if (s.limitDepth || s.limitNeighbors) && split && s.maxTransformDepth >= 0 {
		split = depth < s.maxTransformDepth
	}
	writeDivision := split && whole
	if c.shape[0] != size2Nx2N && depth == 0 && split {
		whole = false
	}
	t, chroma := chromaTransformOf(c, g, depth, part)
	full := transformCost{rate: maxCost}
	layer, results := &s.layers[log2Size-2], &s.layers[fullDepth].results
	*results = [3][2]transformResult{}
	root, test := &s.layers[fullDepth].root, &s.layers[fullDepth].test
	root.load(e)
	if whole {
		full = s.encodeWhole(m, g, part, depth, &t, chroma, writeDivision, results)
		if s.params.LimitTU != 0 && split {
			split = !isResidualFlat(&results[0][0], layer.levels[0][part<<unitShift:][:1<<(2*log2Size)])
		}
		if save {
			cached.cost, cached.results, cached.state = full, *results, e.coderState
		}
	}
	if load {
		full, *results, e.coderState = cached.cost, cached.results, cached.state
		whole = true
	}
	if split {
		if whole {
			test.load(e)
			e.load(root)
		}
		divided, coded := s.divideTransform(m, g, part, depth, low, high, 0, writeDivision)
		if coded || !whole {
			if divided.rate < full.rate {
				if s.limitBreadth && log2Size-1 > low {
					e.load(root)
					divided, _ = s.divideTransform(m, g, part, depth, low, high, 1, writeDivision)
				}
				out.add(&divided)
				return
			}
			out.energy += divided.energy
		}
		fill(c.units(c.transformSkip[0], part, fullDepth), uint8(toInt(results[0][0].skip)))
		if chroma {
			for plane := 1; plane < 3; plane++ {
				for i := range t.sections {
					fill(c.transformSkip[plane][part+i*t.units:][:t.units], uint8(toInt(results[plane][i].skip)))
				}
			}
		}
		e.load(test)
	}
	fill(c.units(c.tuDepth, part, fullDepth), uint8(depth))
	c.setCBF(uint8(toInt(results[0][0].coded)<<depth), 0, part, fullDepth)
	if chroma {
		for plane := 1; plane < 3; plane++ {
			flags := [2]uint8{uint8(toInt(results[plane][0].coded)), uint8(toInt(results[plane][1].coded))}
			if t.sections == 2 {
				spreadFlags(&flags)
			}
			for i := range t.sections {
				fill(c.cbf[plane][part+i*t.units:][:t.units], flags[i]<<depth)
			}
		}
	}
	out.add(&full)
}

// divideTransform divides a transform and encodes the four parts. It returns the costs, and true if a part has
// coefficients.
//
// Parameters:
//   - m, g, part, depth, low, high, pass: Refer to encodeTransform.
//   - writeDivision: True if the stream has the flag for the division.
func (s *searcher[P]) divideTransform(m *mode[P], g *geometry, part, depth, low, high, pass int, writeDivision bool) (cost transformCost, coded bool) {
	c, e, log2Size := m.cu, &s.coder, g.log2Size-depth
	if writeDivision {
		e.resetBits()
		e.code(1, contextTransform+5-log2Size)
		cost.bits = s.bits()
	}
	step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
	var flags planeFlags
	for i := range 4 {
		if s.limitDepth && depth == 0 && i == 1 {
			// The first part limits the depth of the other parts.
			s.maxTransformDepth = 0
			for _, d := range c.tuDepth[:g.partitions/4] {
				s.maxTransformDepth = max(s.maxTransformDepth, int(d))
			}
		}
		s.encodeTransform(m, g, part+i*step, depth+1, &cost, low, high, pass)
		flags.collect(c, part+i*step, depth+1)
	}
	flags.store(c, part, depth)
	e.load(&s.layers[g.depth+depth].root)
	e.resetBits()
	s.writeInterFlags(c, part, depth)
	cost.bits += s.bits()
	cost.rate = s.rates.total(cost.distortion, cost.bits, cost.energy)
	return cost, flags != planeFlags{}
}

// writeInterFlags writes the flags for the coefficients of a transform and of the transforms in it.
//
// Parameters:
//   - c: The coding unit.
//   - part, depth: Refer to encodeTransform.
func (s *searcher[P]) writeInterFlags(c *cuData, part, depth int) {
	divided, log2Size := depth < int(c.tuDepth[part]), int(c.log2Size[0])-depth
	if c.format != chroma400 {
		s.writeChromaCBF(c, depth, part, log2Size, divided)
	}
	if !divided {
		s.coder.codeLumaCBF(uint32(c.hasCBF(part, 0, depth)), depth)
		return
	}
	step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
	for i := range 4 {
		s.writeInterFlags(c, part+i*step, depth+1)
	}
}

// takeResidual copies the coefficients and the decoded residual of the selected transforms.
//
// Parameters:
//   - c: The coding unit.
//   - to: The output for the residual.
//   - part: The position of the transform in the coding unit.
//   - depth: The depth of the transform.
func (s *searcher[P]) takeResidual(c *cuData, to *block[int16], part, depth int) {
	log2Size := int(c.log2Size[0]) - depth
	if depth < int(c.tuDepth[part]) {
		step := 1 << ((log2Size - 1 - log2UnitSize) * 2)
		for i := range 4 {
			s.takeResidual(c, to, part+i*step, depth+1)
		}
		return
	}
	layer, at := &s.layers[log2Size-2], part<<unitShift
	copyPlanes(to, part, layer.transformed, part, 1<<log2Size, 0, 1)
	copy(c.coeffs[0][at:at+1<<(2*log2Size)], layer.levels[0][at:])
	log2Chroma := log2Size - c.shiftX
	if log2Chroma < 2 {
		if part&3 != 0 {
			return
		}
		log2Chroma = 2
	}
	if c.format == chroma400 {
		return
	}
	copyPlanes(to, part, layer.transformed, part, 1<<(log2Chroma+c.shiftX), 1, 3)
	first, count := c.chromaLevelAt(part), 1<<(log2Chroma*2+toInt(c.format == chroma422))
	for plane := 1; plane < 3; plane++ {
		copy(c.coeffs[plane][first:first+count], layer.levels[plane][first:])
	}
}

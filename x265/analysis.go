// The analysis of a coding tree unit in the x265 encoder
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

// Ported to Go from encoder/analysis.h and encoder/analysis.cpp in x265 4.2, commit e444744c.

package x265

// These are the modes that the analysis compares for each coding unit.
const (
	tryMerge = iota
	trySkip
	tryIntra
	try2Nx2N
	tryBidirectional
	tryNx2N
	try2NxN
	trySplit
	try2NxnU
	try2NxnD
	trynLx2N
	trynRx2N
	tryIntraNxN
	tryLossless
	tryCount
)

// strengthRD is the largest value of the option "dynamic-rd".
const strengthRD = 4

// analysisLayer has the modes for one size of the coding units.
type analysisLayer[P sample] struct {
	modes  [tryCount]mode[P]
	best   *mode[P]
	source *block[P]
}

// analyzer selects the modes for the coding units of a coding tree unit.
type analyzer[P sample] struct {
	searcher[P]
	steps      [maxCUDepths]analysisLayer[P]
	picture    *frame[P]
	list       *geometryList
	lossless   bool // Also examine a mode without loss.
	chromaSA8D bool // The differences include the color planes.
	large      bool // The picture has 1080 or more rows.
	costs      [maxGeometries]uint64
}

// newAnalyzer returns an analyzer with its buffers.
//
// Parameters:
//   - p: The settings.
//   - lists: The factors of the quantizer.
func newAnalyzer[P sample](p *Parameters, lists *scalingList) *analyzer[P] {
	a := &analyzer[P]{lossless: p.CULossless && !p.Lossless && p.RD >= 2, large: p.Height >= 1080}
	a.chromaSA8D = p.RD >= 3
	a.initialize(p, lists)
	for depth := range p.cuDepth + 1 {
		size, step := p.MaxCUSize>>depth, &a.steps[depth]
		units := newCUData(tryCount, depth, p)
		step.source = newBlock[P](size, p.ColorSpace)
		for i := range step.modes {
			m := &step.modes[i]
			m.cu, m.source = &units[i], step.source
			m.prediction, m.recon = newBlock[P](size, p.ColorSpace), newBlock[P](size, p.ColorSpace)
		}
	}
	return a
}

// start prepares the mode for a coding unit.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position in the coding tree unit.
//   - kind: The mode.
//   - qp: The quantizer.
func (a *analyzer[P]) start(ctu *cuData, g *geometry, kind, qp int) *mode[P] {
	m := &a.steps[g.depth].modes[kind]
	m.cu.initSub(ctu, g, qp)
	return m
}

// keepBetter keeps a mode if its cost is lower than the cost of the best mode.
//
// Parameters:
//   - m: The mode.
//   - depth: The depth of the coding unit.
func (a *analyzer[P]) keepBetter(m *mode[P], depth int) {
	if best := a.steps[depth].best; best == nil || m.rate < best.rate {
		a.steps[depth].best = m
	}
}

// analyzeCTU selects the modes of a coding tree unit. The result is in the picture. The function returns the best mode.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - f: The frame.
//   - list: The positions of the coding units.
//   - contexts: The state of the entropy coder before the coding tree unit.
func (a *analyzer[P]) analyzeCTU(ctu *cuData, f *frame[P], list *geometryList, contexts *entropyCoder) *mode[P] {
	a.slice, a.picture, a.frame, a.list, a.recon = ctu.slice, f, &f.frameInfo, list, f.recon
	g, p := &list[0], a.params
	qp := a.slice.qp
	if a.slice.pps.deltaQP {
		qp = f.quantizerOf(ctu, g, -1)
	}
	qp = a.setLambda(ctu, qp, -1)
	fill(ctu.qp, int8(qp))
	a.layers[0].current.load(contexts)
	source := a.steps[0].source
	loadBlock(source, f.source, ctu.x, ctu.y)
	if p.SSIMRD {
		setNormalFactors(ctu, source, qp, p.BitDepth)
	}
	refresh := func() bool {
		column := ctu.x / p.MaxCUSize
		return p.IntraRefresh && a.slice.kind == sliceP && column >= ctu.data.refreshStart && column < ctu.data.refreshEnd
	}
	switch {
	case a.slice.isIntra() || refresh():
		a.analyzeIntra(ctu, g, qp)
	case p.RD == 0:
		// The predictions from the same picture use the source pixels.
		storeBlock(f.recon, ctu.x, ctu.y, source)
		a.analyzeInter(ctu, g, qp)
		a.encodeResidue(ctu, g)
	default:
		a.analyzeInter(ctu, g, qp)
	}
	if p.RDRefine || p.OptimizeDeltaQP {
		a.refineQP(ctu, g, qp, qp)
	}
	return a.steps[0].best
}

// examineLossless compares the best mode with the same mode without loss.
//
// Parameters:
//   - g: The position of the coding unit.
func (a *analyzer[P]) examineLossless(g *geometry) {
	step := &a.steps[g.depth]
	if !a.lossless || step.best.distortion == 0 {
		return
	}
	m := &step.modes[tryLossless]
	m.modeCosts = modeCosts{}
	m.cu.initLossless(step.best.cu, g)
	if m.cu.isIntra(0) {
		a.checkIntra(m, g, int(m.cu.shape[0]))
	} else {
		m.prediction.copyAll(step.best.prediction)
		a.encodeInter(m, g)
	}
	a.keepBetter(m, g.depth)
}

// addDivisionCost adds the cost of the flag for the division of a coding unit.
//
// Parameters:
//   - m: The mode.
//   - depth: The depth of the coding unit.
func (a *analyzer[P]) addDivisionCost(m *mode[P], depth int) {
	switch {
	case a.params.RD >= 3:
		m.contexts.resetBits()
		m.contexts.codeSplit(m.cu, 0, depth)
		m.bits += uint32(m.contexts.counted())
		a.updateCost(m)
	case a.params.RD <= 1:
		m.sa8dBits++
		m.sa8d = a.rates.sadCost(uint32(m.distortion), m.sa8dBits)
	default:
		m.bits++
		a.updateCost(m)
	}
}

// divide analyzes the four parts of a coding unit. It returns the mode, or nil if the analysis of the parts stopped.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
//   - qp: The quantizer.
//   - chain: True if each part uses the state of the entropy coder after the part before it.
//   - analyze: The function that analyzes a part. It returns false to stop the analysis.
func (a *analyzer[P]) divide(ctu *cuData, g *geometry, qp int, chain bool, analyze func(i int, part *geometry, qp int) bool) *mode[P] {
	split, depth := a.start(ctu, g, trySplit, qp), g.depth+1
	split.modeCosts = modeCosts{}
	contexts, next, pps := &a.layers[g.depth].current, &a.steps[depth], a.slice.pps
	for i := range 4 {
		part := a.list.part(g, i)
		if part.flags&geometryPresent == 0 {
			split.cu.setEmptyPart(part, i)
			continue
		}
		copyPlanes(next.source, 0, a.steps[0].source, part.part, next.source.size, 0, 3)
		a.layers[depth].current.load(contexts)
		if pps.deltaQP && depth <= pps.maxDeltaQPDepth {
			qp = a.setLambda(ctu, a.picture.quantizerOf(ctu, part, -1), -1)
		}
		if !analyze(i, part, qp) {
			return nil
		}
		best, at := next.best, part.partitions*i
		split.cu.copyPart(best.cu, part, i)
		split.add(&best.modeCosts)
		copyPlanes(split.recon, at, best.recon, 0, next.source.size, 0, 3)
		if chain {
			contexts = &best.contexts
		} else {
			copyPlanes(split.prediction, at, best.prediction, 0, next.source.size, 0, 3)
		}
	}
	split.contexts.load(contexts)
	if g.flags&geometrySplitMandatory == 0 {
		a.addDivisionCost(split, g.depth)
	} else {
		a.updateCost(split)
		if a.params.RD <= 1 {
			split.sa8d = a.rates.sadCost(uint32(split.distortion), split.sa8dBits)
		}
	}
	return split
}

// saveTransformDepth keeps the largest depth of the transforms of a coding unit for the adjacent units.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
//   - m: The mode.
func (a *analyzer[P]) saveTransformDepth(ctu *cuData, g *geometry, m *mode[P]) {
	if !a.limitNeighbors || g.log2Size < 4 {
		return
	}
	depth := uint8(0)
	for _, d := range m.cu.tuDepth {
		depth = max(depth, d)
	}
	ctu.ctu.tuDepths[g.index] = int8(depth)
}

// loadTransformDepth calculates the largest depth of the transforms from the adjacent coding tree units.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
func (a *analyzer[P]) loadTransformDepth(ctu *cuData, g *geometry) {
	if !a.limitNeighbors || g.log2Size < 4 {
		return
	}
	sum, count := float32(0), float32(0)
	for list := range 1 + toInt(a.slice.isB()) {
		sum += float32(a.slice.references[list][0].ctus[ctu.address].tuDepths[g.index])
		count++
	}
	for _, near := range []*cuData{ctu.above, ctu.aboveLeft, ctu.aboveRight, ctu.left} {
		if near != nil {
			sum += float32(near.tuDepths[g.index])
			count++
		}
	}
	switch mean := sum / count; {
	case mean == 0:
		a.maxTransformDepth = 0
	case mean < 1:
		a.maxTransformDepth = 1
	case mean <= 1.5:
		a.maxTransformDepth = 2
	case mean <= 2.5:
		a.maxTransformDepth = 3
	default:
		a.maxTransformDepth = -1
	}
}

// analyzeIntra selects the modes of a coding unit that has only predictions from the same picture. It returns the cost.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
//   - qp: The quantizer.
func (a *analyzer[P]) analyzeIntra(ctu *cuData, g *geometry, qp int) uint64 {
	step, depth := &a.steps[g.depth], g.depth
	step.best = nil
	canDivide, whole := g.flags&geometryLeaf == 0, g.flags&geometrySplitMandatory == 0
	if g.log2Size != maxLog2CUSize && whole {
		a.examineIntra(ctu, g, qp)
		a.examineLossless(g)
		if canDivide {
			a.addDivisionCost(step.best, depth)
		}
	}
	if canDivide {
		sum := uint64(0)
		split := a.divide(ctu, g, qp, true, func(i int, part *geometry, qp int) bool {
			sum += a.analyzeIntra(ctu, part, qp)
			return !a.params.SplitSkip || step.best == nil || sum <= step.best.rate
		})
		if split != nil {
			a.checkSplitDeltaQP(split, g)
			a.keepBetter(split, depth)
		}
	}
	best := step.best
	a.costs[g.index] = best.rate
	a.saveTransformDepth(ctu, g, best)
	best.cu.copyToPicture()
	if best != &step.modes[trySplit] {
		storeBlock(a.recon, best.cu.x, best.cu.y, best.recon)
	}
	return best.rate
}

// examineIntra compares the predictions from the same picture.
//
// Parameters:
//   - ctu, g, qp: Refer to analyzeIntra.
func (a *analyzer[P]) examineIntra(ctu *cuData, g *geometry, qp int) {
	m := a.start(ctu, g, tryIntra, qp)
	a.checkIntra(m, g, size2Nx2N)
	a.keepBetter(m, g.depth)
	if g.log2Size == 3 && a.slice.sps.log2MinTUSize < 3 {
		m := a.start(ctu, g, tryIntraNxN, qp)
		a.checkIntra(m, g, sizeNxN)
		a.keepBetter(m, g.depth)
	}
}

// refineQP examines different quantizers for a coding unit after the selection of the modes.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
//   - qp: The quantizer.
//   - lambdaQP: The quantizer for the cost of a bit.
func (a *analyzer[P]) refineQP(ctu *cuData, g *geometry, qp, lambdaQP int) {
	step, p, depth, limit := &a.steps[g.depth], a.params, g.depth, a.slice.pps.maxDeltaQPDepth
	best, decided := qp, int(ctu.depth[g.part]) == depth
	if decided && depth <= limit || !decided && depth == limit {
		lowest, mean, direction := a.costs[g.index], int(ctu.meanQP), 2
		original := lowest
		if p.OptimizeDeltaQP {
			direction = 1
		}
		for _, change := range [2]int{direction, -direction} {
			if p.OptimizeDeltaQP && (change != 1 || qp+3 >= mean) {
				break
			}
			last, failures := original, 0
			for next := qp + change; next >= p.Rate.QPMin && next <= qpMaxSpec; next += change {
				if p.OptimizeDeltaQP && next > mean {
					break
				}
				a.encodeAgain(ctu, g, next, qp)
				cost := step.best.rate
				if cost < lowest {
					lowest, best = cost, next
				}
				if cost < last {
					failures = 0
				} else {
					failures++
				}
				if failures > 1 {
					break
				}
				last = cost
			}
		}
		lambdaQP = best
	}
	a.encodeAgain(ctu, g, best, lambdaQP)
	step.best.cu.copyToPicture()
	storeBlock(a.recon, step.best.cu.x, step.best.cu.y, step.best.recon)
}

// encodeAgain encodes a coding unit with the selected modes and a different quantizer.
//
// Parameters:
//   - ctu, g, qp, lambdaQP: Refer to refineQP.
func (a *analyzer[P]) encodeAgain(ctu *cuData, g *geometry, qp, lambdaQP int) {
	step := &a.steps[g.depth]
	step.best = nil
	canDivide, whole := g.flags&geometryLeaf == 0, g.flags&geometrySplitMandatory == 0
	if int(ctu.depth[g.part]) != g.depth {
		split := a.divide(ctu, g, qp, true, func(i int, part *geometry, qp int) bool {
			a.refineQP(ctu, part, qp, lambdaQP)
			return true
		})
		for i := range 4 {
			// The prediction of the quantizer needs the depth 0 for the parts that are out of the picture.
			if part := a.list.part(g, i); part.flags&geometryPresent == 0 {
				clear(ctu.depth[part.part:][:part.partitions])
			}
		}
		step.best = split
		a.checkSplitDeltaQP(split, g)
		split.cu.copyToPicture()
		storeBlock(a.recon, split.cu.x, split.cu.y, split.recon)
		return
	}
	if !whole {
		return
	}
	a.setLambda(ctu, qp, lambdaQP)
	m := a.start(ctu, g, tryMerge, qp)
	step.best = m
	if ctu.isIntra(g.part) {
		copy(m.cu.lumaMode, ctu.lumaMode[g.part:])
		copy(m.cu.chromaMode, ctu.chromaMode[g.part:])
		a.checkIntra(m, g, int(ctu.shape[g.part]))
	} else {
		a.encodeInterAgain(m, ctu, g, qp)
	}
	a.examineLossless(g)
	if canDivide {
		a.addDivisionCost(step.best, g.depth)
		if a.params.RD < 5 {
			a.checkSplitDeltaQP(step.best, g)
		}
	}
}

// encodeInterAgain encodes a coding unit with the selected prediction from other pictures.
//
// Parameters:
//   - m: The mode.
//   - ctu, g, qp: Refer to refineQP.
func (a *analyzer[P]) encodeInterAgain(m *mode[P], ctu *cuData, g *geometry, qp int) {
	c := m.cu
	c.copyFromPicture(ctu, g)
	fill(c.qp, int8(qp))
	for pu := range c.partsInter(0) {
		a.predictInter(c, c.regionOf(pu), m.prediction, true, true)
	}
	skipped, merged := ctu.isSkipped(g.part), c.shape[0] == size2Nx2N && c.merge[0] != 0
	if skipped {
		a.encodeSkipped(m)
	} else {
		a.encodeInter(m, g)
	}
	if skipped || merged {
		a.checkDeltaQP(m, g)
	}
}

// encodeResidue encodes the residual of the selected modes at level 0 of the option "rd".
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
func (a *analyzer[P]) encodeResidue(ctu *cuData, g *geometry) {
	if g.depth < int(ctu.depth[g.part]) && g.depth < a.params.cuDepth {
		for i := range 4 {
			if part := a.list.part(g, i); part.flags&geometryPresent != 0 {
				a.encodeResidue(ctu, part)
			}
		}
		return
	}
	step := &a.steps[g.depth]
	m := step.best
	c := m.cu
	c.copyFromPicture(ctu, g)
	if g.depth != 0 {
		copyPlanes(step.source, 0, a.steps[0].source, g.part, step.source.size, 0, 3)
	}
	if c.isIntra(0) {
		a.quantIntra(m, g)
		c.updatePicture()
		return
	}
	// The prediction of the full coding tree unit is in the first layer.
	residual, prediction := a.layers[g.depth].tempResidual, a.steps[0].best.prediction
	for i := range residual.count {
		w, h := residual.area(i, residual.size, residual.size)
		fastest[P]().subtract(residual.planes[i], residual.strides[i], step.source.planes[i], step.source.strides[i],
			prediction.from(i, g.part), prediction.strides[i], w, h)
	}
	low, high := c.transformRange(0, false)
	a.quantInter(m, g, 0, 0, low, high)
	if c.merge[0] != 0 && c.shape[0] == size2Nx2N && !c.hasRootCBF(0) {
		fill(c.predMode, modeSkip)
	}
	for i := range residual.count {
		w, h := residual.area(i, residual.size, residual.size)
		to, from := &a.recon.planes[i], prediction.from(i, g.part)
		pix := to.pix[a.reconAt(c, i, 0):]
		if c.cbf[i][0] != 0 {
			fastest[P]().addResidual(pix, to.stride, from, prediction.strides[i], residual.planes[i], residual.strides[i], w, h, a.limit)
		} else {
			copyBlock(pix, to.stride, from, prediction.strides[i], w, h)
		}
	}
	c.updatePicture()
}

// quantIntra encodes a coding unit with a prediction from the same picture, without the costs.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (a *analyzer[P]) quantIntra(m *mode[P], g *geometry) {
	low, high := m.cu.transformRange(0, true)
	a.quantIntraLuma(m, g, 0, 0, low, high)
	if m.cu.format != chroma400 {
		a.guessChromaMode(m, g)
		a.quantIntraChroma(m, g, 0, 0)
	}
}

// offsetAt returns the mean change of the quantizer for a coding unit. The second result is false if there are no changes.
//
// Parameters:
//   - c: The coding tree unit.
//   - g: The position of the coding unit.
//   - tree: True to use the changes with the data from later frames.
func (f *frameInfo) offsetAt(c *cuData, g *geometry, tree bool) (float64, bool) {
	p, low := f.params, &f.low
	left, top := c.ctu.x+int(zscanToX[g.part]), c.ctu.y+int(zscanToY[g.part])
	if p.Rate.HEVCAQ {
		layer := &low.layers[min(g.depth, low.layerCount-1)]
		offsets := layer.offsets
		if tree {
			offsets = layer.tree
		}
		return offsets[top/layer.size*layer.columns+left/layer.size], true
	}
	offsets, unit := low.aqOffsets, 16
	if tree {
		offsets = low.treeOffsets
	}
	if offsets == nil {
		return 0, false
	}
	if p.Rate.QuantGroupSize == 8 {
		unit = 8
	}
	columns, size := (p.Width+unit-1)/unit, p.MaxCUSize>>g.depth
	sum, count := 0.0, 0
	for y := top; y < min(top+size, p.Height); y += unit {
		for x := left; x < min(left+size, p.Width); x += unit {
			sum += offsets[y/unit*columns+x/unit]
			count++
		}
	}
	return sum / float64(count), true
}

// quantizerOf returns the quantizer of a coding unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - g: The position of the coding unit.
//   - base: The start value, or a negative value to use the value from the rate control.
func (f *frameInfo) quantizerOf(c *cuData, g *geometry, base float64) int {
	if base < 0 {
		base = f.data.ctuStats[c.address].quantizer
	}
	offset, _ := f.offsetAt(c, g, f.low.kind != typeB && f.params.Rate.CUTree)
	return clip3(f.params.Rate.QPMin, f.params.Rate.QPMax, int(base+offset+0.5))
}

// needsFullAnalysis returns true if a coding unit has few details. The rate buffer then uses the slow analysis.
//
// Parameters:
//   - c: The coding tree unit.
//   - g: The position of the coding unit.
func (f *frameInfo) needsFullAnalysis(c *cuData, g *geometry) bool {
	offset, ok := f.offsetAt(c, g, false)
	threshold := 1 - float64((strengthRD-f.params.DynamicRD)*0.5)
	return !ok || int(float64(offset*100)+.5) < int(float64(threshold*100)+.5)
}

// setNormalFactors calculates the factors for the cost with a model of the similarity.
//
// Parameters:
//   - c: The coding tree unit.
//   - source: The source pixels.
//   - qp: The quantizer.
//   - depth: The number of bits of a pixel.
func setNormalFactors[P sample](c *cuData, source *block[P], qp, depth int) {
	limit, shift := float64(int(1)<<depth-1), depth-8
	c1, c2 := int(float64(.01*.01*limit*limit*64)+.5), int(float64(.03*.03*limit*limit*64*63)+.5)
	scale := 1 + float64(0.005*float64(qp))
	for i := range source.count {
		pix, size := source.planes[i], source.strides[i]
		mean, details := uint64(0), uint64(0)
		for y := range size {
			for x := range size {
				v := uint64(pix[y*size+x] >> shift)
				if details += v * v; (x|y)&3 == 0 {
					mean += v * v
				}
			}
		}
		blocks := uint64(size>>2) * uint64(size>>2)
		details -= mean
		c.dcNormal[i] = (2*mean + uint64(size*size*c1)) / blocks
		c.acNormal[i] = (details + uint64(int(scale*float64(details))) + uint64(c2)) / blocks
	}
}

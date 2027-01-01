// The selection of the predictions from other pictures in the x265 encoder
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

// Ported to Go from encoder/analysis.cpp in x265 4.2, commit e444744c.

package x265

// These are the values of the option "rskip".
const (
	recursionSkipCost = 1 // Stop the division of a coding unit from the costs of the adjacent units.
	recursionSkipEdge = 2 // Stop the division of a coding unit if it has few edges.
)

// These are the bits of the option "limit-refs".
const (
	limitReferencesDepth = 1 // Use the references of the parts of a coding unit.
	limitReferencesCU    = 2 // Use the references of the shape 2Nx2N for the other shapes.
)

// partResult has the data of a coding unit that the analysis of a larger coding unit uses.
type partResult struct {
	references uint32 // One bit for each reference. The bits for list 1 start at bit 16.
	vectorCost [2]uint32
	cost       uint64
}

// shapeTrial is a shape that the analysis examines. The numbers of the four parts of a coding unit are 0 to 3.
type shapeTrial struct {
	kind, shape int
	cost        [2]int    // The parts that give the limit for the cost.
	references  [2][2]int // The parts that give the references for each prediction unit.
}

// shapeTrials has pairs of shapes. The analysis first examines the shape with the lower limit for the cost.
var shapeTrials = [3][2]shapeTrial{
	{
		{try2NxN, size2NxN, [2]int{0, 1}, [2][2]int{{0, 1}, {2, 3}}},
		{tryNx2N, sizeNx2N, [2]int{0, 2}, [2][2]int{{0, 2}, {1, 3}}},
	},
	{
		{try2NxnD, size2NxnD, [2]int{2, 3}, [2][2]int{{-1}, {2, 3}}},
		{try2NxnU, size2NxnU, [2]int{0, 1}, [2][2]int{{0, 1}, {-1}}},
	},
	{
		{trynRx2N, sizenRx2N, [2]int{1, 3}, [2][2]int{{-1}, {1, 3}}},
		{trynLx2N, sizenLx2N, [2]int{0, 2}, [2][2]int{{0, 2}, {-1}}},
	},
}

// interChoice compares the shapes of the prediction units. The fast analysis and the slow analysis have different versions.
type interChoice[P sample] interface {
	// limit returns the cost that the parts of a coding unit must improve.
	limit() uint64
	// examine evaluates a shape.
	examine(m *mode[P], shape int, references [2]uint32)
	// directions returns true for each direction in which the analysis examines prediction units of different sizes.
	directions() (horizontal, vertical bool)
}

// examineShapes examines all shapes with two prediction units.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
//   - qp: The quantizer.
//   - parts: The results for the four parts.
//   - all: The references of all parts.
//   - choice: The version of the analysis.
func (a *analyzer[P]) examineShapes(ctu *cuData, g *geometry, qp int, parts *[4]partResult, all uint32, choice interChoice[P]) {
	sum := parts[0].cost + parts[1].cost + parts[2].cost + parts[3].cost
	threshold := func(t *shapeTrial) uint64 {
		p, q := &parts[t.cost[0]], &parts[t.cost[1]]
		if !a.slice.isB() {
			return uint64(p.vectorCost[0] + q.vectorCost[0])
		}
		return uint64((p.vectorCost[0] + q.vectorCost[0] + p.vectorCost[1] + q.vectorCost[1] + 1) >> 1)
	}
	examinePair := func(pair *[2]shapeTrial) {
		first := toInt(threshold(&pair[0]) >= threshold(&pair[1]))
		for _, i := range [2]int{first, 1 - first} {
			t := &pair[i]
			if sum >= choice.limit()+threshold(t) {
				continue
			}
			var references [2]uint32
			for pu, from := range t.references {
				if references[pu] = all; from[0] >= 0 {
					references[pu] = parts[from[0]].references | parts[from[1]].references
				}
			}
			choice.examine(a.start(ctu, g, t.kind, qp), t.shape, references)
		}
	}
	if a.params.Rectangular {
		examinePair(&shapeTrials[0])
	}
	if a.slice.sps.maxAMPDepth > g.depth {
		horizontal, vertical := choice.directions()
		if horizontal {
			examinePair(&shapeTrials[1])
		}
		if vertical {
			examinePair(&shapeTrials[2])
		}
	}
}

// analyzeInter selects the modes of a coding unit in a P frame or a B frame.
//
// Parameters:
//   - ctu: The coding tree unit.
//   - g: The position of the coding unit.
//   - qp: The quantizer.
func (a *analyzer[P]) analyzeInter(ctu *cuData, g *geometry, qp int) partResult {
	full := a.params.RD > 4
	if ctu.bufferLimited {
		full = a.picture.needsFullAnalysis(ctu, g)
	}
	// The sizes of the transforms can depend on the coding units around this one.
	if first := &a.steps[g.depth].modes[try2Nx2N]; a.params.LimitModes {
		first.best[0][0].vectorCost, first.best[0][1].vectorCost, first.sa8d, first.rate = 0, 0, 0, 0
	}
	a.loadTransformDepth(ctu, g)
	if full {
		return a.analyzeInterFull(ctu, g, qp)
	}
	return a.analyzeInterFast(ctu, g, qp)
}

// divideInter analyzes the four parts of a coding unit. It returns true if a part has a prediction from the same picture.
//
// Parameters:
//   - ctu, g, qp: Refer to analyzeInter.
//   - chain: Refer to divide.
//   - parts: The output for the results of the parts.
func (a *analyzer[P]) divideInter(ctu *cuData, g *geometry, qp int, chain bool, parts *[4]partResult) (intra bool) {
	a.divide(ctu, g, qp, chain, func(i int, part *geometry, qp int) bool {
		parts[i] = a.analyzeInter(ctu, part, qp)
		intra = intra || a.steps[part.depth].best.cu.isIntra(0)
		return true
	})
	return intra
}

// resultOf returns the data of a coding unit for the analysis of the larger coding unit.
//
// Parameters:
//   - g: The position of the coding unit.
//   - all: The references of all parts.
func (a *analyzer[P]) resultOf(g *geometry, all uint32) (r partResult) {
	step := &a.steps[g.depth]
	first := &step.modes[try2Nx2N]
	if a.params.LimitReferences&limitReferencesDepth != 0 {
		if step.best == &step.modes[trySplit] {
			r.references = all
		} else {
			c := step.best.cu
			if c.isIntra(0) {
				c = first.cu
			}
			for pu := range c.partsInter(0) {
				r.references |= c.bestReferences(c.partOffset(pu, 0))
			}
		}
	}
	if a.params.LimitModes {
		r.vectorCost = [2]uint32{first.best[0][0].vectorCost, first.best[0][1].vectorCost}
	}
	return r
}

// prepareQP selects the quantizer again after the analysis of the parts.
//
// Parameters:
//   - ctu, g, qp: Refer to analyzeInter.
func (a *analyzer[P]) prepareQP(ctu *cuData, g *geometry, qp int) {
	if pps := a.slice.pps; pps.deltaQP && g.depth <= pps.maxDeltaQPDepth && pps.maxDeltaQPDepth != 0 {
		a.setLambda(ctu, qp, -1)
	}
}

// canTryIntra returns true if the encoder examines predictions from the same picture for a coding unit.
//
// Parameters:
//   - g: The position of the coding unit.
func (a *analyzer[P]) canTryIntra(g *geometry) bool {
	return (!a.slice.isB() || a.params.IntraInB) && g.log2Size != maxLog2CUSize
}

// fastChoice is the version of interChoice that compares the transformed differences.
type fastChoice[P sample] struct {
	a     *analyzer[P]
	g     *geometry
	first *mode[P]
	best  *mode[P]
}

func (f *fastChoice[P]) limit() uint64 { return f.first.sa8d }

func (f *fastChoice[P]) examine(m *mode[P], shape int, references [2]uint32) {
	f.a.checkInterFast(m, f.g, shape, references)
	if m.sa8d < f.best.sa8d {
		f.best = m
	}
}

func (f *fastChoice[P]) directions() (horizontal, vertical bool) {
	switch best := f.a.steps[f.g.depth].best; f.best.cu.shape[0] {
	case size2NxN:
		return true, false
	case sizeNx2N:
		return false, true
	default:
		coded := best != nil && best.cu.hasRootCBF(0)
		return coded, coded
	}
}

// analyzeInterFast is the analysis for the levels 0 to 4 of the option "rd".
//
// Parameters:
//   - ctu, g, qp: Refer to analyzeInter.
func (a *analyzer[P]) analyzeInterFast(ctu *cuData, g *geometry, qp int) partResult {
	p, step, depth := a.params, &a.steps[g.depth], g.depth
	step.best = nil
	canDivide, whole := g.flags&geometryLeaf == 0, g.flags&geometrySplitMandatory == 0
	lowest := a.lowestDepth(ctu, g)
	skipModes, intra := false, true
	if whole && depth >= lowest {
		a.checkMergeFast(a.start(ctu, g, trySkip, qp), a.start(ctu, g, tryMerge, qp), g)
		skipModes = p.RD != 0 && p.EarlySkip && step.best != nil && step.best.cu.isSkipped(0)
	}
	if step.best != nil && p.RecursionSkip != 0 && canDivide {
		canDivide = !a.canStopFast(ctu, g, lowest)
	}
	var parts [4]partResult
	if canDivide {
		intra = a.divideInter(ctu, g, qp, p.RD > 1, &parts)
	}
	all := parts[0].references | parts[1].references | parts[2].references | parts[3].references
	if whole && depth >= lowest {
		a.prepareQP(ctu, g, qp)
		if !skipModes {
			all = a.examineInterFast(ctu, g, qp, &parts, all, intra)
		}
		a.examineLossless(g)
		if g.flags&geometryLeaf == 0 {
			a.addDivisionCost(step.best, depth)
		}
	}
	if split := &step.modes[trySplit]; canDivide {
		switch {
		case step.best == nil:
			step.best = split
		case p.RD > 1:
			a.keepBetter(split, depth)
		case split.sa8d < step.best.sa8d:
			step.best = split
		}
		a.checkSplitDeltaQP(step.best, g)
	}
	result, best := a.resultOf(g, all), step.best
	if p.LimitModes {
		result.cost = step.modes[try2Nx2N].sa8d
	}
	if whole && best.cu.isSkipped(0) {
		s := &ctu.data.ctuStats[ctu.address]
		sum := s.meanCost[depth] * uint64(s.costCount[depth])
		s.costCount[depth]++
		s.meanCost[depth] = (sum + best.rate) / uint64(s.costCount[depth])
	}
	best.cu.copyToPicture()
	if p.RD != 0 {
		storeBlock(a.recon, best.cu.x, best.cu.y, best.recon)
	}
	if whole {
		a.saveTransformDepth(ctu, g, best)
	}
	return result
}

// canStopFast returns true if the division of a coding unit cannot improve the result.
//
// Parameters:
//   - ctu, g: Refer to analyzeInter.
//   - lowest: The smallest depth that the analysis examines.
func (a *analyzer[P]) canStopFast(ctu *cuData, g *geometry, lowest int) bool {
	best := a.steps[g.depth].best
	switch {
	case best.cu.isSkipped(0):
		return true
	case g.depth >= lowest && a.params.RecursionSkip == recursionSkipCost:
		if g.depth != 0 && a.isCostLow(ctu, g, best) {
			return true
		}
		return a.large && a.params.RD == 2 && best.source.size != maxCUSize && isFlat(best.source)
	case g.log2Size >= maxLog2CUSize-1 && a.params.RecursionSkip == recursionSkipEdge:
		return a.hasFewEdges(best.cu)
	}
	return false
}

// examineInterFast compares all modes of a coding unit for the fast analysis. It returns the references of all parts.
//
// Parameters:
//   - ctu, g, qp: Refer to analyzeInter.
//   - parts: The results of the parts.
//   - all: The references of all parts.
//   - intra: True if a part has a prediction from the same picture, or if there are no parts.
func (a *analyzer[P]) examineInterFast(ctu *cuData, g *geometry, qp int, parts *[4]partResult, all uint32, intra bool) uint32 {
	step, p, depth := &a.steps[g.depth], a.params, g.depth
	first, pair := a.start(ctu, g, try2Nx2N, qp), &step.modes[tryBidirectional]
	a.checkInterFast(first, g, size2Nx2N, [2]uint32{all})
	if p.LimitReferences&limitReferencesCU != 0 {
		all = first.cu.bestReferences(0)
		for i := range parts {
			parts[i].references = all
		}
	}
	isB := a.slice.isB()
	if isB {
		a.checkBidirectional(first, a.start(ctu, g, tryBidirectional, qp), g)
	}
	choice := &fastChoice[P]{a, g, first, first}
	a.examineShapes(ctu, g, qp, parts, all, choice)
	best, color := choice.best, first.cu.format != chroma400
	intra = intra || p.LimitReferences == 0
	if p.RD >= 3 {
		a.encodeInter(best, g)
		a.keepBetter(best, depth)
		if isB && pair.sa8d != maxCost && pair.sa8d*16 <= best.sa8d*17 {
			a.encodeInter(pair, g)
			a.keepBetter(pair, depth)
		}
		if intra && (a.canTryIntra(g) && step.best.cu.hasRootCBF(0) || step.best.sa8d == maxCost) {
			m := a.start(ctu, g, tryIntra, qp)
			a.checkIntraInInter(m, g)
			a.encodeIntraInInter(m, g)
			a.keepBetter(m, depth)
		}
		return all
	}
	if step.best == nil || best.sa8d < step.best.sa8d {
		step.best = best
	}
	if isB && pair.sa8d < step.best.sa8d {
		step.best = pair
	}
	if intra && (a.canTryIntra(g) || step.best.sa8d == maxCost) {
		m := a.start(ctu, g, tryIntra, qp)
		if a.checkIntraInInter(m, g); m.sa8d < step.best.sa8d {
			step.best = m
		}
	}
	a.encodeBestFast(step.best, g, color)
	return all
}

// encodeBestFast encodes the best mode for the levels 0 to 2 of the option "rd".
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - color: True if the picture has color planes.
func (a *analyzer[P]) encodeBestFast(m *mode[P], g *geometry, color bool) {
	c, level := m.cu, a.params.RD
	if c.merge[0] != 0 && c.shape[0] == size2Nx2N {
		return // The encoder encoded this mode before.
	}
	if c.isInter(0) {
		if color {
			for pu := range c.partsInter(0) {
				a.predictInter(c, c.regionOf(pu), m.prediction, false, true)
			}
		}
		switch level {
		case 2:
			a.encodeInter(m, g)
		case 1:
			residual := a.layers[g.depth].tempResidual
			subtractBlocks(residual, m.source, m.prediction)
			low, high := c.transformRange(0, false)
			a.quantInter(m, g, 0, 0, low, high)
			if c.hasRootCBF(0) {
				addBlocks(m.recon, m.prediction, residual, a.limit)
			} else {
				m.recon.copyAll(m.prediction)
			}
		}
		return
	}
	switch level {
	case 2:
		a.encodeIntraInInter(m, g)
	case 1:
		a.quantIntra(m, g)
		loadBlock(m.recon, a.recon, c.x, c.y)
	}
}

// fullChoice is the version of interChoice that encodes each shape.
type fullChoice[P sample] struct {
	a *analyzer[P]
	g *geometry
}

func (f *fullChoice[P]) limit() uint64 { return f.a.steps[f.g.depth].best.rate }

func (f *fullChoice[P]) examine(m *mode[P], shape int, references [2]uint32) {
	f.a.checkInterFull(m, f.g, shape, references)
}

func (f *fullChoice[P]) directions() (horizontal, vertical bool) {
	switch c := f.a.steps[f.g.depth].best.cu; c.shape[0] {
	case size2NxN:
		return true, false
	case sizeNx2N:
		return false, true
	case size2Nx2N:
		return c.merge[0] == 0, c.merge[0] == 0
	}
	return false, false
}

// analyzeInterFull is the analysis for the levels 5 and 6 of the option "rd".
//
// Parameters:
//   - ctu, g, qp: Refer to analyzeInter.
func (a *analyzer[P]) analyzeInterFull(ctu *cuData, g *geometry, qp int) partResult {
	p, step, depth := a.params, &a.steps[g.depth], g.depth
	step.best = nil
	canDivide, whole := g.flags&geometryLeaf == 0, g.flags&geometrySplitMandatory == 0
	skipModes, intra := false, true
	if whole {
		a.checkMergeFull(a.start(ctu, g, trySkip, qp), a.start(ctu, g, tryMerge, qp), g)
		skipModes = p.EarlySkip && step.best != nil && !step.best.cu.hasRootCBF(0)
		a.checkInterFull(a.start(ctu, g, try2Nx2N, qp), g, size2Nx2N, [2]uint32{})
		switch {
		case p.RecursionSkip == recursionSkipCost && depth != 0 && a.steps[depth-1].best != nil:
			canDivide = canDivide && step.best.cu.hasRootCBF(0)
		case p.RecursionSkip == recursionSkipEdge && g.log2Size >= maxLog2CUSize-1:
			canDivide = canDivide && !a.hasFewEdges(step.best.cu)
		}
	}
	var parts [4]partResult
	split := &step.modes[trySplit]
	if canDivide {
		intra = a.divideInter(ctu, g, qp, true, &parts)
		a.checkSplitDeltaQP(split, g)
	}
	all := parts[0].references | parts[1].references | parts[2].references | parts[3].references
	if whole {
		a.prepareQP(ctu, g, qp)
		if !skipModes {
			all = a.examineInterFull(ctu, g, qp, &parts, all, intra)
		}
		a.examineLossless(g)
		if g.flags&geometryLeaf == 0 {
			a.addDivisionCost(step.best, depth)
		}
		a.saveTransformDepth(ctu, g, step.best)
	}
	if canDivide {
		a.keepBetter(split, depth)
	}
	best := step.best
	a.costs[g.index] = best.rate
	result := a.resultOf(g, all)
	if p.LimitModes {
		result.cost = step.modes[try2Nx2N].rate
	}
	best.cu.copyToPicture()
	storeBlock(a.recon, best.cu.x, best.cu.y, best.recon)
	return result
}

// examineInterFull compares all modes of a coding unit for the slow analysis. It returns the references of all parts.
//
// Parameters:
//   - ctu, g, qp, parts, all, intra: Refer to examineInterFast.
func (a *analyzer[P]) examineInterFull(ctu *cuData, g *geometry, qp int, parts *[4]partResult, all uint32, intra bool) uint32 {
	first, limit := &a.steps[g.depth].modes[try2Nx2N], a.params.LimitReferences
	if limit&limitReferencesCU != 0 {
		all = first.cu.bestReferences(0)
		for i := range parts {
			parts[i].references = all
		}
	}
	if a.slice.isB() {
		pair := a.start(ctu, g, tryBidirectional, qp)
		if a.checkBidirectional(first, pair, g); pair.sa8d < maxCost {
			a.encodeInter(pair, g)
			a.keepBetter(pair, g.depth)
		}
	}
	a.examineShapes(ctu, g, qp, parts, all, &fullChoice[P]{a, g})
	if a.canTryIntra(g) && (limit == 0 || intra) {
		a.examineIntra(ctu, g, qp)
	}
	return all
}

// lowestDepth returns the smallest depth that the analysis examines. It comes from the depths in the references.
//
// Parameters:
//   - ctu, g: Refer to analyzeInter.
func (a *analyzer[P]) lowestDepth(ctu *cuData, g *geometry) int {
	qp, lastQP, lowest, sum, count := ctu.qp[0], ctu.qp[0], 4, 0, 0
	for list := range 2 {
		if a.slice.count[list] == 0 {
			continue
		}
		count++
		c := &a.slice.references[list][0].ctus[ctu.address]
		if list == 0 {
			lastQP = c.qp[0]
		}
		if c.depth[g.part] == 0 {
			return 0
		}
		for i := 0; i < g.partitions; i += 4 {
			d := int(c.depth[g.part+i])
			lowest = min(lowest, d)
			sum += d
		}
	}
	threshold := lowest * count * (g.partitions >> 2)
	if lowest != 0 && qp >= lastQP && sum <= threshold+threshold>>1 {
		lowest--
	}
	return lowest
}

// isCostLow returns true if the cost of a mode is less than the mean cost of the coding units around it.
//
// Parameters:
//   - ctu, g: Refer to analyzeInter.
//   - m: The mode.
func (a *analyzer[P]) isCostLow(ctu *cuData, g *geometry, m *mode[P]) bool {
	total := func(c *cuData) (sum, count uint64) {
		if c == nil {
			return 0, 0
		}
		s := &ctu.data.ctuStats[c.address]
		count = uint64(s.costCount[g.depth])
		return s.meanCost[g.depth] * count, count
	}
	sum, count := total(ctu)
	sum, count = 3*sum, 3*count
	for _, near := range [4]*cuData{ctu.above, ctu.aboveLeft, ctu.aboveRight, ctu.left} {
		s, n := total(near)
		sum, count = sum+2*s, count+2*n
	}
	cost := m.rate
	if a.params.RD <= 1 {
		cost = m.sa8d
	}
	return count != 0 && cost < sum/count
}

// isFlat returns true if the pixels of a block are near their mean.
//
// Parameters:
//   - b: The block.
func isFlat[P sample](b *block[P]) bool {
	sum, count := 0, b.size*b.size
	for _, v := range b.planes[0][:count] {
		sum += int(v)
	}
	mean, difference := sum/count, 0
	for _, v := range b.planes[0][:count] {
		difference += abs(int(v) - mean)
	}
	return float64(difference/count) < .1*float64(mean)
}

// hasFewEdges returns true if a coding unit has few edges.
//
// Parameters:
//   - c: The coding unit.
func (a *analyzer[P]) hasFewEdges(c *cuData) bool {
	edges, size := &a.picture.edges, 1<<c.log2Size[0]
	sum, squares := variance(edges.pix[edges.at(c.x, c.y):], edges.stride, size)
	count := float64(size * size)
	return !((float64(squares)-float64(sum)*float64(sum)/count)/count > float64(a.params.EdgeThreshold))
}

// differenceOf returns the sum of the transformed differences between the source and a prediction.
//
// Parameters:
//   - source, prediction: The blocks.
func (a *analyzer[P]) differenceOf(source, prediction *block[P]) uint64 {
	sum, count := 0, 1
	if a.chromaSA8D {
		count = source.count
	}
	for i := range count {
		w, h := source.area(i, source.size, source.size)
		sum += fastest[P]().sa8d(source.planes[i], source.strides[i], prediction.planes[i], prediction.strides[i], w, h)
	}
	return uint64(sum)
}

// startMerge prepares a mode that copies the motion of a different unit.
//
// Parameters:
//   - m: The mode.
func startMerge[P sample](m *mode[P]) {
	m.modeCosts = modeCosts{}
	fill(m.cu.shape, size2Nx2N)
	fill(m.cu.predMode, modeInter)
	m.cu.merge[0] = 1
}

// setCandidate writes the motion of a candidate to the first unit of a mode.
//
// Parameters:
//   - list: The candidates.
//   - i: The number of the candidate.
func (c *cuData) setCandidate(list *mergeList, i int) {
	c.mvpIndex[0][0], c.interDir[0] = uint8(i), list.dirs[i]
	for k, f := range list.fields[i] {
		c.mv[k][0], c.ref[k][0] = f.mv, int8(f.ref)
	}
}

// safeVector returns the largest horizontal vector that does not use pixels without the periodic refresh.
//
// Parameters:
//   - c: The coding unit.
func (a *analyzer[P]) safeVector(c *cuData) (limit int32, ok bool) {
	size := a.params.MaxCUSize
	if !a.params.IntraRefresh || a.slice.kind != sliceP || c.x/size >= c.data.refreshEnd {
		return 0, false
	}
	return int32(a.slice.references[0][0].refreshEnd*size-3-c.x) * 4, true
}

// isCandidateReady returns false if a candidate uses pixels that can be incomplete.
//
// Parameters:
//   - c: The coding unit.
//   - fields: The motion of the candidate.
func (a *analyzer[P]) isCandidateReady(c *cuData, fields *[2]motionField) bool {
	if a.parallel {
		for _, f := range fields {
			if a.params.Slices > 1 && f.ref >= 0 && !f.mv.isZero() && (f.mv.y < a.lowestY || f.mv.y > a.highestY) {
				return false
			}
			if int(f.mv.y) >= (a.params.SearchRange+1)*4 {
				return false
			}
		}
	}
	limit, ok := a.safeVector(c)
	return !ok || fields[0].mv.x <= limit
}

// checkMergeFast selects the best candidate for a coding unit that copies its motion, from the transformed differences.
//
// Parameters:
//   - best, other: The two modes that the function can use.
//   - g: The position of the coding unit.
func (a *analyzer[P]) checkMergeFast(best, other *mode[P], g *geometry) {
	startMerge(best)
	startMerge(other)
	var list mergeList
	other.cu.mergeCandidates(0, 0, &list)
	u, color := other.cu.regionOf(0), a.chromaSA8D && best.source.count > 1
	best.sa8d = maxCost
	selected := -1
	for i := range list.count {
		if !a.isCandidateReady(other.cu, &list.fields[i]) {
			continue
		}
		other.cu.setCandidate(&list, i)
		a.predictInter(other.cu, u, other.prediction, true, color)
		other.sa8dBits, other.distortion = indexBits(i, list.count), a.differenceOf(other.source, other.prediction)
		other.sa8d = a.rates.sadCost(uint32(other.distortion), other.sa8dBits)
		if other.sa8d < best.sa8d {
			selected = i
			best, other = other, best
		}
	}
	if selected < 0 {
		return
	}
	if !a.chromaSA8D && best.source.count > 1 {
		a.predictInter(best.cu, u, best.prediction, false, true)
	}
	fields, dir := &list.fields[selected], list.dirs[selected]
	if a.params.RD != 0 {
		if a.params.Lossless {
			best.rate = maxCost
		} else {
			a.encodeSkipped(best)
		}
		other.cu.mvpIndex[0][0] = uint8(selected)
		other.cu.setVectors(&u, 0, dir, fields)
		other.sa8d, other.sa8dBits = best.sa8d, best.sa8dBits
		other.prediction.copyAll(best.prediction)
		a.encodeInter(other, g)
		if other.rate < best.rate {
			best = other
		}
	}
	a.steps[g.depth].best = best
	best.cu.setVectors(&u, 0, dir, fields)
	a.checkDeltaQP(best, g)
}

// checkMergeFull selects the best candidate for a coding unit that copies its motion. It encodes each candidate.
//
// Parameters:
//   - best, other, g: Refer to checkMergeFast.
func (a *analyzer[P]) checkMergeFull(best, other *mode[P], g *geometry) {
	startMerge(best)
	startMerge(other)
	var list mergeList
	other.cu.mergeCandidates(0, 0, &list)
	u := other.cu.regionOf(0)
	best.rate = maxCost
	foundEmpty := false // True if a candidate has no residual.
	var triedZero [4]bool
	for i := range list.count {
		f := &list.fields[i]
		if a.parallel && !a.isCandidateReady(other.cu, &[2]motionField{{vector{0, f[0].mv.y}, f[0].ref}, {vector{0, f[1].mv.y}, f[1].ref}}) {
			continue
		}
		// The list has more than one candidate without motion if there are few other candidates.
		if zero := (motionField{}); list.dirs[i] == 1 && f[0] == zero || list.dirs[i] == 3 && *f == [2]motionField{} {
			if triedZero[list.dirs[i]] {
				continue
			}
			triedZero[list.dirs[i]] = true
		}
		if limit, ok := a.safeVector(other.cu); ok && f[0].mv.x > limit {
			continue
		}
		other.cu.setCandidate(&list, i)
		fill(other.cu.predMode, modeInter)
		a.predictInter(other.cu, u, other.prediction, true, true)
		coded, swapped := true, false
		if !foundEmpty {
			a.encodeInter(other, g)
			coded = other.cu.hasRootCBF(0)
			foundEmpty = !coded
			if other.rate < best.rate {
				best, other, swapped = other, best, true
			}
		}
		if a.params.Lossless || !coded {
			continue
		}
		if swapped {
			other.cu.setCandidate(&list, i)
			fill(other.cu.predMode, modeInter)
			other.prediction.copyAll(best.prediction)
		}
		a.encodeSkipped(other)
		if other.rate < best.rate {
			best, other = other, best
		}
	}
	if best.rate < maxCost {
		a.steps[g.depth].best = best
		i := best.cu.mvpIndex[0][0]
		best.cu.setVectors(&u, 0, list.dirs[i], &list.fields[i])
		a.checkDeltaQP(best, g)
	}
}

// startInter prepares a mode and finds its motion.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
//   - shape: The shape of the prediction units.
//   - chroma: True to use the color planes.
//   - references: The references for each prediction unit. Refer to searchInter.
func (a *analyzer[P]) startInter(m *mode[P], g *geometry, shape int, chroma bool, references [2]uint32) {
	m.modeCosts = modeCosts{}
	fill(m.cu.shape, uint8(shape))
	fill(m.cu.predMode, modeInter)
	a.searchInter(m, g, chroma && m.source.count > 1, references)
}

// checkInterFast finds the motion for a shape and calculates the transformed differences.
//
// Parameters:
//   - m, g, shape, references: Refer to startInter.
func (a *analyzer[P]) checkInterFast(m *mode[P], g *geometry, shape int, references [2]uint32) {
	a.startInter(m, g, shape, a.chromaSA8D, references)
	m.distortion = a.differenceOf(m.source, m.prediction)
	m.sa8d = a.rates.sadCost(uint32(m.distortion), m.sa8dBits)
}

// checkInterFull finds the motion for a shape, encodes the coding unit, and compares it with the best mode.
//
// Parameters:
//   - m, g, shape, references: Refer to startInter.
func (a *analyzer[P]) checkInterFull(m *mode[P], g *geometry, shape int, references [2]uint32) {
	a.startInter(m, g, shape, true, references)
	a.encodeInter(m, g)
	a.keepBetter(m, g.depth)
}

// checkBidirectional finds a prediction from the two lists for a full coding unit.
//
// Parameters:
//   - one: The mode with the best vector for each list.
//   - m: The mode for the two lists.
//   - g: The position of the coding unit.
func (a *analyzer[P]) checkBidirectional(one, m *mode[P], g *geometry) {
	c := m.cu
	m.modeCosts = modeCosts{}
	if c.isBipredRestricted() || one.best[0][0].cost == maxSATD || one.best[0][1].cost == maxSATD {
		m.sa8d, m.rate = maxCost, maxCost
		return
	}
	m.best[0] = one.best[0]
	best, color := &m.best[0], a.chromaSA8D && m.source.count > 1
	fill(c.shape, size2Nx2N)
	fill(c.predMode, modeInter)
	c.merge[0] = 0
	u := c.regionOf(0)
	set := func(pair *[2]motion) {
		c.setVectors(&u, 0, 3, &[2]motionField{{pair[0].mv, pair[0].ref}, {pair[1].mv, pair[1].ref}})
		for list, v := range pair {
			c.mvpIndex[list][0], c.mvd[list][0] = uint8(v.index), v.mv.sub(v.predicted)
		}
	}
	set(best)
	a.predictInter(c, u, m.prediction, true, color)
	direction := a.directionBits[2] - a.directionBits[0] - a.directionBits[1]
	m.sa8dBits = best[0].bits + best[1].bits + direction
	m.sa8d = uint64(uint32(a.differenceOf(m.source, m.prediction)) + a.rates.bitsCost(m.sa8dBits))
	if !a.canTryZero(c, best) {
		return
	}
	temp := a.layers[g.depth].tempPrediction
	if color {
		c.mv[0][0], c.mv[1][0] = vector{}, vector{}
		a.predictInter(c, u, temp, true, true)
	} else {
		a.zeroDifference(temp, &u, best)
	}
	difference := uint32(a.differenceOf(m.source, temp))
	zero, _ := a.zeroPair(one, best, difference)
	bits := zero[0].bits + zero[1].bits + direction
	cost := uint64(difference + a.rates.bitsCost(bits))
	if cost >= m.sa8d {
		set(best)
		return
	}
	m.sa8dBits, m.sa8d = bits, cost
	set(&zero)
	if a.chromaSA8D {
		m.prediction.copyAll(temp)
	} else {
		a.predictInter(c, u, m.prediction, true, true)
	}
}

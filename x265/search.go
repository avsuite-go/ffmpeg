// The evaluation of the modes in the x265 encoder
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

// Ported to Go from encoder/search.h and encoder/search.cpp in x265 4.2, commit e444744c.

package x265

import "math"

const maxCost = math.MaxInt64 // The cost of a mode that the encoder cannot use.

// motion is the result of the search for a vector.
type motion struct {
	mv         vector
	predicted  vector
	index      int // The number of the prediction.
	ref        int
	bits       uint32
	vectorCost uint32
	cost       uint32
}

// modeCosts has the costs of a mode.
type modeCosts struct {
	rate             uint64 // The cost from the squared error and the number of bits.
	sa8d             uint64 // The cost from the transformed differences and the number of bits.
	sa8dBits         uint32
	energy           uint32 // The change of the visible structure or of the similarity.
	residualEnergy   uint64
	lumaDistortion   uint64
	chromaDistortion uint64
	distortion       uint64
	bits             uint32
	vectorBits       uint32
	coefficientBits  uint32
}

// add adds the costs of a part.
//
// Parameters:
//   - o: The costs of the part.
func (m *modeCosts) add(o *modeCosts) {
	m.rate += o.rate
	m.sa8d += o.sa8d
	m.sa8dBits += o.sa8dBits
	m.energy += o.energy
	m.residualEnergy += o.residualEnergy
	m.lumaDistortion += o.lumaDistortion
	m.chromaDistortion += o.chromaDistortion
	m.distortion += o.distortion
	m.bits += o.bits
	m.vectorBits += o.vectorBits
	m.coefficientBits += o.coefficientBits
}

// mode is one possible way to encode a coding unit.
type mode[P sample] struct {
	modeCosts
	cu         *cuData
	source     *block[P]
	prediction *block[P]
	recon      *block[P]
	contexts   entropyCoder // The state of the entropy coder after the mode.
	best       [2][2]motion // The best vectors. The indexes are the prediction unit and the list.
	predicted  [2][maxReferences][2]vector
	near       [maxNeighbors]neighbor
}

// transformCost has the costs of a transform.
type transformCost struct {
	rate       uint64
	bits       uint32
	distortion uint64
	energy     uint32
}

// add adds the costs of a different transform.
//
// Parameters:
//   - o: The costs.
func (t *transformCost) add(o *transformCost) {
	t.rate += o.rate
	t.bits += o.bits
	t.distortion += o.distortion
	t.energy += o.energy
}

// searchLayer has the buffers for one depth of a coding unit and for one size of a transform.
type searchLayer[P sample] struct {
	// The index for these coders is the depth.
	current entropyCoder // The state before the coding unit.
	root    entropyCoder // The states before and after a transform.
	temp    entropyCoder
	test    entropyCoder
	results [3][2]transformResult // The results of the transform that is not divided.

	// The index for these buffers is the logarithm of the size of the transform minus 2. They have the size of a coding
	// tree unit.
	levels         [3][]int16
	recon          *block[P]
	transformed    *block[int16]
	tempResidual   *block[int16] // These buffers have the size of a coding unit. The index is the depth.
	tempPrediction *block[P]
	unidirectional [2]*block[P]
}

// searcher evaluates the modes of a coding unit.
type searcher[P sample] struct {
	predictor[P]
	motion   motionSearch[P]
	quant    quantizer[P]
	rates    rateCost
	coder    entropyCoder
	params   *Parameters
	slice    *slice
	frame    *frameInfo
	layers   [maxFullDepths]searchLayer[P]
	parallel bool // The encoder codes more than one frame at the same time.
	reach    int  // The number of rows of the references below the block that are available.

	limitBreadth, limitDepth, limitNeighbors bool // The methods that limit the depth of the transforms.
	maxTransformDepth                        int  // The largest depth of a transform, or -1.
	lowestY, highestY                        int32
	directionBits                            [3]uint32 // The number of bits for list 0, for list 1 and for the two lists.

	scaled       [32 * 32]P
	trial        [32 * 32]P
	skipLevels   [16]int16 // The buffers for blocks without a transform.
	skipResidual [16]int16
	skipRecon    [16]P
	flags        [2][2][maxPartitions]uint8 // The flags of the best mode for the colors.
	cached       [16]cachedTransform

	// These are the current transform of a color plane for each type of prediction. They are here so that the heap does not get them.
	intraChroma transformBlock[P]
	interChroma residualBlock[P]
}

// cachedTransform is the result for a transform in the first pass of the method that limits the depth by breadth.
type cachedTransform struct {
	cost    transformCost
	results [3][2]transformResult
	state   coderState
}

// initialize prepares the search.
//
// Parameters:
//   - p: The settings.
//   - lists: The factors of the quantizer.
func (s *searcher[P]) initialize(p *Parameters, lists *scalingList) {
	s.params, s.parallel = p, p.FrameThreads > 1
	s.predictor.initialize(p)
	s.motion.initialize(p.ColorSpace, p.BitDepth)
	s.quant.initialize(p, lists, &s.coder)
	s.rates.initialize(p)
	s.reach = p.Height
	if s.parallel {
		s.reach = p.SearchRange
	}
	s.limitBreadth, s.limitDepth, s.limitNeighbors = p.LimitTU == 1, p.LimitTU == 2 || p.LimitTU == 4, p.LimitTU >= 3
	for i := range s.layers[:p.unitDepth+1] {
		layer := &s.layers[i]
		layer.recon, layer.transformed = newBlock[P](p.MaxCUSize, p.ColorSpace), newBlock[int16](p.MaxCUSize, p.ColorSpace)
		for plane := range layer.recon.count {
			layer.levels[plane] = make([]int16, len(layer.recon.planes[plane]))
		}
		if i > p.cuDepth {
			continue
		}
		size := p.MaxCUSize >> i
		layer.tempResidual, layer.tempPrediction = newBlock[int16](size, p.ColorSpace), newBlock[P](size, p.ColorSpace)
		for k := range layer.unidirectional {
			layer.unidirectional[k] = newBlock[P](size, p.ColorSpace)
		}
	}
}

// setLambda selects the quantizer and the cost of a bit. It returns the quantizer for the stream.
//
// Parameters:
//   - c: The coding unit.
//   - qp: The quantizer.
//   - lambdaQP: The quantizer for the cost of a bit, or -1 to use qp.
func (s *searcher[P]) setLambda(c *cuData, qp, lambdaQP int) int {
	s.motion.setQP(s.params.costs, qp)
	if lambdaQP < 0 {
		lambdaQP = qp
	}
	s.rates.setQP(s.slice, lambdaQP)
	qp = clip3(qpMin, qpMaxSpec, qp)
	s.quant.setQP(c, qp)
	return qp
}

// energyChange returns the change of the visible structure or of the similarity. It is 0 if the cost does not use it.
//
// Parameters:
//   - c: The coding unit.
//   - source, strideS: The source and the distance between its rows.
//   - decoded, strideD: The decoded pixels and the distance between their rows.
//   - log2Size: The logarithm of the size of the block.
//   - plane: The number of the plane.
//   - part: The position of the block in the coding unit.
func (s *searcher[P]) energyChange(c *cuData, source []P, strideS int, decoded []P, strideD, log2Size, plane, part int) uint32 {
	switch {
	case s.rates.psy != 0:
		return uint32(fastest[P]().psychoCost(source, strideS, decoded, strideD, 1<<log2Size))
	case s.rates.ssim:
		return uint32(s.quant.structureDistortion(c, source, strideS, decoded, strideD, log2Size, plane, part))
	}
	return 0
}

// updateCost calculates the cost of a mode from its error and its number of bits.
//
// Parameters:
//   - m: The mode.
func (s *searcher[P]) updateCost(m *mode[P]) { m.rate = s.rates.total(m.distortion, m.bits, m.energy) }

// chromaError returns the squared error of the color planes, in units of the brightness.
//
// Parameters:
//   - a, b: The blocks.
func (s *searcher[P]) chromaError(a, b *block[P]) (sum uint64) {
	for i := 1; i < a.count; i++ {
		w, h := a.area(i, a.size, a.size)
		sum += s.rates.scaleChroma(i, fastest[P]().sse(a.planes[i], a.strides[i], b.planes[i], b.strides[i], w, h))
	}
	return sum
}

// lumaError returns the squared error of the brightness.
//
// Parameters:
//   - a, b: The blocks.
func lumaError[P sample](a, b *block[P]) uint64 {
	return fastest[P]().sse(a.planes[0], a.size, b.planes[0], b.size, a.size, a.size)
}

// writeBypass writes the flag that omits the transform and the quantizer, if the stream has it.
//
// Parameters:
//   - c: The coding unit.
func (s *searcher[P]) writeBypass(c *cuData) {
	if s.slice.pps.bypass {
		s.coder.code(uint32(c.bypass[0]), contextBypass)
	}
}

// bits returns the number of bits since the last reset of the entropy coder.
func (s *searcher[P]) bits() uint32 { return uint32(s.coder.counted()) }

// reconstruct codes the difference between a source block and its prediction, and makes the decoded block. It returns the
// number of coefficients. If a block without a transform has no coefficients, there is no decoded block.
//
// Parameters:
//   - c: The coding unit.
//   - b: The blocks.
//   - levels: The output for the coefficients.
//   - recon, stride: The output for the decoded pixels and the distance between its rows.
//   - skip: True to omit the transform.
func (s *searcher[P]) reconstruct(c *cuData, b *transformBlock[P], levels []int16, recon []P, stride int, skip bool) int {
	size := 1 << b.log2Size
	fastest[P]().subtract(b.residual, b.stride, b.source, b.stride, b.prediction, b.stride, size, size)
	count := s.quant.forward(c, b.source, b.stride, b.residual, b.stride, levels, b.log2Size, b.plane, b.part, skip)
	switch {
	case count != 0:
		s.quant.inverse(c, b.residual, b.stride, levels, b.log2Size, b.plane, true, skip, count)
		fastest[P]().addResidual(recon, stride, b.prediction, b.stride, b.residual, b.stride, size, size, s.limit)
	case !skip:
		copyBlock(recon, stride, b.prediction, b.stride, size, size)
	}
	return count
}

// transformBlock has the blocks for the transform of a prediction from the same picture. All blocks have the same distance
// between their rows.
type transformBlock[P sample] struct {
	source     []P
	prediction []P
	residual   []int16
	stride     int
	log2Size   int
	plane      int
	part       int // The position in the coding unit.
}

// transformBlock returns the blocks at a position of a mode.
//
// Parameters:
//   - m: The mode.
//   - depth: The depth of the coding unit.
//   - plane: The number of the plane.
//   - part: The position in the coding unit.
//   - log2Size: The logarithm of the size of the transform.
func (s *searcher[P]) transformBlock(m *mode[P], depth, plane, part, log2Size int) transformBlock[P] {
	return transformBlock[P]{
		source: m.source.from(plane, part), prediction: m.prediction.from(plane, part),
		residual: s.layers[depth].tempResidual.from(plane, part),
		stride:   m.source.strides[plane], log2Size: log2Size, plane: plane, part: part,
	}
}

// showRecon copies a decoded block to the picture, because the next predictions use its pixels.
//
// Parameters:
//   - c: The coding unit.
//   - plane: The number of the plane.
//   - part: The position in the coding unit.
//   - size: The size of the block.
//   - recon, stride: The decoded block and the distance between its rows.
func (s *searcher[P]) showRecon(c *cuData, plane, part, size int, recon []P, stride int) {
	to := &s.recon.planes[plane]
	copyBlock(to.pix[s.reconAt(c, plane, part):], to.stride, recon, stride, size, size)
}

// reconAt returns the position of a block in the decoded picture.
//
// Parameters:
//   - c: The coding unit.
//   - plane: The number of the plane.
//   - part: The position in the coding unit.
func (s *searcher[P]) reconAt(c *cuData, plane, part int) int {
	return s.recon.at(plane, c.x+int(zscanToX[part]), c.y+int(zscanToY[part]))
}

// codeDeltaCost adds the cost of the change of the quantizer to a mode.
//
// Parameters:
//   - m: The mode.
func (s *searcher[P]) codeDeltaCost(m *mode[P]) {
	switch {
	case s.params.RD >= 3:
		m.contexts.resetBits()
		m.contexts.codeDeltaQP(m.cu, 0)
		m.bits += uint32(m.contexts.counted())
		s.updateCost(m)
	case s.params.RD <= 1:
		m.sa8dBits++
		m.sa8d = s.rates.sadCost(uint32(m.distortion), m.sa8dBits)
	default:
		m.bits++
		s.updateCost(m)
	}
}

// checkDeltaQP includes the change of the quantizer in the cost of a coding unit that is not divided.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) checkDeltaQP(m *mode[P], g *geometry) {
	pps := s.slice.pps
	if !pps.deltaQP || g.depth > pps.maxDeltaQPDepth {
		return
	}
	if m.cu.hasRootCBF(0) {
		s.codeDeltaCost(m)
	} else {
		fill(m.cu.qp, int8(m.cu.predictedQP(0)))
	}
}

// checkSplitDeltaQP includes the change of the quantizer in the cost of a coding unit that is divided.
//
// Parameters:
//   - m: The mode.
//   - g: The position of the coding unit.
func (s *searcher[P]) checkSplitDeltaQP(m *mode[P], g *geometry) {
	pps, c := s.slice.pps, m.cu
	if !pps.deltaQP || g.depth != pps.maxDeltaQPDepth {
		return
	}
	for part := range g.partitions {
		if c.hasRootCBF(part) {
			s.codeDeltaCost(m)
			c.setQPUntilCoded(int8(c.predictedQP(0)), 0, g.depth)
			return
		}
	}
	fill(c.qp, int8(c.predictedQP(0)))
}

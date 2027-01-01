// The quantizer of the x265 encoder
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

// Ported to Go from common/quant.cpp and common/quant.h in x265 4.2, commit e444744c.

package x265

import (
	"math"
	"math/bits"
)

const noiseCategories = 16 // Four sizes, for the brightness and the colors, for the two types of prediction.

// noiseReduction has the data that decreases the noise in the coefficients.
type noiseReduction struct {
	sums    [noiseCategories][maxTUSize * maxTUSize]uint32
	counts  [noiseCategories]uint32
	offsets *[noiseCategories][maxTUSize * maxTUSize]uint16 // The values to subtract, or nil.
}

// quantStep has the values that the quantizer calculates from its parameter.
type quantStep struct {
	qp      int
	rem     int
	per     int
	lambda2 int64 // The cost of a bit for the sum of the squares, with 8 bits for the fraction.
	lambda  int64 // The cost of a bit for the SATD, with 8 bits for the fraction.
}

// set calculates the values.
//
// Parameters:
//   - qp: The quantizer, with the offset for pixels that have more than 8 bits.
//   - depth: The number of bits of a pixel.
//   - costs: The costs of a bit.
func (s *quantStep) set(qp, depth int, costs *costTables) {
	if s.qp == qp && s.lambda != 0 {
		return
	}
	index := max(qp-6*(depth-8), 0)
	*s = quantStep{
		qp: qp, rem: qp % 6, per: qp / 6,
		lambda2: int64(float64(costs.lambda2[index]*256) + 0.5),
		lambda:  int64(float64(costs.lambda[index]*256) + 0.5),
	}
}

// quantizer changes residuals to coefficients of the stream, and back.
type quantizer[P sample] struct {
	params   *Parameters
	lists    *scalingList
	coder    *entropyCoder
	steps    [3]quantStep
	psyScale int64            // The strength of the model of the visible structure, with 8 bits for the fraction.
	noise    []noiseReduction // One for each frame encoder, or nil.
	current  *noiseReduction

	residual  [maxTUSize * maxTUSize]int16 // The coefficients before the quantizer.
	source    [maxTUSize * maxTUSize]int16 // The coefficients of the source.
	pixels    [maxTUSize * maxTUSize]int16
	deltas    [maxTUSize * maxTUSize]int32
	levels    levelMap
	uncoded   [maxTUSize * maxTUSize]int64 // The cost of each coefficient if the stream does not have it.
	coded     [maxTUSize * maxTUSize]int64 // The cost of each coefficient in the stream, in the order of the stream.
	flagCost  [maxTUSize * maxTUSize]int64 // The cost of each flag, in the order of the stream.
	rateUp    [maxTUSize * maxTUSize]int32 // The cost to increase a coefficient.
	rateDown  [maxTUSize * maxTUSize]int32 // The cost to decrease a coefficient.
	flagDelta [maxTUSize * maxTUSize]int32 // The cost to change a flag from 0 to 1.
}

// initialize prepares the quantizer.
//
// Parameters:
//   - p: The settings.
//   - lists: The factors.
//   - coder: The entropy coder that has the costs.
func (q *quantizer[P]) initialize(p *Parameters, lists *scalingList, coder *entropyCoder) {
	q.params, q.lists, q.coder = p, lists, coder
	q.psyScale = int64(p.PsyRDOQ * 256)
	if p.NoiseIntra != 0 || p.NoiseInter != 0 {
		q.noise = make([]noiseReduction, p.FrameThreads)
	}
}

// setQP selects the quantizer for a coding unit.
//
// Parameters:
//   - c: The coding unit.
//   - qp: The quantizer for the brightness.
func (q *quantizer[P]) setQP(c *cuData, qp int) {
	if q.noise != nil {
		q.current = &q.noise[c.data.encoder]
	}
	depth := q.params.BitDepth
	q.steps[0].set(qp+6*(depth-8), depth, q.params.costs)
	if c.format == chroma400 {
		return
	}
	for i := range 2 {
		q.steps[i+1].set(chromaQP(qp+c.slice.pps.chromaOffset[i]+c.slice.chromaOffset[i], c.format, depth)+6*(depth-8), depth, q.params.costs)
	}
}

// chromaQP returns the quantizer of a color plane.
//
// Parameters:
//   - qp: The quantizer for the brightness with the offset of the plane.
//   - format: The format of the color planes.
//   - depth: The number of bits of a pixel.
func chromaQP(qp, format, depth int) int {
	qp = clip3(-6*(depth-8), 57, qp)
	if qp >= 30 {
		if format == chroma420 {
			return int(chromaScale[qp])
		}
		return min(qp, qpMaxSpec)
	}
	return qp
}

// transformShift returns the number of bits that the transform adds to a residual.
//
// Parameters:
//   - log2Size: The logarithm of the size of the transform.
func (q *quantizer[P]) transformShift(log2Size int) int {
	return maxDynamicRange - q.params.BitDepth - log2Size
}

// forward changes a residual to the coefficients of the stream. It returns the number of coefficients that are not zero.
//
// Parameters:
//   - c: The coding unit.
//   - source, sourceStride: The pixels of the source and the distance between their rows.
//   - residual, stride: The residual and the distance between its rows.
//   - levels: The output.
//   - log2Size: The logarithm of the size of the transform.
//   - plane: The number of the plane.
//   - part: The position of the transform in the coding unit.
//   - skip: True to omit the transform.
func (q *quantizer[P]) forward(c *cuData, source []P, sourceStride int, residual []int16, stride int, levels []int16, log2Size, plane, part int, skip bool) int {
	size, count := 1<<log2Size, 1<<(2*log2Size)
	levels = levels[:count]
	if c.bypass[0] != 0 {
		return copyCount(levels, residual, stride, size)
	}
	luma, intra, depth := plane == 0, c.isIntra(part), q.params.BitDepth
	shift := q.transformShift(log2Size)
	psy := q.psyScale != 0 && luma && !skip
	coefficients := q.residual[:count]
	switch {
	case skip && shift >= 0:
		shiftUp(coefficients, size, residual, stride, size, uint(shift))
	case skip:
		shiftDown(coefficients, size, residual, stride, size, uint(-shift))
	default:
		if log2Size == 2 && luma && intra {
			forwardSine(coefficients, residual, stride, depth)
		} else {
			q.transform(coefficients, residual, stride, size)
		}
		if psy {
			convertBlock(q.pixels[:], size, source, sourceStride, size, size)
			q.transform(q.source[:count], q.pixels[:], size, size)
		}
		if n := q.current; n != nil && n.offsets != nil {
			category := log2Size - 2 + 4*toInt(!luma) + 8*toInt(!intra)
			reduceNoise(coefficients, n.sums[category][:], n.offsets[category][:])
			n.counts[category]++
		}
	}
	if q.params.RDOQ != 0 {
		return q.optimize(c, levels, log2Size, plane, part, psy)
	}
	step := &q.steps[plane]
	shiftBits := quantShift + step.per + shift
	rounding := int32(85)
	if c.slice.isIntra() {
		rounding = 171
	}
	factors := q.lists.quant[log2Size-2][listOf(intra, plane)][step.rem]
	n := quantize(levels, q.deltas[:count], coefficients, factors, uint(shiftBits), rounding<<(shiftBits-9))
	if n >= 2 && c.slice.pps.signHiding {
		return q.hideSigns(levels, n, c.orderOf(part, log2Size, luma))
	}
	return n
}

// transform applies the transform that the settings select.
//
// Parameters:
//   - dst: The output.
//   - src, stride: The input and the distance between its rows.
//   - size: The size of the transform.
func (q *quantizer[P]) transform(dst, src []int16, stride, size int) {
	if q.params.LowPassDCT && size >= 16 {
		lowPassTransform(forwardTransform, dst, src, stride, size, q.params.BitDepth)
		return
	}
	forwardTransform(dst, src, stride, size, q.params.BitDepth)
}

// listOf returns the number of the list with the factors.
//
// Parameters:
//   - intra: True for a prediction from the same picture.
//   - plane: The number of the plane.
func listOf(intra bool, plane int) int { return 3*toInt(!intra) + plane }

// inverse changes the coefficients of the stream to a residual.
//
// Parameters:
//   - c: The coding unit.
//   - residual, stride: The output and the distance between its rows.
//   - levels: The coefficients of the stream.
//   - log2Size: The logarithm of the size of the transform.
//   - plane: The number of the plane.
//   - intra: True for a prediction from the same picture.
//   - skip: True if there is no transform.
//   - count: The number of coefficients that are not zero.
func (q *quantizer[P]) inverse(c *cuData, residual []int16, stride int, levels []int16, log2Size, plane int, intra, skip bool, count int) {
	size, depth := 1<<log2Size, q.params.BitDepth
	levels = levels[:size*size]
	if c.bypass[0] != 0 {
		copyBlock(residual, stride, levels, size, size, size)
		return
	}
	step, shift := &q.steps[plane], q.transformShift(log2Size)
	down := inverseQuantShift - quantShift - shift
	coefficients := q.residual[:size*size]
	if q.lists.enabled {
		dequantizeScaled(coefficients, levels, q.lists.inverse[log2Size-2][listOf(intra, plane)][step.rem], step.per, down)
	} else {
		dequantize(coefficients, levels, inverseQuantScales[step.rem]<<step.per, uint(down))
	}
	sine := log2Size == 2 && plane == 0 && intra
	switch {
	case skip && shift > 0:
		shiftDown(residual, stride, coefficients, size, size, uint(shift))
	case skip:
		shiftUp(residual, stride, coefficients, size, size, uint(-shift))
	case sine:
		inverseSine(residual, stride, coefficients, depth)
	case count == 1 && levels[0] != 0:
		// All values of the residual are the same.
		last := uint(12 - (depth - 8) - 3)
		v := (((int(coefficients[0])+1)>>1)*8 + 1<<(last-1)) >> last
		fillBlock(residual, stride, size, size, int16(v))
	default:
		inverseTransform(residual, stride, coefficients, size, depth)
	}
}

// hideSigns changes coefficients so that the sum of a group gives the sign of its first coefficient. It uses only the
// distortion for its selection. It returns the number of coefficients that are not zero.
//
// Parameters:
//   - levels: The coefficients of the stream.
//   - count: The number of coefficients that are not zero.
//   - order: The order of the coefficients.
func (q *quantizer[P]) hideSigns(levels []int16, count int, order coefficientOrder) int {
	m := &q.levels
	m.find(order.scan, levels, count)
	lastGroup := m.last >> log2CoefficientGroup
	m.flags[lastGroup] <<= 15 - m.last&15
	for group := lastGroup; group >= 0; group-- {
		if m.counts[group] == 0 {
			continue
		}
		flags := uint32(m.flags[group])
		first, last := 16-bits.Len32(flags), 15-bits.TrailingZeros32(flags)
		if last-first < signHidingDistance {
			continue
		}
		scan := order.scan[group<<log2CoefficientGroup:][:coefficientGroup]
		sign, sum := levels[scan[first]] < 0, 0
		for _, at := range scan[first : last+1] {
			sum += int(levels[at])
		}
		if sign == (sum&1 != 0) {
			continue
		}
		best, position, change := int32(math.MaxInt32), 0, int16(0)
		start := coefficientGroup - 1
		if group == lastGroup {
			start = last
			flags >>= 15 - m.last&15
		}
		for n := start; n >= 0; n-- {
			at := int(scan[n])
			cost, direction := -q.deltas[at], int16(1)
			if flags&1 != 0 && q.deltas[at] <= 0 {
				cost, direction = q.deltas[at], -1
				if flags == 1 && abs(levels[at]) == 1 {
					cost = math.MaxInt32
				}
			} else if flags == 0 && (q.residual[at] < 0) != sign {
				cost = math.MaxInt32
			}
			if cost < best {
				best, position, change = cost, at, direction
			}
			flags >>= 1
		}
		if levels[position] == math.MaxInt16 || levels[position] == math.MinInt16 {
			change = -1
		}
		count += countChange(levels[position], change)
		if q.residual[position] < 0 {
			change = -change
		}
		levels[position] += change
	}
	return count
}

// countChange returns the change of the number of coefficients that are not zero.
//
// Parameters:
//   - level: The coefficient before the change.
//   - change: 1 to increase the size of the coefficient, or -1 to decrease it.
func countChange(level, change int16) int {
	switch {
	case level == 0:
		return 1
	case change == -1 && abs(level) == 1:
		return -1
	}
	return 0
}

// The costs of the bits in the x265 encoder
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

// Ported to Go from encoder/rdcost.h, encoder/bitcost.cpp and common/constants.cpp in x265 4.2, commit e444744c.

package x265

import (
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	maxVector     = 1 << 15 // The largest part of a vector, in quarters of a pixel.
	vectorCenter  = 2 * maxVector
	maxVectorCost = 1<<15 - 1
)

// vectorBits has the number of bits for one part of the difference between a vector and its prediction. The value for the
// difference 0 is at vectorCenter.
var vectorBits = sync.OnceValue(func() []float32 {
	bits := make([]float32, 2*vectorCenter+1)
	bits[vectorCenter] = 0.718
	scale := float32(2 / libm.Log(2))
	for i := 1; i <= vectorCenter; i++ {
		v := float32(float64(libm.FastLog(float64(i+1))*float64(scale)) + float64(float32(1.718)))
		bits[vectorCenter+i], bits[vectorCenter-i] = v, v
	}
	return bits
})

// bitsOfVector returns the number of bits for a vector.
//
// Parameters:
//   - mv: The vector.
//   - predicted: The prediction of the vector.
func bitsOfVector(mv, predicted vector) int {
	bits, d := vectorBits(), mv.sub(predicted)
	return int(float32(bits[vectorCenter+d.x]+bits[vectorCenter+d.y]) + 0.5)
}

// costTables has the cost of a bit and of a vector for each quantizer.
type costTables struct {
	lambda  [maxQPMax + 1]float64 // The cost in units of the SAD or the SATD.
	lambda2 [maxQPMax + 1]float64 // The cost in units of the squared error.
	vectors [maxQPMax + 1]struct {
		once  sync.Once
		costs []uint16
	}
}

// standardCosts has the costs for pixels with 8, 10 and 12 bits.
var standardCosts = func() (list [3]*costTables) {
	for i := range list {
		list[i] = &costTables{lambda2: lambda2Tables[i]}
		for qp := range list[i].lambda {
			// The original tables have four digits after the point.
			lambda := math.Exp2(float64(qp)/6-2) * float64(int(1)<<(2*i))
			list[i].lambda[qp] = math.Round(float64(lambda*1e4)) / 1e4
		}
	}
	return list
}()

// vectorCosts returns the costs of the differences between a vector and its prediction. The table has the same order as
// vectorBits.
//
// Parameters:
//   - qp: The quantizer.
func (t *costTables) vectorCosts(qp int) []uint16 {
	v := &t.vectors[qp]
	v.once.Do(func() {
		bits, lambda := vectorBits(), t.lambda[qp]
		v.costs = make([]uint16, len(bits))
		for i, b := range bits {
			v.costs[i] = uint16(min(float64(float64(b)*lambda)+0.5, maxVectorCost))
		}
	})
	return v.costs
}

// rateCost calculates the cost of an encoded block from its error and its number of bits. All factors have 8 bits for the
// fraction.
type rateCost struct {
	tables        *costTables
	lambda2       uint64
	lambda        uint64
	chromaWeights [2]uint32 // The factors for the errors of the color planes.
	psyBase       uint32    // The strength of the model of the visible structure, with 16 bits for the fraction.
	psy           uint32    // The same strength for the current slice and quantizer.
	narrow        bool      // The errors have 32 bits, as in the original encoder for pixels with 8 bits.
	ssim          bool      // The cost uses a measure of the similarity.
	qp            int
}

// initialize prepares the costs.
//
// Parameters:
//   - p: The settings.
func (r *rateCost) initialize(p *Parameters) {
	r.tables, r.ssim, r.narrow = p.costs, p.SSIMRD, p.BitDepth == 8
	r.psyBase = uint32(math.Floor(float64(65536*p.PsyRD) * 0.33))
}

// setQP selects the quantizer.
//
// Parameters:
//   - s: The slice.
//   - qp: The quantizer. It can be larger than the largest quantizer of a stream.
func (r *rateCost) setQP(s *slice, qp int) {
	r.qp = qp
	r.setLambda(r.tables.lambda2[qp], r.tables.lambda[qp])
	r.psy = (r.psyBase * [3]uint32{300, 256, 96}[s.kind]) >> 8
	if qp >= 40 {
		r.psy = r.psy * uint32(max(0, (qpMaxSpec-qp)*23)) >> 8
	}
	for i := range r.chromaWeights {
		chroma := qp + s.pps.chromaOffset[i] + s.chromaOffset[i]
		if s.sps.chromaFormat == chroma420 {
			chroma = int(chromaScale[clip3(qpMin, maxQPMax, chroma)])
		} else {
			chroma = clip3(qpMin, qpMaxSpec, chroma)
		}
		r.chromaWeights[i] = uint32(chromaLambda2Offsets[min(qp-chroma+12, len(chromaLambda2Offsets)-1)])
	}
}

// setLambda sets the cost of a bit.
//
// Parameters:
//   - lambda2: The cost in units of the squared error.
//   - lambda: The cost in units of the SAD or the SATD.
func (r *rateCost) setLambda(lambda2, lambda float64) {
	r.lambda2, r.lambda = uint64(math.Floor(256*lambda2)), uint64(math.Floor(256*lambda))
}

// cost returns the cost for a squared error.
//
// Parameters:
//   - distortion: The squared error.
//   - bits: The number of bits.
func (r *rateCost) cost(distortion uint64, bits uint32) uint64 {
	return distortion + (uint64(bits)*r.lambda2+128)>>8
}

// psyCost returns the cost for a squared error and the change of the visible structure.
//
// Parameters:
//   - distortion, bits: Refer to cost.
//   - change: The change of the visible structure.
func (r *rateCost) psyCost(distortion uint64, bits, change uint32) uint64 {
	return distortion + (r.lambda*uint64(r.psy)*uint64(change))>>24 + (uint64(bits)*r.lambda2)>>8
}

// ssimCost returns the cost for a squared error and the change of the similarity.
//
// Parameters:
//   - distortion, bits: Refer to cost.
//   - change: The change of the similarity.
func (r *rateCost) ssimCost(distortion uint64, bits, change uint32) uint64 {
	return distortion + (r.lambda*uint64(change))>>14 + (uint64(bits)*r.lambda2)>>8
}

// total returns the cost for a squared error and the change that the encoder measures.
//
// Parameters:
//   - distortion, bits: Refer to cost.
//   - change: The change of the visible structure or of the similarity.
func (r *rateCost) total(distortion uint64, bits, change uint32) uint64 {
	switch {
	case r.psy != 0:
		return r.psyCost(distortion, bits, change)
	case r.ssim:
		return r.ssimCost(distortion, bits, change)
	}
	return r.cost(distortion, bits)
}

// sadCost returns the cost for a SAD or a SATD.
//
// Parameters:
//   - distortion: The SAD or the SATD.
//   - bits: The number of bits.
func (r *rateCost) sadCost(distortion, bits uint32) uint64 {
	return uint64(distortion + r.bitsCost(bits))
}

// bitsCost returns the cost of a number of bits in units of the SAD or the SATD.
//
// Parameters:
//   - bits: The number of bits.
func (r *rateCost) bitsCost(bits uint32) uint32 { return uint32((uint64(bits)*r.lambda + 128) >> 8) }

// scaleChroma changes the error of a color plane to the units of the brightness.
//
// Parameters:
//   - plane: The number of the plane.
//   - distortion: The squared error.
func (r *rateCost) scaleChroma(plane int, distortion uint64) uint64 {
	scaled := (distortion*uint64(r.chromaWeights[plane-1]) + 128) >> 8
	if r.narrow {
		return uint64(uint32(scaled))
	}
	return scaled
}

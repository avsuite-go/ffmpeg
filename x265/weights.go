// The selection of the weights of the references in the x265 encoder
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

// Ported to Go from encoder/weightPrediction.cpp in x265 4.2, commit e444744c.

package x265

import "math"

const (
	lookaheadQP         = 12 // The quantizer for the costs in the lookahead, for 8 bits.
	smallestScaleChange = 1.0 / 128
)

// weightFinder finds the weights for the references of a frame. It compares the source pictures, because the decoded
// pictures are not always ready.
type weightFinder[P sample] struct {
	params   *Parameters
	moved    []P // The reference after the compensation of the motion.
	weighted []P // The reference with a weight.
	memory   interpolationMemory
	frame    *frame[P]
}

// weightInput has the pixels for the analysis of one plane.
type weightInput[P sample] struct {
	source, ref   []P
	stride        int
	width, height int
	luma          bool
}

// find selects the weights of the first reference in each list and puts them into the slice.
//
// Parameters:
//   - f: The frame.
func (w *weightFinder[P]) find(f *frame[P]) {
	s, p := f.data.slice, w.params
	w.frame = f
	source := &f.source.planes[0]
	if size := source.stride * source.height; len(w.moved) < size {
		w.moved, w.weighted = make([]P, size), make([]P, size)
	}
	chromaBits, lumaBits := 7, 7
	pixels := roundUp(source.width, 16) * roundUp(source.height, 16)
	planes := f.source.planeCount()
	var table [2][maxReferences][3]weight
	for list := range 2 - toInt(s.kind == sliceP) {
		weights, ref := &table[list][0], f.references[list][0]
		var scale, means, refMeans [3]float32
		for i := range planes {
			count := pixels
			if i != 0 {
				count >>= f.source.shiftX + f.source.shiftY
			}
			weights[i] = weight{scale: 1}
			// The original encoder uses the reference for the test in both lines.
			zero := uint64(toInt(ref.low.squares[i] == 0))
			scale[i] = float32(math.Sqrt(float64(float32(f.low.squares[i]+zero) / float32(ref.low.squares[i]+zero))))
			depth := float32(int(1) << (p.BitDepth - 8))
			means[i] = float32(float32(f.low.sums[i])/float32(count)) / depth
			refMeans[i] = float32(float32(ref.low.sums[i])/float32(count)) / depth
		}
		for list == 0 && chromaBits > 0 {
			if limit := float32(127) / float32(int(1)<<chromaBits); scale[1] < limit && scale[2] < limit {
				break
			}
			chromaBits--
		}
		weights[1] = weight{scale: 1 << chromaBits, log2Denominator: chromaBits}
		weights[2] = weights[1]
		var vectors []vector
		for i := range planes {
			if i != 0 && !weights[0].present {
				break
			}
			to, bits := &weights[i], lumaBits
			if i != 0 {
				bits = chromaBits
			}
			off := weight{scale: 1 << bits, log2Denominator: bits}
			same := math.Abs(float64(1-scale[i])) < smallestScaleChange
			if math.Abs(float64(refMeans[i]-means[i])) < 0.5 && same {
				*to = off
				continue
			}
			first := int(float32(scale[i]*float32(int(1)<<bits)) + 0.5)
			if i != 0 {
				if first = clip3(0, 255, first); first > 127 {
					continue
				}
				to.scale = first
			} else {
				to.setFromScale(first, 0, bits, list == 0)
				if distance := abs(s.order - ref.order); distance <= p.BFrames+1 && f.low.searched[list][distance] {
					vectors = f.low.vectors[list][distance]
					ref.extendChroma()
				}
			}
			in := w.input(ref, i, vectors)
			*to = w.selectWeight(&in, *to, off, means[i], refMeans[i], list)
		}
		if weights[0].present && weights[1].present != weights[2].present {
			// The two color planes must have the same state.
			if weights[1].present {
				weights[2] = weights[1]
			} else {
				weights[1] = weights[2]
			}
		}
		lumaBits, chromaBits = weights[0].log2Denominator, weights[1].log2Denominator
		for i := 1; i < s.count[list]; i++ {
			table[list][i][0] = weight{scale: 1 << lumaBits, log2Denominator: lumaBits}
			table[list][i][1] = weight{scale: 1 << chromaBits, log2Denominator: chromaBits}
			table[list][i][2] = table[list][i][1]
		}
	}
	s.weights = table
}

// extendChroma makes the margins of the color planes in the source picture.
func (f *frame[P]) extendChroma() {
	f.extendOnce.Lock()
	defer f.extendOnce.Unlock()
	if f.chromaExtended || f.source.format == chroma400 {
		return
	}
	f.chromaExtended = true
	f.source.planes[1].extend()
	f.source.planes[2].extend()
}

// input prepares the pixels for the analysis of a plane.
//
// Parameters:
//   - ref: The reference.
//   - plane: The number of the plane.
//   - vectors: The vectors from the lookahead, or nil if there are no vectors.
func (w *weightFinder[P]) input(ref *frame[P], plane int, vectors []vector) weightInput[P] {
	if plane == 0 {
		a, b := &w.frame.planes[0], &ref.planes[0]
		in := weightInput[P]{a.pix[a.origin:], b.pix[b.origin:], a.stride, a.width, a.height, true}
		if vectors != nil {
			w.moveLuma(ref, vectors)
			in.ref = w.moved
		}
		return in
	}
	pic := w.frame.source
	a, b := &pic.planes[plane], &ref.source.planes[plane]
	// The incomplete blocks at the sides are not in the analysis.
	width, height := pic.planes[0].width&^15>>pic.shiftX, pic.planes[0].height&^15>>pic.shiftY
	in := weightInput[P]{a.pix[a.origin:], b.pix[b.origin:], a.stride, width, height, false}
	if vectors != nil {
		w.moveChroma(ref, plane, vectors, width, height)
		in.ref = w.moved
	}
	return in
}

// moveLuma makes a prediction of the picture of half the size.
//
// Parameters:
//   - ref: The reference.
//   - vectors: The vectors of the blocks.
func (w *weightFinder[P]) moveLuma(ref *frame[P], vectors []vector) {
	size, low := lowResCUSize, &ref.planes[0]
	for y := 0; y < low.height; y += size {
		for x := 0; x < low.width; x += size {
			mv := vectors[0].clipped(vector{int32(-x-8) * 4, int32(-y-8) * 4},
				vector{int32(low.width-x-1+8) * 4, int32(low.height-y-1+8) * 4})
			vectors = vectors[1:]
			copyLow(w.moved[y*low.stride+x:], low.stride, &ref.planes, x, y, mv)
		}
	}
}

// copyLow makes a prediction of a block in a picture of half the size.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - planes: The picture of half the size and the pictures at half positions.
//   - x, y: The position of the block.
//   - mv: The vector, in quarters of a pixel.
func copyLow[P sample](dst []P, stride int, planes *[4]plane[P], x, y int, mv vector) {
	at := func(mv vector) []P {
		p := &planes[mv.y&2|mv.x&2>>1]
		return p.pix[p.at(x+int(mv.x>>2), y+int(mv.y>>2)):]
	}
	from := planes[0].stride
	if (mv.x|mv.y)&1 == 0 {
		copyBlock(dst, stride, at(mv), from, lowResCUSize, lowResCUSize)
		return
	}
	fastest[P]().mean(dst, stride, at(mv), from, at(vector{mv.x + mv.x&1, mv.y + mv.y&1}), from, lowResCUSize, lowResCUSize)
}

// moveChroma makes a prediction of a color plane from the vectors for the picture of half the size.
//
// Parameters:
//   - ref: The reference.
//   - plane: The number of the plane.
//   - vectors: The vectors of the blocks.
//   - width, height: The size of the prediction.
func (w *weightFinder[P]) moveChroma(ref *frame[P], plane int, vectors []vector, width, height int) {
	pic, low := ref.source, &ref.low
	from := &pic.planes[plane]
	blockW, blockH := 16>>pic.shiftX, 16>>pic.shiftY
	for y := 0; y < height; y += blockH {
		// The original encoder multiplies the number of the row of pixels, not the number of the row of blocks. Thus
		// most blocks use the vector of an incorrect block, or no vector.
		block := y * low.columns
		for x := 0; x < width; x, block = x+blockW, block+1 {
			to, at := w.moved[y*from.stride+x:], from.at(x, y)
			if x >= low.columns || y >= low.rows {
				copyBlock(to, from.stride, from.pix[at:], from.stride, blockW, blockH)
				continue
			}
			mv := vectors[block].shl(1)
			mv = vector{mv.x >> pic.shiftX, mv.y >> pic.shiftY}.clipped(vector{int32(-x-8) * 4, int32(-y-8) * 4},
				vector{int32(width-x-1+8) * 4, int32(height-y-1+8) * 4})
			at += int(mv.y>>2)*from.stride + int(mv.x>>2)
			var across, down *interpolationFilter
			if mv.x&7 != 0 {
				across = &chromaFilters[mv.x&7]
			}
			if mv.y&7 != 0 {
				down = &chromaFilters[mv.y&7]
			}
			fastest[P]().interpolate(to, from.stride, from.pix, at, from.stride, across, down, blockW, blockH, w.params.BitDepth, &w.memory)
		}
	}
}

// cost returns the difference between the source and the reference.
//
// Parameters:
//   - in: The pixels.
//   - with: The weight, or nil for no weight.
func (w *weightFinder[P]) cost(in *weightInput[P], with *weight) (cost uint32) {
	ref := in.ref
	if with != nil {
		fastest[P]().weigh(w.weighted, ref, in.stride, in.width, in.height, with.factors(w.params.BitDepth), w.params.BitDepth)
		ref = w.weighted
	}
	size, block := 8, 0
	if !in.luma && w.frame.source.format == chroma444 {
		size = 16
	}
	for y := 0; y < in.height; y += size {
		for x := 0; x < in.width; x += size {
			at := y*in.stride + x
			difference := fastest[P]().satd(ref[at:], in.stride, in.source[at:], in.stride, size, size)
			if in.luma {
				difference = min(difference, int(w.frame.low.intraCosts[block]))
				block++
			}
			cost += uint32(difference)
		}
	}
	return cost
}

// factors returns the values for the calculation of pixels with a weight.
//
// Parameters:
//   - depth: The number of bits of a pixel.
func (w *weight) factors(depth int) weighting {
	round, correction := 0, interpolationPrecision-depth
	if w.log2Denominator != 0 {
		round = 1 << (w.log2Denominator - 1)
	}
	return weighting{w.scale, round << correction, w.log2Denominator + correction, w.offset << (depth - 8)}
}

// headerCost returns the cost of the bits of a weight in the header of a slice.
//
// Parameters:
//   - with: The weight.
//   - luma: True for the plane of the brightness.
func (w *weightFinder[P]) headerCost(with *weight, luma bool) uint32 {
	lambda, planes := int(w.params.costs.lambda[lookaheadQP+6*(w.params.BitDepth-8)]), 2
	if !luma {
		// The color planes have the full size.
		lambda, planes = lambda*4, 1
	}
	signed := func(v int) int {
		if v <= 0 {
			return unsignedBits(-v * 2)
		}
		return unsignedBits(v*2 - 1)
	}
	return uint32(lambda * (10 + unsignedBits(with.log2Denominator)*planes + 2*(signed(with.scale)+signed(with.offset))))
}

// unsignedBits returns the number of bits of an exp-Golomb code.
//
// Parameters:
//   - v: The number.
func unsignedBits(v int) int { return 2*bitLength(uint32(v)+1) + 1 }

// selectWeight examines the weights near the estimate and returns the best one.
//
// Parameters:
//   - in: The pixels.
//   - start: The estimate.
//   - off: The result if no weight is better than the reference without a weight.
//   - mean, refMean: The mean values of the source and of the reference.
//   - list: The number of the list.
func (w *weightFinder[P]) selectWeight(in *weightInput[P], start, off weight, mean, refMean float32, list int) weight {
	before := w.cost(in, nil)
	if before == 0 {
		return off
	}
	const scaleDistance, offsetDistance = 4, 2
	bits, lowest, found := start.log2Denominator, before, false
	best, unit := weight{scale: start.scale, log2Denominator: bits, present: true}, float32(int(1)<<start.log2Denominator)
	for scale := clip3(0, 127, start.scale-scaleDistance); scale <= clip3(0, 127, start.scale+scaleDistance); scale++ {
		if change := scale - 1<<bits; change > 127 || change <= -128 {
			continue
		}
		now := scale
		offset := int(float32(mean-float32(float32(refMean*float32(now))/unit)) + 0.5)
		if offset < -128 || offset > 127 {
			offset = clip3(-128, 127, offset)
			now = clip3(0, 127, int(float32(float32(unit*(mean-float32(offset)))/refMean)+0.5))
		}
		first := clip3(-128, 127, offset-offsetDistance)
		for o := first; o <= clip3(-128, 127, offset+offsetDistance); o++ {
			try := weight{scale: now, log2Denominator: bits, offset: o, present: true}
			if cost := w.cost(in, &try) + w.headerCost(&try, in.luma); cost < lowest {
				lowest, best, found = cost, try, true
			}
			if best.offset == first && o != first {
				break
			}
		}
	}
	if in.luma && list == 0 {
		best.simplify()
	}
	// This is the difference that the header has for the color planes.
	change := best.offset - (128 - (128*best.scale)>>best.log2Denominator)
	if !found || best.scale == 1<<best.log2Denominator && best.offset == 0 || float32(lowest)/float32(before) > 0.998 ||
		!in.luma && (change < -512 || change > 511) {
		return off
	}
	return best
}

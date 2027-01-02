// The estimate of the costs in the lookahead of the x265 encoder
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

// Ported to Go from encoder/slicetype.cpp in x265 4.2, commit e444744c.

package x265

import (
	"math"
	"sync"
	"sync/atomic"
)

const (
	lookaheadRange   = 16 // The distance for the search of a vector, in pixels of the picture of half the size.
	lowResPenalty    = 4  // The smallest cost of a block. It prevents problems of the rate control with blocks without a cost.
	lookaheadSubpel  = 1
	largestBlockCost = 1 << 28
)

// lookaheadWorker has the buffers of one thread of the lookahead.
type lookaheadWorker[P sample] struct {
	search   motionSearch[P]
	weighted [4]plane[P] // A reference with a weight, or empty planes before the first use.
	edges    edgeFinder[P]
	intra    intraMemory[P]

	// These are the predictions of a block: two from other pictures, and their mean.
	pair    [2][lowResCUSize * lowResCUSize]P
	between [lowResCUSize * lowResCUSize]P
}

// parallel does some jobs. Each worker does one job at a time.
//
// Parameters:
//   - jobs: The number of jobs.
//   - do: This function does the job with a number.
func (l *lookahead[P]) parallel(jobs int, do func(w *lookaheadWorker[P], job int)) {
	count := min(len(l.workers), jobs)
	if count <= 1 {
		for job := range jobs {
			do(l.workers[0], job)
		}
		return
	}
	var next atomic.Int32
	var group sync.WaitGroup
	for _, w := range l.workers[:count] {
		group.Go(func() {
			for {
				job := int(next.Add(1)) - 1
				if job >= jobs {
					return
				}
				do(w, job)
			}
		})
	}
	group.Wait()
}

// costSums has the sums of the costs of some blocks.
type costSums struct {
	cost        int // The sum with a constant quantizer.
	adaptive    int // The sum with the adaptive quantizer.
	intraBlocks int // The number of blocks with a prediction from the same picture.
}

// costJob is the estimate of the cost of a frame with one or two references.
type costJob[P sample] struct {
	frame     *frame[P]
	refs      [2]*frame[P]
	weighted  *[4]plane[P] // The first reference with a weight, or nil.
	distances [2]int       // The distances to the references. The second distance is 0 if the frame has one reference.
	search    [2]bool      // True if the vectors are not ready.
}

// frameJob is a request for the cost of a frame. The values are the positions of the references and of the frame in a
// list of frames.
type frameJob struct{ before, after, at int }

// isCostReady returns true if the cost of a frame is known.
//
// Parameters:
//   - before, after: The distances to the references.
func (l *lowResolution) isCostReady(before, after int) bool {
	return l.costs[before][after] >= 0 && l.rowCosts[before][after][0] != -1
}

// cost returns the estimate of the cost of a frame.
//
// Parameters:
//   - frames: The list of frames.
//   - before, after: The positions of the references. If "after" is equal to "at", the frame has one reference. If
//     "before" is also equal to "at", the frame has no reference.
//   - at: The position of the frame.
func (l *lookahead[P]) cost(frames []*frame[P], before, after, at int) int64 {
	return l.estimate(l.workers[0], frames, frameJob{before, after, at}, true)
}

// costWithPenalty returns the cost of a frame. The cost is larger if the frame has many blocks without a reference.
//
// Parameters:
//   - frames, before, after, at: Refer to cost.
func (l *lookahead[P]) costWithPenalty(frames []*frame[P], before, after, at int) int64 {
	cost := l.cost(frames, before, after, at)
	return cost + cost*int64(frames[at].low.intraBlocks[at-before])/int64(l.scored*8)
}

// costsOf calculates the costs of many frames in parallel.
//
// Parameters:
//   - frames: The list of frames.
//   - jobs: The costs to calculate.
func (l *lookahead[P]) costsOf(frames []*frame[P], jobs []frameJob) {
	l.parallel(len(jobs), func(w *lookaheadWorker[P], i int) { l.estimate(w, frames, jobs[i], false) })
}

// estimate calculates the cost of a frame if it is not known.
//
// Parameters:
//   - w: The worker.
//   - frames: The list of frames.
//   - job: The frame and its references.
//   - divide: True to use all workers for parts of the frame.
func (l *lookahead[P]) estimate(w *lookaheadWorker[P], frames []*frame[P], job frameJob, divide bool) int64 {
	f := frames[job.at]
	low, before, after := &f.low, job.at-job.before, job.after-job.at
	if low.isCostReady(before, after) {
		return low.costs[before][after]
	}
	j := costJob[P]{
		frame: f, refs: [2]*frame[P]{frames[job.before], frames[job.after]}, distances: [2]int{before, after},
		search: [2]bool{!low.searched[0][before], after > 0 && !low.searched[1][after]},
	}
	if l.params.WeightedP && j.search[0] {
		j.weighted = w.findWeight(f, j.refs[0], l.params.BitDepth)
	}
	var total costSums
	if divide && l.slices > 1 && (after > 0 || j.search[0]) {
		sums := make([]costSums, l.slices)
		l.parallel(l.slices, func(w *lookaheadWorker[P], i int) {
			last := l.rowsInSlice * (i + 1)
			if i == l.slices-1 {
				last = l.rows
			}
			sums[i] = l.estimateRows(w, &j, l.rowsInSlice*i, last)
		})
		for _, s := range sums {
			total.cost, total.adaptive, total.intraBlocks = total.cost+s.cost, total.adaptive+s.adaptive, total.intraBlocks+s.intraBlocks
		}
	} else {
		total = l.estimateRows(w, &j, 0, l.rows)
	}
	for i, search := range j.search {
		if search {
			low.searched[i][j.distances[i]] = true
		}
	}
	score := int64(total.cost)
	if after > 0 {
		score = score * 100 / int64(130+l.params.BBias)
	} else {
		low.intraBlocks[before] += total.intraBlocks
	}
	low.costs[before][after], low.costsAdaptive[before][after] = score, int64(total.adaptive)
	return score
}

// estimateRows calculates the cost of some rows of blocks.
//
// Parameters:
//   - w: The worker.
//   - j: The frame and its references.
//   - first, last: The range of rows. The last row is not in the range.
func (l *lookahead[P]) estimateRows(w *lookaheadWorker[P], j *costJob[P], first, last int) (sums costSums) {
	rows := j.frame.low.rowCosts[j.distances[0]][j.distances[1]]
	for y := last - 1; y >= first; y-- {
		rows[y] = 0
		for x := l.columns - 1; x >= 0; x-- {
			l.estimateBlock(w, j, x, y, y == last-1, &sums)
		}
	}
	return sums
}

// isScored returns true if a block is in the cost of the frame. The estimates for the blocks at the sides are not
// accurate.
//
// Parameters:
//   - x, y: The position of the block.
func (l *lookahead[P]) isScored(x, y int) bool {
	return x > 0 && x < l.columns-1 && y > 0 && y < l.rows-1 || l.columns <= 2 || l.rows <= 2
}

// adapt returns the cost of a block with the adaptive quantizer.
//
// Parameters:
//   - low: The data of the frame.
//   - block: The number of the block.
//   - cost: The cost with a constant quantizer.
func (l *lookahead[P]) adapt(low *lowResolution, block, cost int) int {
	scales := low.inverseScales
	if scales == nil {
		return cost
	}
	if l.params.Rate.QuantGroupSize == 8 {
		scales = low.halfScales
	}
	return int((int32(cost)*scales[block] + 128) >> 8)
}

// estimateBlock calculates the cost of a block. The order of the blocks is from the end to the start, because the order
// in the encoder is the opposite.
//
// Parameters:
//   - w: The worker.
//   - j: The frame and its references.
//   - x, y: The position of the block.
//   - last: True for the last row.
//   - sums: The function adds the cost to these sums.
func (l *lookahead[P]) estimateBlock(w *lookaheadWorker[P], j *costJob[P], x, y int, last bool, sums *costSums) {
	low, block := &j.frame.low, y*l.columns+x
	both := j.distances[1] > 0
	px, py := x*lowResCUSize, y*lowResCUSize
	m := &w.search
	if both || j.search[0] {
		m.setLowSource(&j.frame.planes[0], px, py, searchHexagon, lookaheadSubpel)
	}
	best, lists := largestBlockCost, 0
	for list := range 1 + toInt(both) {
		cost := &low.vectorCosts[list][j.distances[list]][block]
		if j.search[list] {
			*cost = int32(l.searchBlock(m, j, list, x, y, last))
		}
		if int(*cost) < best {
			best, lists = int(*cost), list+1
		}
	}
	if both {
		pair, between := &w.pair, &w.between
		examine := func(mv0, mv1 vector) {
			for i, mv := range [2]vector{mv0, mv1} {
				copyLow(pair[i][:], lowResCUSize, &j.refs[i].planes, px, py, mv)
			}
			fastest[P]().mean(between[:], lowResCUSize, pair[0][:], lowResCUSize, pair[1][:], lowResCUSize, lowResCUSize, lowResCUSize)
			if cost := m.difference(between[:], lowResCUSize, true); cost < best {
				best, lists = cost, 3
			}
		}
		examine(low.vectors[0][j.distances[0]][block], low.vectors[1][j.distances[1]][block])
		examine(vector{}, vector{})
		best += lowResPenalty
	} else {
		best += lowResPenalty
		if intra := int(low.intraCosts[block]); intra < best {
			best, lists = intra, 0
		}
	}
	adaptive := best
	if l.isScored(x, y) {
		adaptive = l.adapt(low, block, best)
		sums.cost += best
		sums.adaptive += adaptive
		sums.intraBlocks += toInt(lists == 0 && !both)
	}
	low.rowCosts[j.distances[0]][j.distances[1]][y] += int32(adaptive)
	low.blockCosts[j.distances[0]][j.distances[1]][block] = uint16(min(best, lowResCostMask) | lists<<lowResCostShift)
}

// searchBlock finds the vector of a block and returns its cost.
//
// Parameters:
//   - m: The search. It has the pixels of the block.
//   - j: The frame and its references.
//   - list: The number of the reference.
//   - x, y, last: Refer to estimateBlock.
func (l *lookahead[P]) searchBlock(m *motionSearch[P], j *costJob[P], list, x, y int, last bool) int {
	vectors, block := j.frame.low.vectors[list][j.distances[list]], y*l.columns+x
	both := j.distances[1] > 0
	if list == 0 && j.weighted != nil {
		m.setLowReference(j.weighted)
	} else {
		m.setLowReference(&j.refs[list].planes)
	}
	var candidates [4]vector
	near := candidates[:0]
	if x < l.columns-1 {
		near = append(near, vectors[block+1])
	}
	if !last {
		below := block + l.columns
		near = append(near, vectors[below])
		if x > 0 {
			near = append(near, vectors[below-1])
		}
		if x < l.columns-1 {
			near = append(near, vectors[below+1])
		}
	}
	var predicted vector
	lowest, still := math.MaxInt, math.MaxInt
	for _, mv := range near {
		cost := m.compareLow(mv, true)
		if cost < lowest {
			lowest, predicted = cost, mv
		}
		if predicted.isZero() && both {
			still = cost
		}
	}
	lowLimit := vector{int32(-x*lowResCUSize - 8), int32(-y*lowResCUSize - 8)}
	high := vector{int32((l.columns-x-1)*lowResCUSize + 8), int32((l.rows-y-1)*lowResCUSize + 8)}
	mv, cost := m.search(lowLimit, high, predicted, nil, lookaheadRange, l.params.Slices)
	if still < 64 && still < cost {
		mv, cost = vector{}, still
	}
	vectors[block] = mv
	return cost
}

// findWeight selects a weight for a reference in the lookahead. It returns the reference with the weight, or nil if the
// reference without a weight is better.
//
// Parameters:
//   - f: The frame.
//   - ref: The reference.
//   - depth: The number of bits of a pixel.
func (w *lookaheadWorker[P]) findWeight(f, ref *frame[P], depth int) *[4]plane[P] {
	low, size := &f.low, float32(f.low.width*f.low.height)
	scale := float32(1)
	if low.squares[0] != 0 && ref.low.squares[0] != 0 {
		scale = float32(math.Sqrt(float64(float32(low.squares[0]) / float32(ref.low.squares[0]))))
	}
	unit := float32(int(1) << (depth - 8))
	mean, refMean := float32(float32(low.sums[0])/size)/unit, float32(float32(ref.low.sums[0])/size)/unit
	if math.Abs(float64(refMean-mean)) < 0.5 && math.Abs(float64(1-scale)) < smallestScaleChange {
		return nil
	}
	var try weight
	try.setFromScale(int(float32(scale*128)+0.5), 0, 7, true)
	before := w.weightCost(f, ref, nil, depth)
	if before == 0 {
		return nil
	}
	one := float32(int(1) << try.log2Denominator)
	offset := int(float32(mean-float32(float32(refMean*float32(try.scale))/one)) + 0.5)
	if offset < -128 || offset > 127 {
		offset = clip3(-128, 127, offset)
		try.scale = clip3(0, 127, int(float32(float32(one*(mean-float32(offset)))/refMean)+0.5))
	}
	try.offset = offset
	cost := w.weightCost(f, ref, &try, depth)
	if cost >= before {
		return nil
	}
	try.simplify()
	if try.scale == 1<<try.log2Denominator && try.offset == 0 || float32(cost)/float32(before) > 0.998 {
		return nil
	}
	for i := range w.weighted {
		w.applyWeight(ref, i, &try, depth)
	}
	return &w.weighted
}

// simplify decreases the number of bits for the fraction of a weight if the value does not change.
func (w *weight) simplify() {
	for w.log2Denominator > 0 && w.scale&1 == 0 && w.scale != 0 {
		w.log2Denominator--
		w.scale >>= 1
	}
}

// applyWeight makes a copy of one plane of a reference with a weight.
//
// Parameters:
//   - ref: The reference.
//   - i: The number of the plane.
//   - with: The weight.
//   - depth: The number of bits of a pixel.
func (w *lookaheadWorker[P]) applyWeight(ref *frame[P], i int, with *weight, depth int) {
	from, to := &ref.planes[i], &w.weighted[i]
	if len(to.pix) == 0 {
		*to = *from
		to.pix = make([]P, len(from.pix))
	}
	fastest[P]().weigh(to.pix, from.pix, from.stride, from.stride, len(from.pix)/from.stride, with.factors(depth), depth)
}

// weightCost returns the difference between a frame and a reference in the lookahead.
//
// Parameters:
//   - f: The frame.
//   - ref: The reference.
//   - with: The weight, or nil for no weight.
//   - depth: The number of bits of a pixel.
func (w *lookaheadWorker[P]) weightCost(f, ref *frame[P], with *weight, depth int) (cost uint32) {
	a, b := &f.planes[0], &ref.planes[0]
	if with != nil {
		w.applyWeight(ref, 0, with, depth)
		b = &w.weighted[0]
	}
	block := 0
	for y := 0; y < a.height; y += lowResCUSize {
		for x := 0; x < a.width; x += lowResCUSize {
			at := a.at(x, y)
			difference := fastest[P]().satd(b.pix[at:], a.stride, a.pix[at:], a.stride, lowResCUSize, lowResCUSize)
			cost += uint32(min(difference, int(f.low.intraCosts[block])))
			block++
		}
	}
	return cost
}

// estimateIntra calculates the cost of a frame without a reference.
//
// Parameters:
//   - w: The worker.
//   - f: The frame.
func (l *lookahead[P]) estimateIntra(w *lookaheadWorker[P], f *frame[P]) {
	const size = lowResCUSize
	p, low, from := l.params, &f.low, &f.planes[0]
	penalty := 5*int(p.costs.lambda[lookaheadQP+6*(p.BitDepth-8)]) + lowResPenalty
	limit := 1<<p.BitDepth - 1
	var source, prediction [size * size]P
	var edges [2][4*size + 2]P // The samples near the block, and the same samples after a small filter.
	var sums costSums
	for y := range l.rows {
		row := 0
		for x := range l.columns {
			at := from.at(x*size, y*size)
			copyBlock(source[:], size, from.pix[at:], from.stride, size, size)
			corner := at - from.stride - 1
			copy(edges[0][:2*size+1], from.pix[corner:])
			for i := 1; i <= 2*size; i++ {
				edges[0][2*size+i] = from.pix[corner+i*from.stride]
			}
			smoothEdge(edges[1][:], edges[0][:], size)
			try := func(mode int, smooth bool) int {
				predictIntra(prediction[:], size, edges[toInt(smooth)][:], size, mode, true, limit, &w.intra)
				return fastest[P]().satd(source[:], size, prediction[:], size, size, size)
			}
			cost, mode := try(modeDC, false), modeDC
			if c := try(modePlanar, true); c < cost {
				cost, mode = c, modePlanar
			}
			// The search examines some directions first, and then the directions near the best one.
			angle, lowest := 4, math.MaxInt
			examine := func(mode int) {
				if c := try(mode, intraFilterFlags[mode]&size != 0); c < lowest {
					lowest, angle = c, mode
				}
			}
			for mode := 5; mode < intraModes; mode += 5 {
				examine(mode)
			}
			for distance := 2; distance >= 1; distance-- {
				center := angle
				examine(center - distance)
				examine(center + distance)
			}
			if lowest < cost {
				cost, mode = lowest, angle
			}
			cost += penalty
			block := y*l.columns + x
			low.blockCosts[0][0][block] = uint16(min(cost, lowResCostMask))
			low.intraCosts[block], low.intraModes[block] = int32(cost), uint8(mode)
			adaptive := cost
			if l.isScored(x, y) {
				adaptive = l.adapt(low, block, cost)
				sums.cost += cost
				sums.adaptive += adaptive
			}
			row += adaptive
		}
		low.rowCosts[0][0][y] = int32(row)
	}
	low.costs[0][0], low.costsAdaptive[0][0] = int64(sums.cost), int64(sums.adaptive)
}

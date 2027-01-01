// The tree of the references in the lookahead of the x265 encoder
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

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// frameDuration returns the duration of a frame in seconds.
func (p *Parameters) frameDuration() float64 {
	return float64(p.FrameRateDen) / float64(p.FrameRateNum)
}

// limitDuration moves the duration of a frame into the range that the encoder can use.
//
// Parameters:
//   - seconds: The duration.
func limitDuration(seconds float64) float64 { return clip3(0.01, 1, seconds) }

// makeTree changes the quantizer of the blocks that later frames refer to. It starts at the last frame, and it moves
// the value of each block to the references.
//
// Parameters:
//   - frames: The list of frames. The first frame is the last frame with a decision.
//   - count: The number of frames after the first frame.
//   - intra: True if the first frame is a key frame.
func (l *lookahead[P]) makeTree(frames []*frame[P], count int, intra bool) {
	p, first := l.params, toInt(!intra)
	total := 0.0
	for range count + 1 {
		total += p.frameDuration()
	}
	duration := total / float64(count+1)
	i := count
	for i > 0 && frames[i].low.kind == typeB {
		i--
	}
	last, between := i, 0
	switch {
	case p.Lookahead == 0:
		low := &frames[0].low
		if intra {
			clear(low.propagated)
			copy(low.treeOffsets, low.aqOffsets)
			return
		}
		low.propagated, frames[last].low.propagated = frames[last].low.propagated, low.propagated
		clear(low.propagated)
	case last < first:
		return
	default:
		clear(frames[last].low.propagated)
	}
	for i--; i >= first; i-- {
		current := i
		for frames[current].low.kind == typeB && current > 0 {
			current--
		}
		if current < first {
			break
		}
		l.cost(frames, current, last, last)
		clear(frames[current].low.propagated)
		between = last - current - 1
		middle := -1
		if p.BPyramid && between > 1 {
			middle = (between+1)/2 + current
			l.cost(frames, current, last, middle)
			clear(frames[middle].low.propagated)
		}
		for ; i > current; i-- {
			before, after := current, last
			switch {
			case i == middle:
				continue
			case middle >= 0 && i > middle:
				before = middle
			case middle >= 0:
				after = middle
			}
			l.cost(frames, before, after, i)
			l.propagate(frames, duration, before, after, i, false)
		}
		if middle >= 0 {
			l.propagate(frames, duration, current, last, middle, true)
		}
		l.propagate(frames, duration, current, last, last, true)
		last = current
	}
	if p.Lookahead == 0 {
		l.cost(frames, 0, last, last)
		l.propagate(frames, duration, 0, last, last, true)
		a, b := &frames[0].low, &frames[last].low
		a.propagated, b.propagated = b.propagated, a.propagated
	}
	l.finishTree(&frames[last].low, duration)
	if p.BPyramid && between > 1 && p.Rate.VBVBufferSize == 0 {
		l.finishTree(&frames[last+(between+1)/2].low, duration)
	}
}

// propagate moves the value of the blocks of a frame to its references.
//
// Parameters:
//   - frames: The list of frames.
//   - duration: The mean duration of a frame.
//   - before, after: The positions of the references.
//   - at: The position of the frame.
//   - referenced: True if other frames refer to the frame.
func (l *lookahead[P]) propagate(frames []*frame[P], duration float64, before, after, at int, referenced bool) {
	p, low := l.params, &frames[at].low
	refs := [2][]uint16{frames[before].low.propagated, frames[after].low.propagated}
	distances := [2]int{at - before, after - at}
	factor := 32
	if p.WeightedB {
		factor = 64 - ((distances[0]<<8+(after-before)>>1)/(after-before))>>2
	}
	factors := [2]int32{int32(factor), int32(64 - factor)}
	speed := limitDuration(p.frameDuration()) / limitDuration(duration)
	columns, scales := l.columns, low.inverseScales
	if p.Rate.QuantGroupSize == 8 {
		scales = low.halfScales
	}
	// If no frame refers to the frame, its value is always 0. One row is then sufficient.
	if !referenced {
		clear(low.propagated[:columns])
	}
	costs := low.blockCosts[distances[0]][distances[1]]
	for y := range l.rows {
		first, values := y*columns, low.propagated[:columns]
		if referenced {
			values = low.propagated[first:][:columns]
		}
		spreadCosts(l.amounts, values, low.intraCosts[first:], costs[first:], scales[first:], speed)
		for x, amount := range l.amounts {
			if amount <= 0 {
				continue
			}
			lists := int(costs[first+x] >> lowResCostShift)
			for list := range 2 {
				if lists>>list&1 == 0 {
					continue
				}
				part := amount
				if lists == 3 {
					part = (amount*factors[list] + 32) >> 6
				}
				l.spread(refs[list], x, y, low.vectors[list][distances[list]][first+x], part)
			}
		}
	}
	if p.Rate.VBVBufferSize != 0 && p.Lookahead != 0 && referenced {
		l.finishTree(low, duration)
	}
}

// spread adds the value of a block to the four blocks of a reference that its vector touches.
//
// Parameters:
//   - to: The values of the blocks of the reference.
//   - x, y: The position of the block.
//   - mv: The vector.
//   - amount: The value.
func (l *lookahead[P]) spread(to []uint16, x, y int, mv vector, amount int32) {
	add := func(x, y int, v int32) {
		if x >= 0 && x < l.columns && y >= 0 && y < l.rows {
			at := &to[y*l.columns+x]
			*at = uint16(min(int32(*at)+v, 1<<16-1))
		}
	}
	if mv.isZero() {
		add(x, y, amount)
		return
	}
	x, y = x+int(mv.x>>5), y+int(mv.y>>5)
	fx, fy := mv.x&31, mv.y&31
	add(x, y, (amount*((32-fy)*(32-fx))+512)>>10)
	add(x+1, y, (amount*((32-fy)*fx)+512)>>10)
	add(x, y+1, (amount*(fy*(32-fx))+512)>>10)
	add(x+1, y+1, (amount*(fy*fx)+512)>>10)
}

// finishTree calculates the changes of the quantizer from the values of the blocks.
//
// The original encoder also has a correction for references with a weight. But an error in its code makes the correction
// always 0, thus it is not here.
//
// Parameters:
//   - low: The data of the frame.
//   - duration: The mean duration of a frame.
func (l *lookahead[P]) finishTree(low *lowResolution, duration float64) {
	p, small := l.params, l.params.Rate.QuantGroupSize == 8
	speed := int32(float64(limitDuration(duration)/limitDuration(p.frameDuration())) * 256)
	scales, divisor := low.inverseScales, int32(1)
	if small {
		scales, divisor = low.halfScales, 4
	}
	// value returns the logarithm of the value of a block, and false if the block has no cost.
	value := func(block int) (float64, bool) {
		intra := (low.intraCosts[block]/divisor*scales[block] + 128) >> 8
		propagated := (int32(low.propagated[block])/divisor*speed + 128) >> 8
		return libm.Log2(float64(intra+propagated)) - libm.Log2(float64(intra)), intra != 0
	}
	if p.Rate.HEVCAQ {
		l.finishLayers(low, value)
		return
	}
	for block := range l.columns * l.rows {
		ratio, ok := value(block)
		if !ok {
			continue
		}
		change := float64(l.treeStrength * ratio)
		for _, at := range l.partsOf(block, small) {
			low.treeOffsets[at] = low.aqOffsets[at] - change
		}
	}
}

// partsOf returns the positions of the values that a block has in the arrays with the changes of the quantizer.
//
// Parameters:
//   - block: The number of the block.
//   - small: True if the arrays have four values for each block.
func (l *lookahead[P]) partsOf(block int, small bool) []int {
	if !small {
		return append(l.parts[:0], block)
	}
	at, stride := block%l.columns*2+block/l.columns*l.columns*4, l.columns*2
	return append(l.parts[:0], at, at+1, at+stride, at+stride+1)
}

// finishLayers is a version of finishTree for the method of the reference encoder.
//
// Parameters:
//   - low: The data of the frame.
//   - value: This function returns the logarithm of the value of a block.
func (l *lookahead[P]) finishLayers(low *lowResolution, value func(block int) (float64, bool)) {
	p, unit := l.params, l.params.quantUnit()
	columns, values := l.columns, low.treeSmall
	if unit == 8 {
		columns *= 2
		for block := range l.columns * l.rows {
			if ratio, ok := value(block); ok {
				for _, at := range l.partsOf(block, true) {
					values[at] = ratio
				}
			}
		}
	}
	for i := range low.layers {
		layer := &low.layers[i]
		if layer.size == 0 {
			continue
		}
		forBlocks(p.Width, p.Height, layer.size, func(block, x, y int) {
			sum, count := 0.0, 0
			for v := y; v < min(y+layer.size, p.Height); v += unit {
				for u := x; u < min(x+layer.size, p.Width); u += unit {
					at := v/unit*columns + u/unit
					if unit == 8 {
						sum += values[at]
					} else {
						ratio, _ := value(at)
						sum += ratio
					}
					count++
				}
			}
			layer.tree[block] = layer.offsets[block] - float64(l.treeStrength*sum)/float64(count)
		})
	}
}

// recalculateCost calculates the cost of a frame again with the changes of the quantizer from the tree.
//
// Parameters:
//   - low: The data of the frame.
//   - before, after: The distances to the references.
func (l *lookahead[P]) recalculateCost(low *lowResolution, before, after int) (score int64) {
	if low.kind == typeB {
		return low.costsAdaptive[before][after]
	}
	offsets := low.treeOffsets
	if l.params.Rate.HEVCAQ {
		offsets = low.smallest.tree
	}
	rows, costs := low.rowCosts[before][after], low.blockCosts[before][after]
	for y := range l.rows {
		rows[y] = 0
		for x := range l.columns {
			block := y*l.columns + x
			cost := (int32(costs[block]&lowResCostMask)*inverseStep(l.meanOffset(offsets, block)) + 128) >> 8
			rows[y] += cost
			if l.isScored(x, y) {
				score += int64(cost)
			}
		}
	}
	return score
}

// meanOffset returns the change of the quantizer for a block of the lookahead.
//
// Parameters:
//   - offsets: The changes of the quantizer.
//   - block: The number of the block.
func (l *lookahead[P]) meanOffset(offsets []float64, block int) float64 {
	if l.params.Rate.QuantGroupSize != 8 {
		return offsets[block]
	}
	at := block%l.columns*2 + block/l.columns*l.columns*4
	below := offsets[at+l.columns*2:]
	return (offsets[at] + offsets[at+1] + below[0] + below[1]) / 4
}

// adaptToMotion increases the quantizer of the blocks that move faster than the mean of the frame.
//
// Parameters:
//   - frames: The list of frames. The first frame is the last frame with a decision.
func (l *lookahead[P]) adaptToMotion(frames []*frame[P]) {
	last := 1
	for last < len(frames) && frames[last].low.kind != typeP {
		last++
	}
	if last == len(frames) {
		return
	}
	middle := -1
	if between := last - 1; l.params.BPyramid && between > 1 {
		middle = (between + 1) / 2
	}
	for i := 1; i < last; i++ {
		switch {
		case middle < 0:
			l.adaptFrameToMotion(&frames[i].low, i, last-i)
		case i < middle:
			l.adaptFrameToMotion(&frames[i].low, i, middle-i)
		case i > middle:
			l.adaptFrameToMotion(&frames[i].low, i-middle, last-i)
		}
	}
	if middle >= 0 {
		l.adaptFrameToMotion(&frames[middle].low, middle, last-middle)
	}
	l.adaptFrameToMotion(&frames[last].low, last, 0)
}

// adaptFrameToMotion is a version of adaptToMotion for one frame.
//
// Parameters:
//   - low: The data of the frame.
//   - before, after: The distances to the references.
func (l *lookahead[P]) adaptFrameToMotion(low *lowResolution, before, after int) {
	distances, mean, squares := [2]int{before, after}, 0.0, 0.0
	costs, count := low.blockCosts[before][after], l.columns*l.rows
	for block := range count {
		lists, distance := int(costs[block]>>lowResCostShift), 0.0
		for list := range 2 {
			if lists>>list&1 != 0 {
				mv := low.vectors[list][distances[list]][block]
				distance += math.Sqrt(float64(int64(mv.x)*int64(mv.x) + int64(mv.y)*int64(mv.y)))
			}
		}
		if lists == 3 {
			distance /= 2
		}
		v := libm.Pow(distance, 0.1)
		low.motionOffsets[block] = v
		mean += v
		squares += float64(v * v)
	}
	mean /= float64(count)
	squares /= float64(count)
	deviation := math.Sqrt(squares - float64(mean*mean))
	if !(deviation > 0) {
		return
	}
	for block := range count {
		if v := (low.motionOffsets[block] - mean) / deviation; v > 1 {
			low.aqOffsets[block] += v
			low.treeOffsets[block] += v
			low.inverseScales[block] += inverseStep(v)
		}
	}
}

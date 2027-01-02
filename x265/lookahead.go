// The lookahead of the x265 encoder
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
)

// These are the methods for the selection of the B frames.
const (
	adaptNone = iota
	adaptFast
	adaptTrellis
)

// lookahead selects the types of the frames. It examines some frames before the encoder codes them, and it also
// calculates the values for the rate control and for the changes of the quantizer.
type lookahead[P sample] struct {
	params  *Parameters
	workers []*lookaheadWorker[P]

	mutex      sync.Mutex
	idle       *sync.Cond  // It wakes the encoder when a decision is complete.
	input      []*frame[P] // The frames without a decision, in the display order.
	output     []*frame[P] // The frames with a decision, in the order for the encoder.
	busy       bool        // True while a decision is in progress.
	filled     bool        // True if the encoder can take frames.
	fullSize   int         // The number of input frames for a decision.
	inputCount int

	lastNonB     *frame[P] // The last frame with a decision that is not a B frame.
	lastKeyframe int
	columns      int // The number of blocks in a row.
	rows         int
	scored       int // The number of blocks in the cost of a frame.
	slices       int // The number of parts of a frame for the estimate of its cost.
	rowsInSlice  int
	treeStrength float64
	adaptive     bool
	batchSearch  bool // Search the vectors of many frames in parallel.
	batchCosts   bool // Calculate the costs of many frames in parallel.
	transition   bool // True during a slow change to a new scene.
	extend       bool // True if a new scene is near the limit for a key frame.
	fadeStart    int
	fadeCount    int
	amounts      []int32 // A buffer for one row of blocks.
	parts        [4]int
}

// newLookahead returns a lookahead with its buffers. It also corrects the settings that it cannot use.
//
// Parameters:
//   - p: The settings.
//   - threads: The number of threads. For 0, there is no pool of threads.
func newLookahead[P sample](p *Parameters, threads int) *lookahead[P] {
	l := &lookahead[P]{
		params: p, fullSize: max(1, p.Lookahead), lastKeyframe: -p.KeyframeMax, fadeStart: -1, slices: 1,
		columns: (p.Width/2 + lowResCUSize - 1) >> lowResCUBits, rows: (p.Height/2 + lowResCUSize - 1) >> lowResCUBits,
		adaptive:    p.Rate.AQMode != aqNone || p.WeightedP || p.WeightedB || p.AQMotion || p.Rate.HEVCAQ,
		batchSearch: threads > 0 && p.BAdapt == adaptTrellis,
	}
	l.idle = sync.NewCond(&l.mutex)
	l.batchCosts, l.rowsInSlice, l.amounts = l.batchSearch, l.rows, make([]int32, l.columns)
	l.scored = l.columns * l.rows
	if l.columns > 2 && l.rows > 2 {
		l.scored += 4 - 2*(l.columns+l.rows)
	}
	l.treeStrength = 5 * (1 - p.Rate.Compress)
	if p.Rate.HEVCAQ {
		l.treeStrength = 6 * (1 - p.Rate.Compress)
	}
	if p.LookaheadSlices != 0 && threads == 0 {
		p.log(LogWarning, "No pools found; disabling lookahead-slices")
		p.LookaheadSlices = 0
	}
	if p.LookaheadSlices != 0 && p.Height < 720 {
		p.log(LogWarning, "Source height < 720p; disabling lookahead-slices")
		p.LookaheadSlices = 0
	}
	if p.LookaheadSlices > 1 {
		l.rowsInSlice = min(max(l.rows/p.LookaheadSlices, 10), l.rows)
		l.slices = l.rows / l.rowsInSlice
		p.LookaheadSlices = l.slices
	}
	if limit := p.Lookahead - p.BFrames - 2; p.GOPLookahead != 0 && p.GOPLookahead > limit {
		p.GOPLookahead = max(0, limit)
		p.log(LogWarning, "Gop-lookahead cannot be greater than (rc-lookahead - length of the mini-gop); Clipping gop-lookahead to %d",
			p.GOPLookahead)
	}
	l.workers = make([]*lookaheadWorker[P], max(threads, 1))
	for i := range l.workers {
		w := new(lookaheadWorker[P])
		w.search.initialize(chroma400, p.BitDepth)
		w.search.setQP(p.costs, lookaheadQP+6*(p.BitDepth-8))
		l.workers[i] = w
	}
	return l
}

// add gives a frame to the lookahead.
//
// Parameters:
//   - f: The frame.
//   - kind: The type of the frame from an earlier pass, or typeAuto.
func (l *lookahead[P]) add(f *frame[P], kind int) {
	p := l.params
	f.low.kind = kind
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if p.BFrames == 0 && p.Lookahead == 0 || l.inputCount >= p.Lookahead+2+p.BFrames {
		l.filled = true
	}
	l.input = append(l.input, f)
	l.inputCount++
	if len(l.workers) > 1 {
		l.startDecision()
	}
}

// flush tells the lookahead that there are no more frames.
func (l *lookahead[P]) flush() {
	l.mutex.Lock()
	l.fullSize, l.filled = 1, true
	l.mutex.Unlock()
}

// fill tells the lookahead that the encoder can take frames before the lookahead is full.
func (l *lookahead[P]) fill() {
	l.mutex.Lock()
	l.filled = true
	l.mutex.Unlock()
}

// startDecision starts a decision in the background if there are sufficient frames. The caller must hold the lock.
func (l *lookahead[P]) startDecision() {
	if l.busy || len(l.input) < l.fullSize {
		return
	}
	l.busy = true
	go func() {
		output := l.decide()
		l.mutex.Lock()
		defer l.mutex.Unlock()
		l.output = append(l.output, output...)
		l.busy = false
		l.startDecision()
		l.idle.Broadcast()
	}()
}

// take returns the next frame for the encoder, or nil if there is no frame with a decision.
func (l *lookahead[P]) take() *frame[P] {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	if !l.filled {
		return nil
	}
	for len(l.output) == 0 {
		l.startDecision()
		if !l.busy {
			return nil
		}
		l.idle.Wait()
	}
	f := l.output[0]
	l.output[0] = nil
	l.output = l.output[1:]
	l.inputCount--
	return f
}

// stop waits until no decision is in progress.
func (l *lookahead[P]) stop() {
	l.mutex.Lock()
	defer l.mutex.Unlock()
	l.fullSize = math.MaxInt
	for l.busy {
		l.idle.Wait()
	}
}

// prepare calculates the data of the frames that are new for the lookahead.
//
// Parameters:
//   - frames: The frames.
func (l *lookahead[P]) prepare(frames []*frame[P]) {
	var fresh []*frame[P]
	for _, f := range frames {
		if !f.lowReady {
			fresh = append(fresh, f)
		}
	}
	l.parallel(len(fresh), func(w *lookaheadWorker[P], i int) {
		f := fresh[i]
		f.startLow()
		if l.adaptive {
			w.adaptQuantizer(f)
		}
		l.estimateIntra(w, f)
		f.lowReady = true
	})
}

// decide selects the types of the next frames until the next frame that is not a B frame. It returns these frames in the
// order for the encoder.
func (l *lookahead[P]) decide() []*frame[P] {
	p := l.params
	l.mutex.Lock()
	list := append([]*frame[P](nil), l.input[:min(len(l.input), max(p.BFrames+2, p.Lookahead, 1))]...)
	l.mutex.Unlock()
	// The first element is the last frame with a decision. It can be nil.
	frames := append([]*frame[P]{l.lastNonB}, list[:min(len(list), max(1, min(p.Lookahead, maxLookahead)))]...)
	list = list[:min(len(list), p.BFrames+2)]
	l.prepare(frames[1:])
	if p.Fades {
		l.findFades(list)
	}
	buffered := p.Rate.VBVBufferSize != 0 && p.Lookahead != 0
	if l.lastNonB != nil && (p.BAdapt != adaptNone && p.BFrames != 0 || p.Rate.CUTree || p.SceneCut != 0 || buffered) {
		l.analyze(frames, false)
	}
	count := l.selectTypes(list)
	last := list[count]
	if count != 0 {
		list[count-1].low.lastB = true
	}
	last.low.leadingB = count
	l.lastNonB = last
	hasReference := false // True if a B frame is a reference for other B frames.
	for _, f := range list[:count] {
		hasReference = hasReference || f.low.kind == typeBRef
	}
	if p.BPyramid && count > 1 && !hasReference {
		l.placeReferences(list, 0, count, count+1)
	}
	if p.Rate.Method != rateCQP {
		l.finishCosts(frames, count)
	}

	// The type of each frame in the group is now known. Put the references first.
	l.mutex.Lock()
	rest := copy(l.input, l.input[count+1:])
	clear(l.input[rest:])
	l.input = l.input[:rest]
	l.mutex.Unlock()
	output := []*frame[P]{last}
	for _, reference := range []bool{true, false} {
		for _, f := range list[:count] {
			if (f.low.kind == typeBRef) == reference {
				output = append(output, f)
			}
		}
	}
	for i, f := range output {
		f.reorderedPTS = list[i].pts
	}
	if (p.Rate.CUTree || buffered) && isTypeI(last.low.kind) {
		l.analyze(frames[count+1:], true)
	}
	return output
}

// analyze does the analysis of some frames, if the types do not come from an earlier pass.
//
// Parameters:
//   - frames: The list of frames. The first frame is the last frame with a decision.
//   - keyframe: True if the first frame is a key frame.
func (l *lookahead[P]) analyze(frames []*frame[P], keyframe bool) {
	if !l.params.Rate.StatRead {
		l.analyzeTypes(append([]*frame[P](nil), frames...), keyframe)
	}
	if l.params.LiveMultiPass {
		l.planBuffer(frames, len(frames)-1, keyframe)
	}
}

// findFades finds the frame at the end of a slow increase of the brightness.
//
// Parameters:
//   - list: The next frames.
func (l *lookahead[P]) findFades(list []*frame[P]) {
	const length = maxBFrames + 4
	var variances [length]float64
	for i := range variances {
		variances[i] = -1
	}
	for _, f := range list {
		variances[f.order%length] = f.low.variance
	}
	position := 0
	first, last := list[0].order, list[len(list)-1].order
	for k := first % length; k <= last%length && variances[k] != -1; k++ {
		if variances[k] >= variances[(k+length-1)%length] {
			if l.fadeCount == 0 && l.fadeStart == -1 {
				for order := first; order <= last; order++ {
					if order%length == k {
						l.fadeStart = max(order-1, 0)
						break
					}
				}
			}
			l.fadeCount = max(list[position].order-l.fadeStart, 0)
			position++
		} else {
			if l.fadeStart != -1 && l.fadeCount >= l.params.FrameRateNum/l.params.FrameRateDen {
				for _, f := range list {
					if f.order == l.fadeStart+l.fadeCount {
						f.low.fadeEnd = true
						break
					}
				}
			}
			l.fadeCount, l.fadeStart = 0, -1
		}
		if k == length-1 {
			k = -1
		}
	}
}

// keyframeType returns the type for a new key frame.
func (l *lookahead[P]) keyframeType() int {
	if l.params.OpenGOP && l.lastKeyframe >= 0 {
		return typeI
	}
	return typeIDR
}

// selectTypes completes the types of the next frames. It uses the results of the analysis, the types from the caller and
// the limits for the distance of the key frames. It returns the number of B frames.
//
// Parameters:
//   - list: The next frames.
func (l *lookahead[P]) selectTypes(list []*frame[P]) int {
	p, references := l.params, 0
	for i := 0; ; i++ {
		low, order := &list[i].low, list[i].order
		if low.requested != typeAuto {
			low.kind = low.requested
		}
		if low.kind == typeBRef && !p.BPyramid && references == 0 {
			low.kind = typeB
			p.log(LogWarning, "B-ref at frame %d incompatible with B-pyramid", order)
		} else if low.kind == typeBRef && p.BPyramid && references != 0 && p.References <= references+3 {
			low.kind = typeB
			p.log(LogWarning, "B-ref at frame %d incompatible with B-pyramid and %d reference frames", low.kind, p.References)
		}
		distance := order - l.lastKeyframe
		if (!p.IntraRefresh || order == 0) && distance >= p.KeyframeMax && (!l.extend || distance >= p.KeyframeMax+p.GOPLookahead) {
			if low.kind == typeAuto || low.kind == typeI {
				low.kind = l.keyframeType()
			}
			if low.kind != typeIDR && !(p.OpenGOP && low.kind == typeI) {
				p.log(LogWarning, "specified frame type (%d) at %d is not compatible with keyframe interval", low.kind, order)
				low.kind = l.keyframeType()
			}
		}
		if low.fadeEnd {
			low.kind = l.keyframeType()
		}
		if low.kind == typeI && distance >= p.KeyframeMin {
			if p.OpenGOP {
				l.lastKeyframe, low.keyframe = order, true
			} else {
				low.kind = typeIDR
			}
		}
		if low.kind == typeIDR && low.sceneCut && p.RADL != 0 && p.KeyframeMax != p.KeyframeMin && i+p.RADL < len(list) {
			// Some B frames go before the key frame. They refer only to the key frame.
			for _, f := range list[i:][:p.RADL] {
				f.low.kind = typeB
			}
			list[i+p.RADL].low.kind = typeIDR
		}
		if low.kind == typeIDR {
			l.lastKeyframe, low.keyframe = order, true
			if i > 0 && p.RADL == 0 {
				// A B frame cannot refer to frames after the key frame.
				list[i-1].low.kind = typeP
				return i - 1
			}
		}
		if i == p.BFrames || i+1 >= len(list) {
			if isTypeB(low.kind) {
				p.log(LogWarning, "specified frame type is not compatible with max B-frames")
			}
			if low.kind == typeAuto || isTypeB(low.kind) {
				low.kind = typeP
			}
		}
		switch low.kind {
		case typeBRef:
			references++
		case typeAuto:
			low.kind = typeB
		case typeB:
		default:
			return i
		}
	}
}

// placeReferences selects the B frames that are references for other B frames.
//
// Parameters:
//   - list: The frames of the group.
//   - start, end: The range of frames. The last frame is not in the range.
//   - count: The number of frames in the range and the next reference.
func (l *lookahead[P]) placeReferences(list []*frame[P], start, end, count int) {
	middle, divide := (start+end)/2, l.params.TemporalLayers >= 2
	if divide && count <= 2 {
		return
	}
	list[middle].low.kind = typeBRef
	if divide {
		l.placeReferences(list, start, middle, middle-start)
		l.placeReferences(list, middle+1, end, end-middle)
	}
}

// finishCosts calculates the costs of the frames in a group with their final types. The rate control uses them.
//
// Parameters:
//   - frames: The list of frames. The first frame is the last frame before the group.
//   - count: The number of B frames in the group.
func (l *lookahead[P]) finishCosts(frames []*frame[P], count int) {
	last, before := count+1, 0
	if isTypeI(frames[last].low.kind) {
		before = last
	}
	l.cost(frames, before, last, last)
	if count != 0 && l.params.TemporalLayers > 1 {
		l.finishLayerCosts(frames, 0, count, last)
		return
	}
	before = 0
	available := frames[last].low.kind != typeIDR
	for i := 1; i <= count; i++ {
		if !available {
			before = i
		}
		after := last
		if frames[i].low.kind == typeB {
			for after = i; frames[after].low.kind == typeB; {
				after++
			}
		}
		l.cost(frames, before, after, i)
		if frames[i].low.kind == typeBRef {
			before, available = i, true
		}
	}
}

// finishLayerCosts is a version of finishCosts for groups with more than one layer.
//
// Parameters:
//   - frames: The list of frames.
//   - start, end, count: Refer to placeReferences.
func (l *lookahead[P]) finishLayerCosts(frames []*frame[P], start, end, count int) {
	if count <= 2 {
		for i := start; i < end; i++ {
			l.cost(frames, start, end+1, i+1)
		}
		return
	}
	middle := (start + end) / 2
	l.cost(frames, start, end+1, middle+1)
	l.finishLayerCosts(frames, start, middle, middle-start)
	l.finishLayerCosts(frames, middle+1, end, end-middle)
}

// analyzeTypes selects the types of the frames from their costs. The frames after the next group get the type typeAuto
// again, because a later analysis with more frames is better.
//
// Parameters:
//   - frames: The list of frames. The first frame is the last frame with a decision.
//   - keyframe: True if the first frame is a key frame.
func (l *lookahead[P]) analyzeTypes(frames []*frame[P], keyframe bool) {
	p, free := l.params, 0
	for free < min(p.Lookahead, maxLookahead) && free+1 < len(frames) && frames[free+1].low.kind == typeAuto {
		free++
	}
	if free == 0 {
		if p.Rate.CUTree {
			l.makeTree(frames, 0, keyframe)
		}
		return
	}
	frames = frames[:free+1]
	buffered := p.Rate.VBVBufferSize != 0 && p.Lookahead != 0
	nextKeyframe := p.KeyframeMax + l.lastKeyframe - frames[0].order - 1
	limit, near := nextKeyframe, p.GOPLookahead != 0 && nextKeyframe <= p.BFrames+1
	if near {
		limit += p.GOPLookahead
	}
	near = near && nextKeyframe >= 0
	available := free
	if !p.IntraRefresh {
		available = min(free, limit)
	}
	count := available
	switch {
	case buffered:
		count = free
	case p.OpenGOP && count < free:
		count++
	case count == 0:
		frames[1].low.kind = typeI
		return
	}
	l.calculateAhead(frames, count)
	if sceneCut := l.findSceneCut(frames, 0, 1, true, available); p.SceneCut != 0 && sceneCut {
		frames[1].low.kind = typeI
		return
	}
	if near {
		l.findSceneAfterLimit(frames, available)
	}

	between, reset := 0, 2
	if p.BFrames != 0 {
		between = l.placeB(frames, count)
		analyzed := count
		forced := p.RADL != 0 && p.KeyframeMax == p.KeyframeMin
		beforeKeyframe := l.lastKeyframe + p.KeyframeMax - p.RADL - 1
		if forced && frames[0].order == beforeKeyframe && free >= p.BFrames+1 {
			between = p.RADL
			for _, f := range frames[1:][:between] {
				f.low.kind = typeB
			}
			frames[between+1].low.kind = typeI
		} else {
			for i := 1; i <= between; i++ {
				if l.findSceneCut(frames, i, i+1, false, available) || forced && frames[i].order == beforeKeyframe {
					frames[i].low.kind = typeP
					analyzed = i
					break
				}
			}
		}
		reset = min(between+2, analyzed+1)
	} else {
		for i := 1; i <= count; i++ {
			frames[i].low.kind = typeP
		}
	}
	if keyframe {
		reset = 1
	}
	if p.AQMotion && !keyframe {
		l.adaptToMotion(frames)
	}
	if p.Rate.CUTree {
		l.makeTree(frames, min(count, p.KeyframeMax), keyframe)
	}
	if near && !l.extend {
		limit = nextKeyframe
	}
	if !p.IntraRefresh {
		for i := limit + 1; i <= count; i += p.KeyframeMax {
			frames[i].low.kind = typeI
			reset = min(reset, i+1)
		}
	}
	if buffered {
		l.planBuffer(frames, count, keyframe)
	}
	for i := reset; i <= count; i++ {
		frames[i].low.kind = typeAuto
		if i <= min(p.BFrames+1, available) && frames[i].low.sceneCut {
			l.transition = false
		}
	}
}

// calculateAhead calculates many costs in parallel. The subsequent analysis then finds them ready.
//
// Parameters:
//   - frames: The list of frames.
//   - count: The number of frames in the analysis.
func (l *lookahead[P]) calculateAhead(frames []*frame[P], count int) {
	if !l.batchSearch {
		return
	}
	const batch = 512
	var jobs []frameJob
	flush := func() {
		l.costsOf(frames, jobs)
		jobs = jobs[:0]
	}
	add := func(job frameJob) {
		if jobs = append(jobs, job); len(jobs) == batch {
			flush()
		}
	}
	for i := 2; i < count; i++ {
		low := &frames[i].low
		for distance := 1; distance <= min(l.params.BFrames+1, i); distance++ {
			if low.searched[0][distance] {
				continue
			}
			after := i + distance
			if after >= count || low.searched[1][distance] {
				after = i
			}
			add(frameJob{i - distance, after, i})
		}
	}
	flush()
	// With few threads, the costs that the analysis does not use are too expensive.
	l.batchSearch = len(l.workers) >= 4
	if !l.batchCosts {
		return
	}
	for i := 2; i < count; i++ {
		low := &frames[i].low
		for before := 1; before <= min(l.params.BFrames+1, i); before++ {
			if !low.searched[0][before] {
				continue
			}
			for after := 0; after <= l.params.BFrames && i+after < count; after++ {
				if (after == 0 || low.searched[1][after]) && low.costs[before][after] < 0 {
					add(frameJob{i - before, i + after, i})
				}
			}
		}
	}
	flush()
	l.batchCosts = len(l.workers) > 12
}

// findSceneAfterLimit examines if there is a new scene soon after the largest distance between two key frames. The next
// key frame then moves to the new scene.
//
// Parameters:
//   - frames: The list of frames.
//   - count: The number of frames in the analysis.
func (l *lookahead[P]) findSceneAfterLimit(frames []*frame[P], count int) {
	group, transition := l.params.BFrames+1, l.transition
	l.extend = false
	for i := group; i < count && !l.extend; i += group {
		l.findSceneCut(frames, i, i+1, true, count)
		for k := i + 1; k <= min(i+group, count); k++ {
			if frames[k].low.sceneCut && l.isSceneCut(frames, k-1, k, true) {
				l.extend = true
				break
			}
		}
	}
	l.transition = transition
}

// placeB selects the B frames. It returns the number of B frames before the next P frame.
//
// Parameters:
//   - frames: The list of frames.
//   - count: The number of frames in the analysis.
func (l *lookahead[P]) placeB(frames []*frame[P], count int) (between int) {
	p := l.params
	switch p.BAdapt {
	case adaptTrellis:
		if count > 1 {
			// The best types for each number of frames, as a list of true for a B frame and false for a P frame.
			paths := [maxBFrames + 1][]bool{1: {false}}
			for length := 2; length <= count; length++ {
				paths[length%len(paths)] = l.bestPath(frames, length, &paths)
			}
			best := paths[count%len(paths)]
			for between < len(best) && best[between] {
				between++
			}
			for i := 1; i < count; i++ {
				frames[i].low.kind = typeP
				if best[i-1] {
					frames[i].low.kind = typeB
				}
			}
		}
	case adaptFast:
		l.placeBFast(frames, count)
		for between < count && frames[between+1].low.kind == typeB {
			between++
		}
		return between
	default:
		between = min(count-1, p.BFrames)
		for i := 1; i < count; i++ {
			frames[i].low.kind = typeP
			if i%(between+1) != 0 {
				frames[i].low.kind = typeB
			}
		}
	}
	frames[max(count, 0)].low.kind = typeP
	return between
}

// bestPath returns the best types for some frames. It extends the best types for fewer frames with one more P frame.
//
// Parameters:
//   - frames: The list of frames.
//   - length: The number of frames.
//   - paths: The best types for smaller numbers of frames. The index is the number modulo the length of the array.
func (l *lookahead[P]) bestPath(frames []*frame[P], length int, paths *[maxBFrames + 1][]bool) (best []bool) {
	lowest := int64(1) << 62
	for between := range min(l.params.BFrames+1, length) {
		first := length - (between + 1)
		path := make([]bool, length)
		copy(path, paths[first%len(paths)][:first])
		for i := first; i < length-1; i++ {
			path[i] = true
		}
		if cost := l.pathCost(frames, path, lowest); cost < lowest {
			lowest, best = cost, path
		}
	}
	return best
}

// pathCost returns the cost of some frames with their types. It stops if the cost is more than a limit.
//
// Parameters:
//   - frames: The list of frames.
//   - path: True for each B frame. The first element is for the second frame in the list.
//   - limit: The limit.
func (l *lookahead[P]) pathCost(frames []*frame[P], path []bool, limit int64) (cost int64) {
	for current := 0; current < len(path); {
		next := current + 1
		for path[next-1] {
			next++
		}
		cost += l.cost(frames, current, next, next)
		if cost > limit {
			break
		}
		add := func(before, after, first, last int) {
			for i := first; i < last && cost < limit; i++ {
				cost += l.cost(frames, before, after, i)
			}
		}
		if l.params.BPyramid && next-current > 2 {
			middle := current + (next-current)/2
			cost += l.cost(frames, current, next, middle)
			add(current, middle, current+1, middle)
			add(middle, next, middle+1, next)
		} else {
			add(current, next, current+1, next)
		}
		current = next
	}
	return cost
}

// placeBFast is a fast method for the selection of the B frames. It compares only some types.
//
// Parameters:
//   - frames: The list of frames.
//   - count: The number of frames in the analysis.
func (l *lookahead[P]) placeBFast(frames []*frame[P], count int) {
	const threshold = 300
	for i := 0; i <= count-2; {
		both := l.costWithPenalty(frames, i, i+2, i+2)
		if frames[i+2].low.intraBlocks[2] > l.scored/2 {
			frames[i+1].low.kind, frames[i+2].low.kind = typeP, typeP
			i += 2
			continue
		}
		middle := l.cost(frames, i, i+2, i+1)
		if l.cost(frames, i, i+1, i+1)+l.cost(frames, i+1, i+2, i+2) < middle+both {
			frames[i+1].low.kind = typeP
			i++
			continue
		}
		frames[i+1].low.kind = typeB
		next := i + 2
		for ; next <= min(i+l.params.BFrames, count-1); next++ {
			limit := max(threshold-(50-l.params.BBias)*(next-i-1), threshold/10)
			cost := l.costWithPenalty(frames, i, next+1, next+1)
			if cost > int64(limit*l.scored) || frames[next+1].low.intraBlocks[next-i+1] > l.scored/3 {
				break
			}
			frames[next].low.kind = typeB
		}
		frames[next].low.kind = typeP
		i = next
	}
	frames[max(count, 0)].low.kind = typeP
}

// findSceneCut returns true if a new scene starts at a frame. It ignores short flashes and slow changes.
//
// Parameters:
//   - frames: The list of frames.
//   - before, at: The positions of the reference and of the frame.
//   - real: True to select a key frame, and false to select a P frame.
//   - count: The number of frames in the analysis.
func (l *lookahead[P]) findSceneCut(frames []*frame[P], before, at int, real bool, count int) bool {
	if real && l.params.BFrames != 0 {
		l.markSceneCuts(frames, before, at, min(before+1+l.params.BFrames, count))
	}
	return frames[at].low.sceneCut && l.isSceneCut(frames, before, at, real)
}

// markSceneCuts finds the frames where a new scene starts.
//
// Parameters:
//   - frames: The list of frames.
//   - before, at, last: The positions of the reference, of the first frame and of the last frame to examine.
func (l *lookahead[P]) markSceneCuts(frames []*frame[P], before, at, last int) {
	found, fluctuates, mean, count := false, false, max(frames[before].low.costs[at-before][0], 0), int64(1)
	for i := at; i <= last; i++ {
		if !l.isSceneCut(frames, before, i, false) {
			// The scene before continues, thus the frames between are only a flash.
			for k := i; k > before; k-- {
				frames[k].low.sceneCut = false
				found = false
			}
		} else if l.isSceneCut(frames, i-1, i, false) {
			frames[i].low.sceneCut, found = true, true
		}
		mean += frames[i].low.costs[i-before][0]
		count++
	}
	if found {
		mean /= count
		for i := at; i <= last; i++ {
			cost, previous := frames[i].low.costs[i-before][0], frames[i-1].low.costs[i-1-before][0]
			if math.Abs(float64(cost-mean)) > 0.1*float64(mean) || math.Abs(float64(cost-previous)) > 0.1*float64(previous) {
				fluctuates = true
				if !l.transition && frames[i].low.sceneCut {
					// Only the first frame of a slow change is the start of a scene.
					l.transition = true
					for k := i + 1; k <= last; k++ {
						frames[k].low.sceneCut = false
					}
					break
				}
			}
			frames[i].low.sceneCut = false
		}
	}
	if !fluctuates && !found {
		l.transition = false
	}
}

// isSceneCut compares the cost of a frame with a reference and the cost without a reference.
//
// Parameters:
//   - frames: The list of frames.
//   - before, at, real: Refer to findSceneCut.
func (l *lookahead[P]) isSceneCut(frames []*frame[P], before, at int, real bool) bool {
	p, f := l.params, frames[at]
	l.cost(frames, before, at, at)
	intra, inter := f.low.costs[0][0], f.low.costs[at-before][0]
	distance := (f.order - l.lastKeyframe) % p.KeyframeMax
	high := float32(float64(p.SceneCut) / 100)
	low := float32(float64(high) * 0.25)
	bias := p.SceneCutBias
	if real {
		if p.KeyframeMin == p.KeyframeMax {
			low = high
		}
		switch {
		case distance <= p.KeyframeMin/4 || p.IntraRefresh:
			bias = float64(low / 4)
		case distance <= p.KeyframeMin:
			bias = float64(float32(low*float32(distance)) / float32(p.KeyframeMin))
		default:
			bias = float64(low + float32(float32((high-low)*float32(distance-p.KeyframeMin))/float32(p.KeyframeMax-p.KeyframeMin)))
		}
	}
	cut := float64(inter) >= (1-bias)*float64(intra)
	if cut && real {
		blocks := f.low.intraBlocks[at-before]
		p.log(LogDebug, "scene cut at %d Icost:%d Pcost:%d ratio:%.4f bias:%.4f gop:%d (imb:%d pmb:%d)",
			f.order, int32(intra), int32(inter), 1-float64(inter)/float64(intra), bias, distance, blocks, l.scored-blocks)
	}
	return cut
}

// planBuffer puts the costs of the next frames into each frame of the current group. The rate control uses them to
// predict the content of the buffer.
//
// Parameters:
//   - frames: The list of frames.
//   - count: The number of frames in the analysis.
//   - keyframe: True if the first frame is a key frame.
func (l *lookahead[P]) planBuffer(frames []*frame[P], count int, keyframe bool) {
	pyramid := l.params.BPyramid
	kind := func(i int) int { return frames[i].low.kind }
	before, current, n := 0, 1, 0
	for current < count && isTypeB(kind(current)) {
		current++
	}
	target := current
	if keyframe {
		target = before
	}
	first, groupEnd := before+1, target
	reference, firstReference := 0, 0
	if pyramid && current-before > 1 {
		firstReference = (before + current + 1) / 2
	}
	to := &frames[target].low
	plan := func(low *lowResolution, cost int64, kind int) {
		low.plannedCost[low.indexB], low.plannedType[low.indexB] = cost, kind
		low.indexB++
	}
	for current <= count {
		if target != current {
			start := before
			if isTypeI(kind(current)) {
				start = current
			}
			cost := l.bufferCost(frames, start, current, current)
			to.plannedCost[n], to.plannedType[n] = cost, kind(current)
			if current > groupEnd {
				for i := first; i < groupEnd; i++ {
					plan(&frames[i].low, cost, kind(current))
				}
			}
			n++
		}
		if pyramid && current-before > 1 {
			reference = (before + current + 1) / 2
		}
		for i := before + 1; i < current; i, n = i+1, n+1 {
			start, end, selected := before, current, typeB
			if reference != 0 {
				switch {
				case i == reference:
					selected = typeBRef
				case i < reference:
					end = reference
				default:
					start = reference
				}
			}
			cost := l.bufferCost(frames, start, end, i)
			to.plannedCost[n], to.plannedType[n] = cost, selected
			for k := first; k < groupEnd; k++ {
				if firstReference != 0 && firstReference == i {
					break
				}
				if k < i || k == reference {
					plan(&frames[k].low, cost, selected)
				}
			}
		}
		before = current
		current++
		for current <= count && isTypeB(kind(current)) {
			current++
		}
	}
	to.plannedType[n] = typeAuto
}

// bufferCost returns the cost of a frame for the prediction of the content of the buffer.
//
// Parameters:
//   - frames, before, after, at: Refer to cost.
func (l *lookahead[P]) bufferCost(frames []*frame[P], before, after, at int) int64 {
	cost, p := l.cost(frames, before, after, at), l.params
	switch {
	case p.Rate.AQMode == aqNone && !p.AQMotion:
		return cost
	case p.Rate.CUTree:
		return l.recalculateCost(&frames[at].low, at-before, after-at)
	}
	return frames[at].low.costsAdaptive[at-before][after-at]
}

// estimateCost calculates the cost of a frame for the rate control. The references of the frame must be known.
//
// Parameters:
//   - f: The frame.
func (l *lookahead[P]) estimateCost(f *frame[P]) {
	p, s, low := l.params, f.data.slice, &f.low
	before, after := 0, 0
	if s.originalKind != sliceI && s.set.negative != 0 {
		before = s.order - s.orders[0][0]
	}
	if s.originalKind == sliceB {
		after = s.orders[1][0] - s.order
	}
	switch {
	case p.Rate.CUTree && !p.Rate.StatRead:
		low.cost = l.recalculateCost(low, before, after)
	case p.Rate.AQMode != aqNone:
		low.cost = low.costsAdaptive[before][after]
	default:
		low.cost = low.costs[before][after]
	}
	if p.Rate.VBVBufferSize == 0 || p.Rate.VBVMaxBitrate == 0 {
		return
	}
	low.rateCosts = low.blockCosts[before][after]
	var offsets []float64
	if p.Rate.AQMode != aqNone || p.AQMotion {
		offsets = low.treeOffsets
		if low.kind == typeB || !p.Rate.CUTree {
			offsets = low.aqOffsets
		}
	}
	scale := p.MaxCUSize / (2 * lowResCUSize)
	for y := range l.rows {
		stats := &f.data.rowStats[y/scale]
		for x := range l.columns {
			block := y*l.columns + x
			cost, intra := low.rateCosts[block]&lowResCostMask, low.intraCosts[block]
			if offsets != nil {
				step := inverseStep(l.meanOffset(offsets, block))
				cost = uint16((int32(cost)*step + 128) >> 8)
				intra = (intra*step + 128) >> 8
			}
			low.rateCosts[block], low.intraCosts[block] = cost, intra
			stats.satdForBuffer += uint32(cost)
			stats.intraForBuffer += uint32(intra)
		}
	}
}

// The rate control of the x265 encoder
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

// Ported to Go from encoder/ratecontrol.h and encoder/ratecontrol.cpp in x265 4.2, commit e444744c.

package x265

import (
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// These are the start values and the limits of the rate control.
const (
	slidingWindow     = 20 // The number of frames in the windows of costs and bits.
	startQP           = 24 // The start value of the quantizer for an average bit rate.
	largestStartQP    = 37
	grainStartQP      = 33
	sceneCutQP        = 12 // The smallest quantizer after a scene cut.
	predictorForBRef  = 3  // The index of the predictor for B frames that other frames refer to.
	normalDuration    = 0.04
	leastSpreadFrames = 10
	leastSpreadPart   = 0.2
)

// qpToScale returns the quantizer scale for a quantizer.
//
// Parameters:
//   - qp: The quantizer.
func qpToScale(qp float64) float64 { return float64(0.85 * libm.Pow(2, (qp-12)/6)) }

// scaleToQP returns the quantizer for a quantizer scale.
//
// Parameters:
//   - scale: The quantizer scale.
func scaleToQP(scale float64) float64 { return 12 + float64(6*libm.Log2(scale/0.85)) }

// rateEntry has the values of the rate control for one frame.
type rateEntry struct {
	passEntry
	rowPredictors [3][2]sizePredictor // The predictors of the bits of a row. The first index is the type of the slice.
	order         int
	encodeOrder   int
	active        bool
	lastB         bool
	fadeEnd       bool
	adjustEnd     bool
	endFrames     int
	cost          int64
	rowBits       int64   // The bits of the frame that the rate control knows before the frame ends.
	rowComplexity float64 // The part of the sum of the complexity for these bits.
	rateQP        float64
	previousQP    float64
	movingSum     float64
	bufferFill    float64
	bufferRate    float64
	targetFill    float64
	planned       float64 // The number of bits that the rate control selected before the frame starts.
	estimated     float64 // The number of bits with the data from the rows that are complete.
	maximum       float64 // The limit from the level of the stream.
	spreadFrames  int
	spreadPart    float64
	qp            int
	timing        pictureTiming
}

// passEntry has the values of a frame that a subsequent pass uses.
type passEntry struct {
	kind              int
	coefficientBits   int
	vectorBits        int
	otherBits         int
	intraCount        float64
	interCount        float64
	skipCount         float64
	isReference       bool
	isIDR             bool
	sceneCut          bool
	scale             float64 // The quantizer scale of the earlier pass.
	newScale          float64
	expectedBits      uint64 // The number of bits before this frame.
	expectedBuffer    float64
	blurredComplexity float64
	unlimitedQP       float64 // The quantizer without the limits of the rate buffer.
	complexity        float64 // The factor of the quantizer that comes from the complexity of the frame.
	set               referenceSet
	setIndex          int
}

// rateControl selects the quantizers for the frames, to get the bit rate or the quality that the caller asked for.
type rateControl struct {
	params  *Parameters
	profile *profileTierLevel
	entries []*rateEntry // The entries of all frame encoders.
	blocks  int          // The number of blocks in the lookahead.

	// The start and the end of the frames occur in a fixed sequence. Thus, the results do not depend on the speed of the
	// goroutines. The mutex protects all data of the rate control, and the statistics of the rows for the rate buffer.
	mutex      sync.Mutex
	changed    *sync.Cond
	events     int
	finalCount int // The number of frames, when the encoder knows it.
	stopped    bool

	average   bool // The rate control uses the complexity of the frames, and there are no data from an earlier pass.
	buffered  bool // The stream has a limit for the rate buffer.
	constant  bool // The bit rate is constant.
	secondRun bool // The rate control uses the data from an earlier pass.

	kind           int // The type of the current slice.
	predictorKind  int
	qp             int
	lastKind       int // The type of the last frame that is not a B frame.
	framesDone     int
	currentCost    int64
	frameRate      float64
	frameTime      float64
	bitRate        float64
	rateFactor     float64
	rateFactorUp   float64 // The largest increase of the quality value for the rate buffer.
	rateFactorDown float64
	compress       float64
	tolerance      float64
	offsetI        float64
	offsetB        float64
	constantQP     [3]int
	lastScale      [3]float64 // The last quantizer scale for each type of slice.
	leastScale     float64
	largestScale   float64
	scaleStep      float64

	complexitySum   float64
	wantedBits      float64
	sumP            float64 // The sum of the quantizers of the P frames, with weights.
	normP           float64
	lastNormP       float64
	shortSum        float64
	shortCount      float64
	lastComplexity  float64
	totalBits       int64 // The number of bits, with the bits of the I frames divided between the subsequent frames.
	encodedBits     int64
	meanP           float64
	bitsForQP       [maxQPMax + 1]float64
	costWindow      [slidingWindow]int64
	bitsWindow      [slidingWindow]int64
	windowPosition  int
	removedCost     int64
	movingSum       float64
	lastCostB       int64
	sameCostB       int // The number of B frames with the same cost, one after the other.
	staticPattern   bool
	sceneTransition bool
	firstGroup      bool
	wasReset        bool
	resetOrder      int
	predictorReset  int

	spreadPart        float64 // The part of the bits of an I frame that the rate control moves to later frames.
	spreadFrames      int
	residualFrames    int
	residualCost      int
	midResidualFrames int // The same values for the update in the middle of a frame.
	midResidualCost   int

	rateBuffer
	passes
}

// newRateControl returns the rate control for the settings. It also corrects the settings that are not possible.
//
// Parameters:
//   - p: The settings.
//   - profile: The limits for the decoder.
func newRateControl(p *Parameters, profile *profileTierLevel) *rateControl {
	rate := &p.Rate
	columns, rows := (p.Width/2+lowResCUSize-1)>>lowResCUBits, (p.Height/2+lowResCUSize-1)>>lowResCUBits
	c := &rateControl{
		params: p, profile: profile, blocks: columns * rows, compress: rate.Compress, lastComplexity: 1,
		lastKind: sliceI, resetOrder: -1, tolerance: 1, frameTime: p.frameDuration(),
		frameRate: float64(p.FrameRateNum) / float64(p.FrameRateDen),
	}
	c.changed = sync.NewCond(&c.mutex)
	if rate.CUTree && !rate.HEVCAQ {
		c.compress = 1
	}
	if rate.Method == rateCRF {
		rate.QP, rate.Bitrate = int(rate.RateFactor), 0
		tree := 0.0
		if rate.CUTree {
			tree = float64((1 - rate.Compress) * 13.5)
		}
		c.rateFactor = libm.Pow(c.normalComplexity(), 1-c.compress) / qpToScale(rate.RateFactor+tree)
		if rate.RateFactorMax != 0 {
			if c.rateFactorUp = rate.RateFactorMax - rate.RateFactor; c.rateFactorUp <= 0 {
				p.log(LogWarning, "CRF max must be greater than CRF")
				c.rateFactorUp = 0
			}
		}
		if rate.RateFactorMin != 0 {
			c.rateFactorDown = rate.RateFactor - rate.RateFactorMin
		}
	}
	c.average = rate.Method != rateCQP && !rate.StatRead
	c.secondRun = rate.Method != rateCQP && rate.StatRead
	c.bitRate = float64(rate.Bitrate * 1000)
	c.qp = rate.QP
	c.checkBuffer()
	c.offsetI, c.offsetB = 6*libm.Log2(rate.IPFactor), 6*libm.Log2(rate.PBFactor)
	c.leastScale, c.largestScale = qpToScale(float64(rate.QPMin)), qpToScale(float64(rate.QPMax))
	if rate.Method == rateCQP {
		c.constantQP = [3]int{c.qp, c.qp, c.qp}
		if c.qp != 0 && !p.Lossless {
			c.setConstant(c.qp)
		}
	}
	c.scaleStep = libm.Pow(2, float64(rate.QPStep)/6)
	return c
}

// normalComplexity returns the cost of a normal frame.
func (c *rateControl) normalComplexity() float64 {
	if c.params.BFrames != 0 {
		return float64(c.blocks * 120)
	}
	return float64(c.blocks * 80)
}

// setConstant sets the constant quantizers for each type of slice.
//
// Parameters:
//   - qp: The quantizer of the P frames.
func (c *rateControl) setConstant(qp int) {
	c.constantQP[sliceP] = clip3(qpMin, maxQPMax, qp)
	c.constantQP[sliceI] = clip3(qpMin, maxQPMax, int(float64(qp)-c.offsetI+0.5))
	c.constantQP[sliceB] = clip3(qpMin, maxQPMax, int(float64(qp)+c.offsetB+0.5))
}

// firstQP returns the start value of the quantizer.
func (c *rateControl) firstQP() float64 {
	if c.params.Rate.Method == rateCRF {
		return float64(int(c.params.Rate.RateFactor))
	}
	return startQP
}

// tuneFactor returns the factor for the start value of the complexity.
func (c *rateControl) tuneFactor() float64 {
	rate := &c.params.Rate
	switch {
	case c.blocks > 3600 && rate.CUTree && !rate.HEVCAQ:
		return 2.5
	case rate.HEVCAQ:
		return 1.5
	case rate.Grain:
		return 1.9
	}
	return 1
}

// reset sets the start values of the data that change with each frame.
func (c *rateControl) reset() {
	p := c.params
	c.totalBits, c.encodedBits, c.framesDone, c.residualCost, c.midResidualCost = 0, 0, 0, 0, 0
	c.spreadPart, c.spreadFrames = 0.85, 75
	if p.TotalFrames != 0 && float64(p.TotalFrames) <= 2*c.frameRate && p.Rate.StrictCBR {
		c.spreadFrames = p.TotalFrames / 2
	}
	clear(c.costWindow[:])
	clear(c.bitsWindow[:])
	c.windowPosition, c.staticPattern, c.sameCostB, c.meanP = 0, false, 0, 0
	for i := range c.lastScale {
		c.lastScale[i] = qpToScale(c.firstQP())
	}
	c.complexitySum = 0.01 * libm.Pow(7e5, c.compress) * libm.Pow(float64(c.blocks), 0.5) * c.tuneFactor()
	c.wantedBits = c.bitRate * c.frameTime
	c.normP = 0.01
	c.sumP = c.firstQP() * c.normP
	c.resetPredictors()
}

// wait blocks until the number of events is not less than a value. The caller must hold the mutex.
//
// Parameters:
//   - events: The value.
//   - atEnd: True if the function can also return when the encoder has no more frames.
func (c *rateControl) wait(events int, atEnd bool) {
	for c.events < events && !c.stopped && !(atEnd && c.finalCount != 0 && c.events >= 2*c.finalCount) {
		c.changed.Wait()
	}
}

// signal adds an event and starts the goroutines that wait. The caller must hold the mutex.
func (c *rateControl) signal() {
	c.events++
	c.changed.Broadcast()
}

// signalUpdate adds the event for an update in the middle of a frame. The caller must hold the mutex.
//
// Parameters:
//   - e: The entry of the frame.
func (c *rateControl) signalUpdate(e *rateEntry) {
	c.signal()
	if e.encodeOrder < c.params.FrameThreads-1 {
		c.signal() // No frame is complete at the start. Thus, this event takes the place of the end of a frame.
	}
}

// needsUpdate returns true if the rate control uses the bits of a frame before the frame ends.
func (c *rateControl) needsUpdate() bool { return c.params.Rate.Method == rateABR || c.buffered }

// skipUpdate lets the next frame start, if the rate control does not need the bits of this frame.
//
// Parameters:
//   - e: The entry of the frame.
func (c *rateControl) skipUpdate(e *rateEntry) {
	if !c.needsUpdate() {
		c.mutex.Lock()
		c.signalUpdate(e)
		c.mutex.Unlock()
	}
}

// finish tells the rate control the number of frames in the video.
//
// Parameters:
//   - count: The number of frames.
func (c *rateControl) finish(count int) {
	c.mutex.Lock()
	c.finalCount = count
	c.changed.Broadcast()
	c.mutex.Unlock()
}

// stop ends all functions that wait.
func (c *rateControl) stop() {
	c.mutex.Lock()
	c.stopped = true
	c.changed.Broadcast()
	c.mutex.Unlock()
}

// zone returns the zone for the current frame, or nil.
func (c *rateControl) zone() *Zone {
	zones := c.params.Rate.Zones
	for i := len(zones) - 1; i >= 0; i-- {
		if c.framesDone+1 >= zones[i].Start && c.framesDone < zones[i].End {
			return &zones[i]
		}
	}
	return nil
}

// applyZone returns the quantizer scale with the change from the zone of the current frame.
//
// Parameters:
//   - scale: The quantizer scale.
func (c *rateControl) applyZone(scale float64) float64 {
	zone := c.zone()
	switch {
	case zone == nil:
		return scale
	case zone.ForceQP:
		return qpToScale(float64(zone.QP))
	}
	return scale / float64(zone.BitrateFactor)
}

// start selects the quantizer of a frame. It waits until the earlier frames are sufficiently complete.
//
// Parameters:
//   - f: The frame.
//   - e: The entry for the frame.
func (c *rateControl) start(f *frameInfo, e *rateEntry) int {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.wait(e.encodeOrder*2, false)
	p, rate, s := c.params, &c.params.Rate, f.data.slice
	c.kind = s.kind
	e.kind = s.kind
	if !c.secondRun {
		e.isReference = f.low.kind != typeB
	}
	c.predictorKind = predictorOf(f.low.kind, s.kind)
	e.order = s.order
	if rate.StatRead {
		e.passEntry = c.saved[c.encodeOrders[e.order]]
	} else {
		e.sceneCut = false
	}
	e.active, e.fadeEnd, e.lastB = true, f.low.fadeEnd, f.low.lastB
	c.firstGroup = c.firstGroup || s.kind == sliceI
	if f.low.sceneCut {
		c.sceneTransition, e.sceneCut, c.predictorReset = true, true, e.encodeOrder
		c.resetPredictors()
	} else if s.kind != sliceB && !followsSceneCut(s) {
		c.sceneTransition = false
	}
	if e.encodeOrder < c.predictorReset+p.FrameThreads {
		e.rowPredictors[0][0].count = 0
	}
	e.bufferRate, e.rowComplexity, e.rowBits = c.fillRate, 0, 0
	if c.buffered {
		c.planFrame(f, e)
	}
	if c.secondRun && rate.Method == rateCRF {
		// The quantizers of the earlier pass are final.
		e.previousQP = scaleToQP(e.scale)
		e.scale = e.newScale
		e.rateQP = scaleToQP(e.newScale)
		f.data.rateQP, f.data.meanQP = e.rateQP, e.rateQP
		c.qp = int(e.rateQP + 0.5)
		e.planned = e.bitsAt(e.scale)
		c.framesDone++
		return c.qp
	}
	if c.average || c.secondRun {
		if c.average || c.buffered {
			c.updatePattern(f, e)
		}
		q := clip3(float64(rate.QPMin), float64(rate.QPMax), scaleToQP(c.estimateScale(f, e)))
		c.qp = int(q + 0.5)
		if rate.Grain {
			q = float64(c.qp)
		}
		e.rateQP, f.data.rateQP, f.data.meanQP = q, q, q
		e.complexity = c.lastComplexity
		c.addP()
	} else {
		c.startConstant(f)
	}
	if s.kind != sliceB {
		c.lastKind = s.kind
	}
	if f.forcedQP != 0 {
		c.qp = clip3(rate.QPMin, rate.QPMax, f.forcedQP-1)
		q := float64(c.qp)
		e.rateQP, f.data.rateQP, f.data.meanQP = q, q, q
		if c.average || c.secondRun {
			e.unlimitedQP = q
			c.lastScale[s.kind] = qpToScale(q)
			if e.order == 0 {
				c.lastScale[sliceP] = c.lastScale[s.kind] * math.Abs(rate.IPFactor)
			}
			e.planned = c.predictors[c.predictorKind].size(q, float64(c.currentCost))
		}
	}
	c.framesDone++
	return c.qp
}

// followsSceneCut returns true if the first reference of a slice is the first frame after a scene cut.
//
// Parameters:
//   - s: The slice.
func followsSceneCut(s *slice) bool {
	return s.kind != sliceI && s.references[0][0].frame.low.sceneCut
}

// startConstant sets the quantizer of a frame for the method with a constant quantizer.
//
// Parameters:
//   - f: The frame.
func (c *rateControl) startConstant(f *frameInfo) {
	c.qp = c.constantQP[c.kind]
	if c.kind == sliceB && f.low.kind != typeB {
		c.qp = (c.constantQP[sliceB] + c.constantQP[sliceP]) / 2
	}
	f.data.rateQP, f.data.meanQP = float64(c.qp), float64(c.qp)
	if zone := c.zone(); zone != nil {
		if zone.ForceQP {
			c.qp += zone.QP - c.constantQP[sliceP]
		} else {
			c.qp -= int(6 * libm.Log2(float64(zone.BitrateFactor)))
		}
	}
}

// updatePattern finds a sequence of frames that do not change. The first different frame after them gets a new start of
// the rate control.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) updatePattern(f *frameInfo, e *rateEntry) {
	c.currentCost = f.low.cost >> (c.params.BitDepth - 8)
	e.cost = c.currentCost
	if b := c.params.BFrames; b != 0 {
		if c.kind != sliceB && c.sameCostB > b {
			c.staticPattern = true
		} else if c.kind == sliceB && f.low.kind == typeB {
			if c.currentCost == c.lastCostB {
				c.sameCostB++
			} else if !e.lastB {
				c.staticPattern, c.lastCostB, c.sameCostB = false, c.currentCost, 0
			}
		}
	}
	if e.fadeEnd {
		c.staticPattern = true
	}
}

// addP adds the quantizer of the current frame to the mean value for the P frames.
func (c *rateControl) addP() {
	c.sumP = float64(c.sumP * 0.95)
	c.normP = float64(c.normP*0.95) + 1
	if c.kind == sliceI {
		c.sumP += float64(c.qp) + c.offsetI
	} else {
		c.sumP += float64(c.qp)
	}
}

// estimateScale returns the quantizer scale of a frame for a bit rate or for a quality.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) estimateScale(f *frameInfo, e *rateEntry) float64 {
	p, rate := c.params, &c.params.Rate
	if c.secondRun && c.kind != e.kind {
		p.log(LogError, "slice=%c but 2pass stats say %c", "BPI"[c.kind], "BPI"[e.kind])
	}
	if p.LiveMultiPass && rate.Method == rateABR || c.average {
		c.moveWindow(e)
	}
	var scale float64
	if c.kind == sliceB {
		scale = c.scaleOfB(f, e)
		e.planned = c.plannedSize(e, scale)
	} else {
		if c.secondRun {
			scale = c.scaleOfSecondRun(f, e)
		} else {
			scale = c.scaleOfFirstRun(f, e)
		}
		c.lastScale[c.kind] = scale
		if (e.order == 0 || c.lastScale[sliceP] < scale) && !(c.secondRun && !c.buffered) {
			c.lastScale[sliceP] = scale * math.Abs(rate.IPFactor)
		}
		e.planned = c.plannedSize(e, scale)
		if c.singleFrame {
			e.planned = c.fillRate
		}
	}
	if c.buffered {
		e.planned = min(e.planned, e.maximum)
	}
	e.estimated, e.newScale = e.planned, scale
	if c.kind == sliceB && e.lastB {
		if c.firstGroup && rate.Grain {
			c.meanP = float64((c.meanP + e.unlimitedQP) / 2)
			c.lastScale[sliceP] = qpToScale(c.meanP)
		}
		c.firstGroup = false
	}
	return scale
}

// plannedSize returns the number of bits that the rate control expects for the current frame.
//
// Parameters:
//   - e: The entry of the frame.
//   - scale: The quantizer scale.
func (c *rateControl) plannedSize(e *rateEntry, scale float64) float64 {
	if c.secondRun {
		return e.bitsAt(scale)
	}
	return c.predictors[c.predictorKind].size(scale, float64(c.currentCost))
}

// moveWindow adds the cost of a frame to the moving sum of the costs.
//
// Parameters:
//   - e: The entry of the frame.
func (c *rateControl) moveWindow(e *rateEntry) {
	at := c.windowPosition % slidingWindow
	last := float64(c.costWindow[(at+slidingWindow-1)%slidingWindow])
	switch {
	case c.windowPosition > slidingWindow:
		c.movingSum -= float64(float64(c.removedCost) * (1.0 / (1 << (slidingWindow - 1))))
		c.movingSum = float64(c.movingSum*0.5) + last
	case c.windowPosition == slidingWindow:
		c.movingSum += last
	case c.windowPosition > 0:
		c.movingSum = (c.movingSum + last) * 0.5
	}
	e.movingSum = c.movingSum
	c.removedCost, c.costWindow[at] = c.costWindow[at], e.cost
	c.windowPosition++
}

// scaleOfB returns the quantizer scale of a B frame. It is the mean value of the two nearest references with an offset.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) scaleOfB(f *frameInfo, e *rateEntry) float64 {
	p, rate, s := c.params, &c.params.Rate, f.data.slice
	before, after := s.references[0][0], s.references[1][0]
	q0, q1 := before.rateQP, after.rateQP
	i0, i1 := before.slice.kind == sliceI, after.slice.kind == sliceI
	d0, d1 := float64(abs(s.order-before.slice.order)), float64(abs(s.order-after.slice.order))
	// Do not use a reference before the scene cut after a new start of the rate control.
	if c.resetOrder >= 0 && before.slice.kind == sliceP && before.slice.order < c.resetOrder {
		i0, d0, q0 = i1, d1, q1
	}
	if before.slice.kind == sliceB && before.frame.low.kind != typeB {
		q0 -= float64(c.offsetB / 2)
	}
	if after.slice.kind == sliceB && after.frame.low.kind != typeB {
		q1 -= float64(c.offsetB / 2)
	}
	var q float64
	switch {
	case i0 && i1:
		q = float64((q0+q1)/2) + c.offsetI
	case i0:
		q = q1
	case i1:
		q = q0
	case rate.Grain && !c.secondRun:
		q = q1
	default:
		q = (float64(q0*d1) + float64(q1*d0)) / (d0 + d1)
	}
	if f.low.kind != typeB {
		q += float64(c.offsetB / 2)
	} else {
		q += c.offsetB
	}
	if c.sceneTransition {
		q = max(sceneCutQP, q)
		c.lastScale[sliceP] = max(qpToScale(sceneCutQP), c.lastScale[sliceP])
	}
	scale := qpToScale(q)
	e.unlimitedQP = q
	if rate.Grain && c.firstGroup {
		low, high := c.lastScale[sliceP]/c.scaleStep, c.lastScale[sliceP]*c.scaleStep
		overflow := c.correctRate(scale) / scale
		if !c.wasReset {
			scale = clip3(low, high, scale)
		}
		if c.meanP == 0 {
			c.meanP = e.unlimitedQP
		}
		if overflow != 1 {
			scale = c.scaleForGrain(overflow)
			q = scaleToQP(scale)
		}
		e.unlimitedQP = q
	}
	if c.buffered {
		low, high := c.lastScale[sliceP]/c.scaleStep, c.lastScale[sliceP]*c.scaleStep
		if c.constant && !rate.Grain {
			scale = c.correctRate(scale)
			if !c.wasReset {
				scale = clip3(low, high, scale)
			}
		}
		if !c.secondRun || p.LiveMultiPass {
			scale = c.limitScale(f, e, scale)
			if c.predictors[c.predictorKind].count == 1 {
				scale = clip3(low, high, scale)
			}
			c.lastScale[c.kind] = scale
		}
	}
	return scale
}

// scaleOfFirstRun returns the quantizer scale of an I frame or a P frame without data from an earlier pass.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) scaleOfFirstRun(f *frameInfo, e *rateEntry) (q float64) {
	p, rate := c.params, &c.params.Rate
	overflow, low, high := 1.0, c.leastScale, c.largestScale
	c.shortSum = float64(c.shortSum*0.5) + c.costPerTime(c.currentCost)
	c.shortCount = float64(c.shortCount*0.5) + 1
	e.coefficientBits, e.vectorBits, e.kind = int(int32(c.currentCost)), 0, c.kind
	e.blurredComplexity = c.shortSum / c.shortCount
	if rate.Method == rateCRF {
		q = c.applyZone(c.scaleFor(e, c.rateFactor))
	} else {
		c.restart(e, false)
		first := c.applyZone(c.scaleFor(e, c.wantedBits/c.complexitySum))
		tuned := c.correctRate(first)
		overflow = tuned / first
		q = first
		if c.midResidualFrames == 0 {
			q = tuned
		}
		nearEnd := p.TotalFrames != 0 && float64(c.framesDone) > 0.75*float64(p.TotalFrames)
		nearStart := c.framesDone < int(c.frameRate+0.5)
		if rate.Grain && c.kind != sliceI && c.framesDone != 0 && !nearEnd &&
			(overflow < 1.05 && overflow > 0.95 || nearStart) {
			q = c.scaleForGrain(overflow)
		}
	}
	switch {
	case c.kind == sliceI && p.KeyframeMax > 1 && c.lastKind != sliceI && !c.wasReset:
		if !rate.StrictCBR {
			q = qpToScale(c.sumP / c.normP)
		}
		q /= math.Abs(rate.IPFactor)
		c.meanP = 0
	case c.framesDone > 0:
		if rate.Method != rateCRF {
			low, high = c.lastScale[c.kind]/c.scaleStep, c.lastScale[c.kind]*c.scaleStep
			if c.midResidualFrames == 0 || rate.Grain {
				if overflow > 1.1 && c.framesDone > 3 {
					high *= c.scaleStep
				} else if overflow < 0.9 {
					low /= c.scaleStep
				}
			}
			q = clip3(low, high, q)
		}
	case c.compress != 1 && rate.Method == rateCRF:
		q = qpToScale(c.firstQP()) / math.Abs(rate.IPFactor)
	case !c.buffered && rate.Method == rateABR:
		if high = qpToScale(largestStartQP); rate.Grain {
			high = qpToScale(grainStartQP)
		}
		q = min(high, q)
	}
	q = clip3(low, high, q)
	if c.sceneTransition {
		least := qpToScale(sceneCutQP)
		q, c.lastScale[sliceP] = max(least, q), max(least, c.lastScale[sliceP])
	}
	c.addMeanP(e, q)
	q = c.limitScale(f, e, q)
	if c.buffered && followsSceneCut(f.data.slice) {
		q = clip3(low, high, q)
	}
	return q
}

// addMeanP sets the quantizer without the limits of the rate buffer, and adds it to the mean value of the P frames.
//
// Parameters:
//   - e: The entry of the frame.
//   - scale: The quantizer scale.
func (c *rateControl) addMeanP(e *rateEntry, scale float64) {
	e.unlimitedQP = scaleToQP(scale)
	if c.kind == sliceP {
		if c.meanP == 0 {
			c.meanP = e.unlimitedQP
		}
		c.meanP = float64((c.meanP + e.unlimitedQP) / 2)
	}
}

// costPerTime returns a cost for a frame with a normal duration.
//
// Parameters:
//   - cost: The cost of the frame.
func (c *rateControl) costPerTime(cost int64) float64 {
	return float64(cost) / (limitDuration(c.frameTime) / normalDuration)
}

// scaleFor returns the quantizer scale from the complexity of a frame.
//
// Parameters:
//   - e: The entry of the frame.
//   - factor: The factor for the rate or for the quality.
func (c *rateControl) scaleFor(e *rateEntry, factor float64) float64 {
	return c.scaleOfPass(&e.passEntry, factor)
}

// scaleOfPass returns the quantizer scale from the complexity of a frame.
//
// Parameters:
//   - e: The data of the frame.
//   - factor: The factor for the rate or for the quality.
func (c *rateControl) scaleOfPass(e *passEntry, factor float64) float64 {
	rate := &c.params.Rate
	if e.coefficientBits+e.vectorBits == 0 {
		return c.lastScale[e.kind]
	}
	if rate.CUTree && !rate.HEVCAQ {
		duration := float64(c.params.FrameRateDen) / float64(2*c.params.FrameRateNum)
		c.lastComplexity = libm.Pow(normalDuration/limitDuration(2*duration), 1-rate.Compress)
	} else {
		c.lastComplexity = libm.Pow(e.blurredComplexity, 1-rate.Compress)
	}
	return c.lastComplexity / factor
}

// correctRate changes a quantizer scale if the stream has too many bits or too few bits.
//
// Parameters:
//   - scale: The quantizer scale.
func (c *rateControl) correctRate(scale float64) float64 {
	p := c.params
	buffer := 2 * c.tolerance * c.bitRate
	done := float64(c.framesDone-p.FrameThreads+1) * c.frameTime
	wanted, bits := float64(done*c.bitRate), c.totalBits
	if p.TotalFrames != 0 && float64(p.TotalFrames) <= 2*c.frameRate {
		buffer = float64(p.TotalFrames) * (c.bitRate / c.frameRate)
		bits = c.encodedBits
	}
	if wanted > 0 && bits > 0 && (c.midResidualFrames == 0 || p.Rate.StrictCBR || p.Rate.Grain) {
		buffer *= max(1, math.Sqrt(done))
		scale *= clip3(0.5, 2, 1+(float64(bits)-wanted)/buffer)
	}
	return scale
}

// scaleForGrain returns the quantizer scale for a video with film grain. The steps of the quantizer are small.
//
// Parameters:
//   - overflow: The number of bits of the stream, as a part of the number of bits that the caller asked for.
func (c *rateControl) scaleForGrain(overflow float64) float64 {
	last, mean := c.lastScale[sliceP], qpToScale(c.meanP)
	now, each := int(scaleToQP(last)+0.5), float64(int(c.frameRate+0.5))
	next, step := now-1, c.scaleStep
	if overflow > 1.1 {
		next, step = now+2, overflow
	} else if overflow > 1 {
		next = now + 1
	}
	current, projected := float64(c.bitsForQP[now]*each), float64(each*c.bitsForQP[next])
	switch {
	case current > 0 && projected > 0:
		if math.Abs(projected-c.bitRate) < math.Abs(current-c.bitRate) {
			return qpToScale(float64(next))
		}
	case overflow > 1:
		return mean * step
	case overflow < 1:
		return mean / step
	}
	return last
}

// update adds the bits of the first rows of a frame, before the frame ends.
//
// Parameters:
//   - e: The entry of the frame.
//   - bits: The number of bits.
func (c *rateControl) update(e *rateEntry, bits int64) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	p := c.params
	e.rowBits = bits
	if !p.Rate.StatWrite && !p.Rate.StatRead {
		if e.kind == sliceI {
			if c.midResidualFrames != 0 {
				e.rowBits += int64(c.midResidualCost * c.midResidualFrames)
			}
			if p.TotalFrames != 0 && c.spreadFrames > p.TotalFrames-c.framesDone {
				c.spreadFrames, c.spreadPart = 0, 0
			} else {
				c.spreadFrames = max(int(float64(c.spreadFrames)/1.1), leastSpreadFrames)
				c.spreadPart = max(c.spreadPart/1.1, leastSpreadPart)
			}
			e.spreadFrames, e.spreadPart = c.spreadFrames, c.spreadPart
			c.midResidualFrames = min(e.spreadFrames, p.KeyframeMax)
			c.midResidualCost = residualOf(e.rowBits, e.spreadPart, c.midResidualFrames)
			e.rowBits -= int64(c.midResidualCost * c.midResidualFrames)
		} else if c.midResidualFrames != 0 {
			e.rowBits += int64(c.midResidualCost)
			c.midResidualFrames--
		}
	}
	e.rowComplexity = c.complexityOf(e, e.rowBits)
	c.complexitySum += e.rowComplexity
	c.totalBits += e.rowBits
	c.signalUpdate(e)
}

// residualOf returns the number of bits of an I frame that each subsequent frame gets.
//
// Parameters:
//   - bits: The number of bits of the I frame.
//   - part: The part of these bits that the subsequent frames get.
//   - frames: The number of subsequent frames.
func residualOf(bits int64, part float64, frames int) int {
	if frames == 0 {
		return 0
	}
	return int(int32(float64(bits) * part / float64(frames)))
}

// complexityOf returns the complexity of a frame from its number of bits.
//
// Parameters:
//   - e: The entry of the frame.
//   - bits: The number of bits.
func (c *rateControl) complexityOf(e *rateEntry, bits int64) float64 {
	v := float64(bits) * qpToScale(e.rateQP)
	if e.kind != sliceB {
		return v / e.complexity
	}
	return v / (e.complexity * math.Abs(c.params.Rate.PBFactor))
}

// restart sets the start values again when a scene with many details follows frames that are almost empty.
//
// Parameters:
//   - e: The entry of the frame.
//   - done: True at the end of the frame.
func (c *rateControl) restart(e *rateEntry, done bool) {
	if float64(e.cost) <= 4*e.movingSum && !e.sceneCut && !e.fadeEnd {
		return
	}
	if !c.wasReset && e.movingSum > 0 && (c.staticPattern || c.params.BFrames == 0) {
		frames := min(max(c.windowPosition-c.params.FrameThreads, 0), slidingWindow)
		wanted := int64(float64(frames) * c.bitRate * c.frameTime)
		sum := int64(0)
		for _, bits := range c.bitsWindow {
			sum += bits
		}
		underflow := float64(sum-wanted) / (2 * c.tolerance * c.bitRate)
		if (underflow < float64(float32(0.0001)) || e.fadeEnd) && !done {
			c.reset()
			c.complexitySum /= c.tuneFactor()
			c.shortSum, c.shortCount = c.costPerTime(e.cost), 1
			c.wasReset, c.resetOrder = true, e.order
		}
	} else if c.wasReset && done {
		c.wasReset = false
	}
}

// end adds the results of a frame. It returns the number of bits that the stream needs to fill the buffer.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
//   - bits: The number of bits of the frame.
func (c *rateControl) end(f *frameInfo, e *rateEntry, bits int64) (filler int) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	p, rate, d, actual := c.params, &c.params.Rate, f.data, bits
	c.wait((e.encodeOrder+p.FrameThreads)*2-1, true)
	c.measureQP(d, e)
	if c.average && rate.Method == rateABR {
		c.restart(e, true)
	}
	if c.average && !c.wasReset {
		if !rate.StatWrite {
			if e.kind == sliceI {
				bits += int64(c.residualCost * c.residualFrames)
				c.residualFrames = min(e.spreadFrames, p.KeyframeMax)
				c.residualCost = residualOf(bits, e.spreadPart, c.residualFrames)
				bits -= int64(c.residualCost * c.residualFrames)
			} else if c.residualFrames != 0 {
				bits += int64(c.residualCost)
				c.residualFrames--
			}
		}
		c.complexitySum += c.complexityOf(e, bits) - e.rowComplexity
		c.wantedBits += float64(c.frameTime * c.bitRate)
		c.totalBits += bits - e.rowBits
		c.encodedBits += actual
		if at := c.windowPosition - p.FrameThreads; at >= 0 {
			c.bitsWindow[at%slidingWindow] = actual
		}
		if e.kind != sliceI {
			mean := &c.bitsForQP[int(e.rateQP+0.5)]
			if *mean == 0 {
				*mean = float64(actual)
			} else {
				*mean = (*mean + float64(actual)) * 0.5
			}
		}
	}
	if c.secondRun {
		c.expectedSum += e.bitsAt(qpToScale(float64(e.qp)))
		c.totalBits += bits - e.rowBits
	}
	filler = c.updateBuffer(actual, e)
	e.active = false
	c.signal()
	return filler
}

// measureQP calculates the mean quantizers of a frame after the encoder changed the quantizers of its blocks.
//
// Parameters:
//   - d: The data of the frame.
//   - e: The entry of the frame.
func (c *rateControl) measureQP(d *frameData, e *rateEntry) {
	p, rate := c.params, &c.params.Rate
	adaptive := rate.AQMode != aqNone || p.AQMotion
	if !adaptive && !c.buffered {
		return
	}
	sumRate, sumAdaptive := 0.0, 0.0
	for i := range d.rowStats {
		sumRate += d.rowStats[i].sumRateQP
		sumAdaptive += d.rowStats[i].sumAdaptiveQP
	}
	if c.buffered && !(c.secondRun && rate.Method == rateCRF) {
		d.rateQP = clip3(float64(rate.QPMin), float64(rate.QPMax), sumRate/float64(len(d.ctuStats)))
		e.rateQP = d.rateQP
	}
	d.meanQP = d.rateQP
	if adaptive {
		d.meanQP = sumAdaptive / float64(len(d.ctuStats)*p.partitions)
	}
}

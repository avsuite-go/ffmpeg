// The model of the decoder buffer in the x265 encoder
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

// Ported to Go from encoder/ratecontrol.cpp in x265 4.2, commit e444744c.

package x265

import "math/bits"

const (
	bitRateShift    = 6 // The shift of the values for the bit rate in the stream.
	bufferSizeShift = 4 // The shift of the values for the size of the buffer.
	largestBuffer   = 8000000

	fillerOverhead = 6 // The number of bytes in a unit that fills the buffer, without its data.
)

// sizePredictor calculates the number of bits for a cost from the lookahead. It learns from the results.
type sizePredictor struct {
	least       float64
	coefficient float64
	count       float64
	decay       float64
	offset      float64
}

// newPredictor returns a predictor with its start values.
//
// Parameters:
//   - coefficient: The number of bits for each unit of the cost.
func newPredictor(coefficient float64) sizePredictor {
	return sizePredictor{least: coefficient / 4, coefficient: coefficient, count: 1, decay: 0.5}
}

// size returns the number of bits for a cost.
//
// Parameters:
//   - scale: The quantizer scale.
//   - cost: The cost.
func (p *sizePredictor) size(scale, cost float64) float64 {
	return (float64(p.coefficient*cost) + p.offset) / (scale * p.count)
}

// update adds a result.
//
// Parameters:
//   - scale: The quantizer scale.
//   - cost: The cost.
//   - size: The number of bits.
func (p *sizePredictor) update(scale, cost, size float64) {
	if cost < 10 {
		return
	}
	old, oldOffset := p.coefficient/p.count, p.offset/p.count
	next := max((float64(size*scale)-oldOffset)/cost, p.least)
	limited := clip3(old/2, old*2, next)
	offset := float64(size*scale) - float64(limited*cost)
	if offset >= 0 {
		next = limited
	} else {
		offset = 0
	}
	p.count = float64(p.count*p.decay) + 1
	p.coefficient = float64(p.coefficient*p.decay) + next
	p.offset = float64(p.offset*p.decay) + offset
}

// predictorOf returns the index of the predictor for a frame.
//
// Parameters:
//   - frameKind: The type of the frame.
//   - kind: The type of the slices.
func predictorOf(frameKind, kind int) int {
	if frameKind == typeBRef {
		return predictorForBRef
	}
	return kind
}

// rateBuffer is the model of the buffer in the decoder.
type rateBuffer struct {
	predictors  [4]sizePredictor // For the slices B, P and I, and for the B frames that other frames refer to.
	size        float64
	fillRate    float64 // The number of bits that go into the buffer for each frame.
	largestRate float64
	filled      float64 // The number of bits in the buffer after the last complete frame.
	expected    float64 // The same number if each frame in progress has its expected size.
	lastFrame   int     // The number of frames until the buffer must have its final number of bits, or 0.
	predicted   int64
	leastFill   float64
	mostFill    float64
	singleFrame bool // The buffer has space for only one frame.
	period      bufferingPeriod
}

// resetPredictors sets the start values of the predictors for the frames.
func (c *rateControl) resetPredictors() {
	for i := range c.predictors {
		c.predictors[i] = newPredictor(1)
	}
	c.predictors[sliceB], c.predictors[predictorForBRef] = newPredictor(0.75), newPredictor(0.75)
	if c.params.Rate.Grain {
		c.predictors[sliceP] = newPredictor(0.75)
	}
}

// checkBuffer corrects the settings of the rate buffer that are not possible.
func (c *rateControl) checkBuffer() {
	p, rate := c.params, &c.params.Rate
	rate.VBVBufferSize = clip3(0, largestBuffer, rate.VBVBufferSize)
	rate.VBVMaxBitrate = clip3(0, largestBuffer, rate.VBVMaxBitrate)
	rate.VBVBufferInit = clip3(0, largestBuffer, rate.VBVBufferInit)
	p.VBVEnd = clip3(0, largestBuffer, p.VBVEnd)
	switch {
	case rate.VBVBufferSize == 0:
		if rate.VBVMaxBitrate != 0 {
			p.log(LogWarning, "VBV maxrate specified, but no bufsize, ignored")
			rate.VBVMaxBitrate = 0
		}
	case rate.Method == rateCQP:
		p.log(LogWarning, "VBV is incompatible with constant QP, ignored.")
		rate.VBVBufferSize, rate.VBVMaxBitrate = 0, 0
	case rate.VBVMaxBitrate == 0 && rate.Method == rateABR:
		p.log(LogWarning, "VBV maxrate unspecified, assuming CBR")
		rate.VBVMaxBitrate = rate.Bitrate
	case rate.VBVMaxBitrate == 0:
		p.log(LogWarning, "VBV bufsize set but maxrate unspecified, ignored")
		rate.VBVBufferSize = 0
	case rate.VBVMaxBitrate < rate.Bitrate && rate.Method == rateABR:
		p.log(LogWarning, "max bitrate less than average bitrate, assuming CBR")
		rate.Bitrate = rate.VBVMaxBitrate
	}
	c.buffered = rate.VBVMaxBitrate > 0 && rate.VBVBufferSize > 0
	if p.VBVEnd != 0 && !c.buffered {
		p.log(LogWarning, "vbv-end requires VBV parameters, ignored")
		p.VBVEnd = 0
	}
	if p.HRD && !c.buffered {
		p.log(LogWarning, "NAL HRD parameters require VBV parameters, ignored")
		p.HRD = false
	}
	c.constant = rate.Method == rateABR && c.buffered && rate.VBVMaxBitrate <= rate.Bitrate
	if rate.StrictCBR && !c.constant {
		p.log(LogWarning, "strict CBR set without CBR mode, ignored")
		rate.StrictCBR = false
	}
	if rate.StrictCBR {
		c.tolerance = 0.7
	}
}

// startBuffer calculates the sizes and the rates of the buffer.
//
// Parameters:
//   - sps: The parameters of the sequence.
func (c *rateControl) startBuffer(sps *sequenceParameterSet) {
	p, rate := c.params, &c.params.Rate
	if least := int(float64(rate.VBVMaxBitrate) / c.frameRate); rate.VBVBufferSize < least {
		rate.VBVBufferSize = least
		p.log(LogWarning, "VBV buffer size cannot be smaller than one frame, using %d kbit", least)
	}
	size, speed := uint64(rate.VBVBufferSize)*1000, uint64(rate.VBVMaxBitrate)*1000
	if p.HRD && p.DecoderMaxRate == 0 {
		// The values in the stream have fewer bits than the settings.
		r := &sps.display.buffer
		size = uint64(uint32(r.cpbSizeValue) << (r.cpbSizeScale + bufferSizeShift))
		speed = uint64(uint32(r.bitRateValue) << (r.bitRateScale + bitRateShift))
	}
	c.fillRate, c.largestRate, c.size = float64(speed)/c.frameRate, float64(speed), float64(size)
	c.singleFrame = c.fillRate*1.1 > c.size
	if rate.VBVBufferInit > 1 {
		rate.VBVBufferInit = clip3(0, 1, rate.VBVBufferInit/float64(rate.VBVBufferSize))
	}
	if p.VBVEnd > 1 {
		p.VBVEnd = clip3(0, 1, p.VBVEnd/float64(rate.VBVBufferSize))
	}
	p.VBVEndAdjust = min(p.VBVEndAdjust, 1)
	rate.VBVBufferInit = clip3(0, 1, max(rate.VBVBufferInit, c.fillRate/c.size))
	c.filled = c.size * rate.VBVBufferInit
	c.leastFill, c.mostFill = p.MinVBVFullness/100, 1-p.MaxVBVFullness/100
}

// describeBuffer writes the sizes and the rates of the buffer into the parameters of the sequence.
//
// Parameters:
//   - sps: The parameters of the sequence.
func (c *rateControl) describeBuffer(sps *sequenceParameterSet) {
	p, d, r := c.params, &sps.display, &sps.display.buffer
	size, speed := uint64(p.Rate.VBVBufferSize)*1000, uint64(p.Rate.VBVMaxBitrate)*1000
	r.constantRate = c.constant
	r.bitRateScale = clip3(0, 15, bits.TrailingZeros64(speed)-bitRateShift)
	r.bitRateValue = int(speed >> (r.bitRateScale + bitRateShift))
	r.cpbSizeScale = clip3(0, 15, bits.TrailingZeros64(size)-bufferSizeShift)
	r.cpbSizeValue = int(size >> (r.cpbSizeScale + bufferSizeShift))
	speed, size = uint64(r.bitRateValue)<<(r.bitRateScale+bitRateShift), uint64(r.cpbSizeValue)<<(r.cpbSizeScale+bufferSizeShift)
	const longest = 0.5 // The longest delay in seconds.
	scale, ticks := float64(d.timeScale), float64(d.unitsInTick)
	removal := int(min(float64(p.KeyframeMax)*longest*scale/ticks, infinite))
	output := int(float64(sps.maxBuffering[sps.layers-1]) * longest * scale / ticks)
	delay := int(90000*float64(size)/float64(speed) + 0.5)
	r.initialRemovalLength = 2 + clip3(4, 22, bits.Len32(uint32(delay)))
	r.removalLength = clip3(4, 31, bits.Len32(uint32(removal)))
	r.outputLength = clip3(4, 31, bits.Len32(uint32(output)))
}

// startPeriod calculates the delays at a key frame for the stream.
//
// Parameters:
//   - sps: The parameters of the sequence.
//   - concatenation: True if the stream continues an earlier stream.
func (c *rateControl) startPeriod(sps *sequenceParameterSet, concatenation bool) bufferingPeriod {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	r := &sps.display.buffer
	speed := int64(int32(r.bitRateValue << (r.bitRateScale + bitRateShift)))
	filled, size := int64(c.filled), int64(r.cpbSizeValue)<<(r.cpbSizeScale+bufferSizeShift)
	if filled < 0 || filled > size {
		problem := "overflow"
		if filled < 0 {
			problem = "underflow"
		}
		c.params.log(LogWarning, "CPB %s: %.0f bits in a %.0f-bit buffer", problem, float64(float32(filled)), float64(float32(size)))
	}
	c.period = bufferingPeriod{concatenation: concatenation, delayDelta: 1, delay: int(uint32(90000 * filled / speed))}
	c.period.offset = int(uint32(90000*size/speed - int64(c.period.delay)))
	return c.period
}

// planFrame calculates the limits of the rate buffer for a frame.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
func (c *rateControl) planFrame(f *frameInfo, e *rateEntry) {
	p := c.params
	if e.rowPredictors[0][0].count == 0 {
		for i := range e.rowPredictors {
			e.rowPredictors[i] = [2]sizePredictor{newPredictor(0.25), newPredictor(0.25)}
		}
	}
	// Expect that each frame in progress has the size that the rate control selected.
	c.predicted, c.expected = c.totalBits, c.filled
	for _, other := range c.entries {
		if !other.active || other.order == e.order {
			continue
		}
		size := other.planned
		if !p.Rate.ConstVBV {
			size = max(other.estimated, size)
		}
		c.expected = min(max(c.expected-float64(int64(size)), 0)+other.bufferRate, c.size)
		if c.secondRun {
			c.predicted += int64(size)
		}
	}
	e.bufferFill, e.adjustEnd = c.expected, false
	if p.VBVEnd != 0 && (f.bufferEnd != 0 ||
		p.TotalFrames != 0 && float64(e.encodeOrder) >= p.VBVEndAdjust*float64(p.TotalFrames)) {
		if c.lastFrame == 0 {
			c.lastFrame = p.TotalFrames
			if f.bufferEnd != 0 {
				c.lastFrame = int((1 / p.VBVEndAdjust) * float64(e.encodeOrder))
			}
		}
		e.endFrames, e.adjustEnd, e.targetFill = c.lastFrame-e.encodeOrder, true, 0
	}
	t := c.profile
	if t.profile > profileMain10 || t.level == levelNone {
		e.maximum = 1e9
		return
	}
	if f.low.keyframe {
		e.maximum = 8 * 1.5 * max(float64(p.Width*p.Height), 1./300*float64(t.maxLumaRate)) / float64(t.minCompression)
	} else {
		e.maximum = 8 * 1.5 * float64(t.maxLumaRate) * c.frameTime / float64(t.minCompression)
	}
	e.maximum *= p.MaxAccessUnitSize
}

// limitScale changes the quantizer scale of a frame to keep the number of bits in the buffer in the correct range.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
//   - q: The quantizer scale.
func (c *rateControl) limitScale(f *frameInfo, e *rateEntry, q float64) float64 {
	p := c.params
	if !c.buffered || c.currentCost <= 0 {
		return clip3(c.leastScale, c.largestScale, q)
	}
	first, sizes, cost := q, &c.predictors[c.predictorKind], float64(c.currentCost)
	if p.Lookahead != 0 || p.Rate.CUTree || p.SceneCut != 0 || p.BAdapt != 0 && p.BFrames != 0 {
		q = max(first/2, c.limitWithLookahead(f, e, q))
	} else {
		q = max(first, c.limitWithoutLookahead(q))
	}
	if size := sizes.size(q, cost); size > e.maximum {
		q *= size / e.maximum
	}
	// A frame with more details than the frames before it must not get a much smaller quantizer.
	wrong := e.movingSum != 0 && float64(c.currentCost) >= e.movingSum && q <= first/2
	if !c.constant || wrong {
		q = max(first, q)
	}
	if c.rateFactorUp != 0 {
		return clip3(c.leastScale, min(c.largestScale, qpToScale(scaleToQP(first)+c.rateFactorUp)), q)
	}
	return clip3(c.leastScale, c.largestScale, q)
}

// limitWithLookahead changes the quantizer scale of a frame until the buffer is correct after the frames of the lookahead.
//
// Parameters:
//   - f: The frame.
//   - e: The entry of the frame.
//   - q: The quantizer scale.
func (c *rateControl) limitWithLookahead(f *frameInfo, e *rateEntry, q float64) float64 {
	p, rate := c.params, &c.params.Rate
	const increased, decreased = 1, 2
	for changes, i := 0, 0; i < 1000 && changes != increased|decreased; i++ {
		fill, duration := c.fillAfterLookahead(f, q)
		if e.adjustEnd {
			change := p.VBVEnd - c.expected/c.size
			if e.endFrames > 0 {
				change /= float64(e.endFrames)
			}
			e.targetFill = c.expected + float64(c.size*change)
			done := true
			if fill < e.targetFill {
				q, changes, done = q*1.01, changes|increased, false
			}
			if fill > p.VBVEnd*c.size {
				q, changes, done = q/1.01, changes|decreased, false
			}
			if done {
				break
			}
			continue
		}
		part := 1.0
		if rate.StrictCBR {
			part = clip3(0.4, 1, duration)
		}
		half := float64(duration * c.largestRate * 0.5)
		if fill < min(c.expected+half, c.size*(c.leastFill*part)) {
			q *= 1.01
			changes |= increased
			continue
		}
		most := clip3(c.size*(1-float64(c.mostFill*part)), c.size, c.expected-half)
		if (c.constant || c.secondRun) && fill > most && !c.sceneTransition {
			q /= 1.01
			changes |= decreased
			continue
		}
		break
	}
	return q
}

// fillAfterLookahead returns the number of bits in the buffer after the frames of the lookahead, and the duration of
// these frames.
//
// Parameters:
//   - f: The current frame.
//   - q: The quantizer scale of the current frame.
func (c *rateControl) fillAfterLookahead(f *frameInfo, q float64) (fill, duration float64) {
	rate := &c.params.Rate
	fill, duration = c.expected-c.predictors[c.predictorKind].size(q, float64(c.currentCost)), c.frameTime
	var scales [3]float64
	switch c.kind {
	case sliceI:
		scales[sliceP] = q * rate.IPFactor
	case sliceB:
		scales[sliceP] = q / rate.PBFactor
	default:
		scales[sliceP] = q
	}
	scales[sliceB], scales[sliceI] = scales[sliceP]*rate.PBFactor, scales[sliceP]/rate.IPFactor
	wanted := float64(c.largestRate * c.frameTime)
	for j := 0; fill >= 0; j++ {
		kind := f.low.plannedType[j]
		if kind == typeAuto || duration >= 1 {
			break
		}
		duration += c.frameTime
		if fill+wanted <= c.size {
			fill += wanted
		}
		cost := f.low.plannedCost[j] >> (c.params.BitDepth - 8)
		fill -= c.predictors[predictorOf(kind, sliceKind(kind))].size(scales[sliceKind(kind)], float64(cost))
	}
	return fill, duration
}

// limitWithoutLookahead changes the quantizer scale of a frame with only the data of the current frame.
//
// Parameters:
//   - q: The quantizer scale.
func (c *rateControl) limitWithoutLookahead(q float64) float64 {
	sizes, cost := &c.predictors[c.predictorKind], float64(c.currentCost)
	if (c.kind != sliceI || c.lastKind == sliceI) && c.expected/c.size < c.leastFill {
		q /= clip3(0.5, 1, 2*c.expected/c.size)
	}
	size, most, least := sizes.size(q, cost), 1.0, 2.0
	if c.size >= 5*c.fillRate {
		most = 2
	}
	if c.singleFrame {
		least = 1
	}
	for range 10 {
		factor := 1.0
		if size > c.expected/most {
			factor = clip3(0.2, 1, c.expected/(most*size))
		}
		q /= factor
		size *= factor
		if size < c.fillRate/least {
			q *= size * least / c.fillRate
		}
		size = sizes.size(q, cost)
	}
	return q
}

// predictFrame returns the number of bits of a frame from the rows that are complete and from the costs of the other rows.
//
// Parameters:
//   - d: The data of the frame.
//   - e: The entry of the frame.
//   - qp: The quantizer.
func (c *rateControl) predictFrame(d *frameData, e *rateEntry, qp float64) (size float64, done int32) {
	scale, shift, kind := qpToScale(qp), c.params.BitDepth-8, d.slice.kind
	columns, ref, rows := d.slice.sps.cusInWidth, d.slice.references[0][0], &e.rowPredictors[kind]
	var rest uint32
	for row := range d.rowStats {
		r := &d.rowStats[row]
		done += int32(r.bits)
		cost := (r.satdForBuffer - r.satd) >> shift
		if cost == 0 {
			continue
		}
		expected := rows[0].size(scale, float64(cost))
		if kind == sliceI || c.params.Rate.ConstVBV {
			rest += uint32(int32(expected))
			continue
		}
		var refCost, refBits uint32
		if first := int(r.encoded); first != 0 {
			for i := first + 1; i < columns*(row+1); i++ {
				refCost += ref.ctuStats[i].cost
				refBits += ref.ctuStats[i].totalBits
			}
		} else {
			refCost, refBits = ref.rowStats[row].satdForBuffer, ref.rowStats[row].bits
		}
		refCost >>= shift
		refScale := ref.rowStats[row].qpScale
		switch {
		case kind != sliceP:
		case scale < refScale:
			// The quantizer is less than the quantizer of the reference. Thus, more blocks use the same picture.
			expected += rows[1].size(scale, float64((r.intraForBuffer-r.intraSatd)>>shift))
		case ref.slice.kind == kind && refScale > 0 && refBits > 0 && abs(int32(refCost-cost)) < int32(cost)/2:
			expected = (expected + float64(refBits*cost/refCost)*refScale/scale) * 0.5
		}
		rest += uint32(int32(expected))
	}
	return float64(rest + uint32(done)), done
}

// checkRow changes the quantizer after a row, to keep the number of bits in the buffer in the correct range. It returns
// the new quantizer, and true if the encoder must encode the row again. The caller must hold the mutex.
//
// Parameters:
//   - d: The data of the frame.
//   - e: The entry of the frame.
//   - row: The row of coding tree units.
//   - last: True for the last row of a slice.
//   - qp: The quantizer of the row.
func (c *rateControl) checkRow(d *frameData, e *rateEntry, row int, last bool, qp float64) (float64, bool) {
	p, rate, r := c.params, &c.params.Rate, &d.rowStats[row]
	shift, scale, rows := p.BitDepth-8, qpToScale(qp), &e.rowPredictors[d.slice.kind]
	rows[0].update(scale, float64(r.satd>>shift), float64(r.bits))
	if d.slice.kind != sliceI && !rate.ConstVBV && qp < d.slice.references[0][0].rowStats[row].qp {
		rows[1].update(scale, float64(r.intraSatd>>shift), float64(r.bits))
	}
	before, step := qp, float64(rate.QPStep)
	absoluteHigh, absoluteLow := float64(rate.QPMax), float64(rate.QPMin)
	if c.rateFactorUp != 0 {
		absoluteHigh = min(absoluteHigh, e.unlimitedQP+c.rateFactorUp)
	}
	if c.rateFactorDown != 0 {
		absoluteLow = max(absoluteLow, e.unlimitedQP-c.rateFactorDown)
	}
	high, low := min(before+step, absoluteHigh), max(before-step, absoluteLow)
	left := e.bufferFill - e.planned
	allowed := max(0.05, 1/float64(len(d.rowStats)))
	if last {
		e.estimated, _ = c.predictFrame(d, e, qp)
		if e.estimated > e.bufferFill-float64(c.fillRate*allowed) && qp < high {
			return high, true
		}
		return qp, false
	}
	tolerance := left / float64(p.FrameThreads) * c.tolerance
	size, done := c.predictFrame(d, e, qp)
	if float64(done) < float64(float32(0.05))*e.planned {
		high, absoluteHigh = before, before
	}
	if e.kind != sliceI || rate.StrictCBR && e.order > 0 {
		tolerance *= 0.5
	}
	if !c.constant {
		low = max(low, e.unlimitedQP)
	}
	needed := c.wantedBits
	if p.TotalFrames != 0 {
		needed = float64(p.TotalFrames) * c.bitRate / c.frameRate
	}
	overshoot := func() float64 { return (size + float64(c.totalBits) - c.wantedBits) / needed }
	// Each change moves the quantizer by one half.
	change := func(by float64) {
		qp += by
		size, _ = c.predictFrame(d, e, qp)
	}
	const endBias = 0.95
	over := func() bool {
		return size > e.planned+tolerance || e.bufferFill-size < left*0.5 || size > e.planned && qp < e.unlimitedQP ||
			e.adjustEnd && e.bufferFill-size < e.targetFill*endBias
	}
	for qp < high && over() && (!rate.StrictCBR || overshoot() > 0.1) {
		change(0.5)
	}
	under := func() bool {
		return size < e.planned*float64(float32(0.8)) && qp <= before ||
			size < (e.bufferFill-c.size+c.fillRate)*1.1 || e.adjustEnd && e.bufferFill-size > e.targetFill*endBias
	}
	for qp > low && (qp > d.rowStats[0].qp || c.singleFrame) && under() && (!rate.StrictCBR || overshoot() < 0) {
		change(-0.5)
	}
	if rate.StrictCBR && p.TotalFrames != 0 {
		part := float64(c.framesDone) / float64(p.TotalFrames)
		for qp < high && qp < e.unlimitedQP+float64(step*part) && part > 0.75 && overshoot() > 0 {
			change(0.5)
		}
		if qp > d.rowStats[0].qp && overshoot() < -0.1 && part > 0.5 && size < e.planned-tolerance {
			change(-0.5)
		}
	}
	for qp < absoluteHigh && (e.bufferFill-size < c.fillRate*allowed || e.maximum-size < e.maximum*allowed) {
		change(0.5)
	}
	e.estimated = size
	// Encode the row again with a quantizer between the two values if the change is large.
	if qp > high && before < high {
		return clip3(before+1, high, (before+qp)*0.5), true
	}
	if rate.RateFactorMin != 0 && qp < low && before > low {
		return clip3(low, before, (before+qp)*0.5), true
	}
	return qp, false
}

// updateBuffer adds the bits of a frame to the model of the buffer. It returns the number of bits that the stream needs
// to fill the buffer.
//
// Parameters:
//   - size: The number of bits of the frame.
//   - e: The entry of the frame.
func (c *rateControl) updateBuffer(size int64, e *rateEntry) (filler int) {
	kind := e.kind
	if kind == sliceB && e.isReference {
		kind = predictorForBRef
	}
	if e.cost >= int64(c.blocks) && e.encodeOrder >= c.predictorReset {
		c.predictors[kind].update(qpToScale(e.rateQP), float64(e.cost), float64(size))
	}
	if !c.buffered {
		return 0
	}
	c.filled -= float64(size)
	if c.filled < 0 {
		c.params.log(LogWarning, "poc:%d, VBV underflow (%.0f bits)", e.order, c.filled)
	}
	c.filled = max(c.filled, 0) + e.bufferRate
	if !c.params.Rate.StrictCBR {
		c.filled = min(c.filled, c.size)
		return 0
	}
	if c.filled > c.size {
		filler = int(c.filled-c.size) + fillerOverhead*8
	}
	c.filled -= float64(filler)
	return filler
}

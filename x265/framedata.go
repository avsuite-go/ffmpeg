// The data of the encoded pictures in the x265 encoder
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

// Ported to Go from common/framedata.h and common/framedata.cpp in x265 4.2, commit e444744c.

package x265

import "sync"

// frameStatistics has the numbers of a frame for the rate control and for the log.
type frameStatistics struct {
	vectorBits      int
	coefficientBits int
	otherBits       int
	intraCount      int // The number of areas of 8x8 pixels with a prediction from the same picture.
	interCount      int
	skipCount       int
	intraShare      float64
	interShare      float64
	skipShare       float64
}

// ctuStatistics has the numbers of a coding tree unit for the rate control.
type ctuStatistics struct {
	totalBits uint32
	cost      uint32 // The sum of the costs from the lookahead.
	intraCost uint32
	meanCost  [maxCUDepths]uint64 // The mean cost of the coding units for each depth.
	costCount [maxCUDepths]uint32
	quantizer float64
}

// rowStatistics has the numbers of a row of coding tree units for the rate control.
type rowStatistics struct {
	encoded        uint32 // The number of the last coding tree unit that is complete.
	bits           uint32
	satdForBuffer  uint32
	intraForBuffer uint32
	satd           uint32
	intraSatd      uint32
	qp             float64
	qpScale        float64
	sumRateQP      float64
	sumAdaptiveQP  float64
}

// frameData has the data of a picture that later pictures use for their predictions.
type frameData struct {
	params        *Parameters
	slice         *slice
	frame         *frameInfo
	ctus          []cuData
	ctuStats      []ctuStatistics
	rowStats      []rowStatistics
	stats         frameStatistics
	sao           *saoParameters
	encoder       int     // The number of the frame encoder.
	setIndex      int     // The number of the set of references for multiple passes.
	rateQP        float64 // The mean quantizer from the rate control.
	meanQP        float64 // The mean quantizer after the adaptive quantization.
	rateFactor    float64
	hasReferences bool

	refreshStart, refreshEnd int // The columns that the periodic refresh encodes without other pictures.
	sinceRefresh             int

	rows []progress // The rows of coding tree units that are complete, with the margins.
}

// newFrameData returns the data for one picture.
//
// Parameters:
//   - p: The settings.
//   - sps: The parameters of the sequence.
func newFrameData(p *Parameters, sps *sequenceParameterSet) *frameData {
	d := &frameData{
		params: p, slice: newSlice(p), ctus: newCUData(sps.cusInFrame, 0, p), setIndex: -1,
		ctuStats: make([]ctuStatistics, sps.cusInFrame), rowStats: make([]rowStatistics, sps.cusInHeight),
		rows: make([]progress, sps.cusInHeight),
	}
	return d
}

// reset prepares the data for a new picture.
func (d *frameData) reset() {
	clear(d.ctuStats)
	clear(d.rowStats)
	for i := range d.rows {
		d.rows[i].set(0)
	}
}

// progress is a number that one goroutine changes and that other goroutines can wait for.
type progress struct {
	mutex   sync.Mutex
	waiting *sync.Cond
	value   int
}

// set changes the number and starts the goroutines that wait.
//
// Parameters:
//   - v: The number.
func (p *progress) set(v int) {
	p.mutex.Lock()
	p.value = v
	if p.waiting != nil {
		p.waiting.Broadcast()
	}
	p.mutex.Unlock()
}

// add increases the number.
//
// Parameters:
//   - v: The increase.
func (p *progress) add(v int) {
	p.mutex.Lock()
	p.value += v
	if p.waiting != nil {
		p.waiting.Broadcast()
	}
	p.mutex.Unlock()
}

// get returns the number.
func (p *progress) get() int {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return p.value
}

// wait blocks until the number is not less than a value, and returns the number.
//
// Parameters:
//   - v: The value.
func (p *progress) wait(v int) int {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if p.waiting == nil {
		p.waiting = sync.NewCond(&p.mutex)
	}
	for p.value < v {
		p.waiting.Wait()
	}
	return p.value
}

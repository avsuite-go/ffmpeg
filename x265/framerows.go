// The encoder for the rows of a frame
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

// Ported to Go from frameencoder.cpp in x265 4.2, commit e444744c.

package x265

import "sync"

// codedRow has the state of a row of coding tree units.
type codedRow struct {
	ready     sync.Cond // A goroutine waits here until it can encode the next coding tree unit of the row.
	completed int       // The number of coding tree units that are complete.
	busy      bool      // A goroutine encodes a coding tree unit of the row.
	again     bool      // The rate control asked for a new start of the row the last time.
	coder     entropyCoder
	saved     entropyCoder // The contexts after the second coding tree unit, for the row below.
	stats     frameStatistics
	noise     *noiseReduction // The sums for the reduction of noise, or nil.
	emergency *noiseReduction // The offsets for a quantizer that is too large for the stream, or nil.
}

// rowTask is the position of a row for the functions that encode it.
type rowTask struct {
	row         int
	slice       *sliceRows
	first, last bool // The row is the first or the last row of the slice.
	meanQP      float64
}

// encodeRows encodes and filters all rows of the frame.
func (e *frameEncoder[P]) encodeRows() {
	e.slicesSummed, e.summedBits = 0, 0
	sao := e.frame.data.slice.sao
	for i := range e.slices {
		e.slices[i].restarted, e.slices[i].stoppedAfter = -1, -1
	}
	for i := range e.streams {
		e.streams[i].reset()
	}
	for i := range e.rows {
		r := &e.rows[i]
		r.completed, r.again, r.stats = 0, false, frameStatistics{}
		r.coder.load(&e.initial)
		r.coder.out = nil
		if !sao && i < len(e.streams) {
			r.coder.out = &e.streams[i]
		}
	}
	if !e.params.Wavefront {
		for row := range e.rows {
			e.waitReferences(row, &e.slices[0])
			e.encodeRow(row, &e.slices[0])
			if row > 0 {
				e.filter.filterRow(row - 1)
			}
		}
		e.filter.filterRow(len(e.rows) - 1)
		return
	}
	var work sync.WaitGroup
	work.Go(e.filterRows)
	for at := 0; at < len(e.rows); at++ {
		for i := range e.slices {
			part := &e.slices[i]
			if row := part.first + at; row < part.end {
				e.waitReferences(row, part)
				work.Go(func() { e.encodeRow(row, part) })
			}
		}
	}
	work.Wait()
}

// filterRows filters the rows in sequence. The filter of a row starts when the row below it is complete.
func (e *frameEncoder[P]) filterRows() {
	for i := range e.slices {
		part := &e.slices[i]
		for row := part.first; row < part.end; row++ {
			below := min(row+1, part.end-1)
			e.mutex.Lock()
			for e.rows[below].completed < e.columns {
				e.rowComplete.Wait()
			}
			e.mutex.Unlock()
			e.filter.filterRow(row)
		}
	}
}

// waitReferences waits until the references have the rows that a row can use. It also applies the weights to them.
//
// Parameters:
//   - row: The number of the row.
//   - part: The slice with the row.
func (e *frameEncoder[P]) waitReferences(row int, part *sliceRows) {
	f, p := e.frame, e.params
	lowest := min(part.end-1, row+e.delay)
	// Without parallel rows, the last parameter is the number of rows, not the number of the last row.
	limit := part.end - toInt(p.Wavefront)
	for list, count := range f.data.slice.count {
		for i, r := range f.references[list][:count] {
			r.data.rows[lowest].wait(1)
			if ref := &e.references[list][i]; ref.weighted {
				ref.applyWeight(lowest, len(e.rows), limit, part.index, p)
			}
		}
	}
}

// waitTurn waits until the next coding tree unit of a row can start. It returns false if the row is complete.
//
// Parameters:
//   - t: The row.
func (e *frameEncoder[P]) waitTurn(t *rowTask) bool {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	r := &e.rows[t.row]
	for r.completed < e.columns {
		stopped := t.slice.stoppedAfter >= 0 && t.row > t.slice.stoppedAfter
		// The predictions use the pixels of the unit above at the right side.
		if !stopped && (t.first || e.rows[t.row-1].completed >= min(r.completed+2, e.columns)) {
			r.busy = true
			return true
		}
		r.ready.Wait()
	}
	return false
}

// endTurn tells the other goroutines that a coding tree unit is complete.
//
// Parameters:
//   - t: The row.
//   - again: True if the encoder must start the row again. The function then also starts the rows below it again.
func (e *frameEncoder[P]) endTurn(t *rowTask, again bool) {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	r := &e.rows[t.row]
	if again {
		e.restartRows(t)
	} else {
		r.completed++
	}
	r.busy = false
	if stop := t.slice.stoppedAfter; stop >= 0 && !again {
		e.rows[stop].ready.Signal()
	}
	if !t.last {
		e.rows[t.row+1].ready.Signal()
	}
	if r.completed == e.columns {
		e.rowComplete.Signal()
	}
}

// restartRows stops the rows of a slice after a row, and removes the results of all these rows. The caller must hold the
// mutex.
//
// Parameters:
//   - t: The first of the rows.
func (e *frameEncoder[P]) restartRows(t *rowTask) {
	t.slice.restarted = t.row
	end := t.row + 1
	if e.params.Wavefront {
		end = t.slice.end
		t.slice.stoppedAfter = t.row
		for row := t.row + 1; row < end; row++ {
			for e.rows[row].busy {
				e.rows[t.row].ready.Wait()
			}
		}
		t.slice.stoppedAfter = -1
	}
	for row := t.row; row < end; row++ {
		r, stats := &e.rows[row], &e.frame.data.rowStats[row]
		r.completed, r.stats = 0, frameStatistics{}
		if e.params.Wavefront {
			e.streams[row].reset()
		}
		stats.encoded, stats.bits, stats.satd, stats.intraSatd, stats.sumRateQP, stats.sumAdaptiveQP = 0, 0, 0, 0, 0, 0
	}
}

// encodeRow encodes one row of coding tree units.
//
// Parameters:
//   - row: The number of the row.
//   - part: The slice with the row.
func (e *frameEncoder[P]) encodeRow(row int, part *sliceRows) {
	p, r := e.params, &e.rows[row]
	t := &rowTask{row: row, slice: part, first: row == part.first, last: row == part.end-1}
	coder := &r.coder
	if !p.Wavefront {
		coder = &e.rows[0].coder
	}
	if p.OptimizeDeltaQP {
		t.meanQP = e.rowQP(row)
	}
	// This is the state at the start of the row, if the rows are not in parallel.
	var startCoder entropyCoder
	var startStream bitstream
	for e.waitTurn(t) {
		if !p.Wavefront && p.hasBuffer() && r.completed == 0 {
			startCoder.load(coder)
			startStream = e.streams[0]
		}
		again := e.encodeCTU(t, r.completed, coder)
		if again && !p.Wavefront {
			coder.load(&startCoder)
			e.streams[0] = startStream
		}
		e.endTurn(t, again)
	}
	e.finishRow(t)
	if !e.frame.data.slice.sao && (p.Wavefront || t.last) {
		coder.finishSlice()
	}
}

// encodeCTU encodes one coding tree unit. It returns true if the rate control asks the encoder to start the row again.
//
// Parameters:
//   - t: The row.
//   - column: The position of the unit in the row.
//   - coder: The entropy coder of the row.
func (e *frameEncoder[P]) encodeCTU(t *rowTask, column int, coder *entropyCoder) bool {
	p, f, d, r := e.params, e.frame, e.frame.data, &e.rows[t.row]
	s, address := d.slice, t.row*e.columns+column
	ctu, list := &d.ctus[address], e.geometries[address]
	ctu.initCTU(d, address, s.qp, t.first, t.last, t.last && column == e.columns-1)
	ctu.meanQP = t.meanQP
	if p.hasBuffer() {
		e.startBufferStatistics(t, ctu, column)
	} else {
		d.ctuStats[address].quantizer = d.rateQP
	}
	if p.Wavefront && column == 0 && !t.first {
		coder.load(&e.initial)
		coder.loadContexts(&e.rows[t.row-1].saved)
	}
	ctu.bufferLimited = p.DynamicRD != 0 && int32(e.entry.rateQP-e.entry.unlimitedQP) > 0

	a := <-e.analyzers
	size := p.MaxCUSize * 4
	a.lowestY, a.highestY = int32(-(t.row-t.slice.first)*size+3*4), int32((t.slice.end-1-t.row)*size-4*4)
	if a.highestY < a.lowestY {
		a.lowestY, a.highestY = 0, 0
	}
	a.references, a.quant.current = &e.references, r.noise
	if r.emergency != nil {
		a.quant.current = r.emergency
	}
	best := a.analyzeCTU(ctu, f, list, coder)
	costs := best.modeCosts
	e.analyzers <- a

	coder.encodeCTU(ctu, list)
	if p.Wavefront && column == 1 {
		r.saved.loadContexts(coder)
	}
	if s.sao && p.SAONonDeblocked {
		e.filter.sao.countEarly(ctu)
	}
	e.addStatistics(t.row, ctu, &costs)
	return p.hasBuffer() && e.checkBuffer(t, column, address)
}

// rowQP returns the mean quantizer of a row, or of the picture if the rows are not in parallel.
//
// Parameters:
//   - row: The number of the row.
func (e *frameEncoder[P]) rowQP(row int) float64 {
	p, f := e.params, e.frame
	qp, offsets := float64(f.data.slice.qp), f.low.aqOffsets
	if f.low.kind != typeB && p.Rate.CUTree {
		offsets = f.low.treeOffsets
	}
	if offsets == nil {
		return qp
	}
	top, bottom := 0, p.Height
	if p.Wavefront {
		top, bottom = row*p.MaxCUSize, min((row+1)*p.MaxCUSize, p.Height)
	}
	group, unit := p.Rate.QuantGroupSize, 16
	if group == 8 {
		unit = 8
	}
	stride := (p.Width + unit - 1) / unit
	mean, groups := 0.0, 0
	for y := top; y < bottom; y += group {
		for x := 0; x < p.Width; x += group {
			sum, count := 0.0, 0
			for unitY := y; unitY < min(y+group, p.Height); unitY += unit {
				for unitX := x; unitX < min(x+group, p.Width); unitX += unit {
					sum += offsets[unitY/unit*stride+unitX/unit]
					count++
				}
			}
			mean += sum / float64(count)
			groups++
		}
	}
	return qp + mean/float64(groups)
}

// addStatistics adds the numbers of a coding tree unit to the numbers of its row.
//
// Parameters:
//   - row: The number of the row.
//   - c: The coding tree unit.
//   - costs: The costs of the coding tree unit.
func (e *frameEncoder[P]) addStatistics(row int, c *cuData, costs *modeCosts) {
	p, d, stats := e.params, e.frame.data, &e.rows[row].stats
	sum, step := 0, 0
	for part := 0; part < c.count; part += step {
		depth := int(c.depth[part])
		step = c.count >> (depth * 2)
		sum += int(c.qp[part]) * step
		if !p.Rate.StatWrite || c.predMode[part] == modeNone {
			continue
		}
		// The unit for these numbers is an area of 8x8 pixels.
		area := 1 << (2 * (p.cuDepth - depth))
		switch {
		case c.isSkipped(part):
			stats.skipCount += area
		case c.isIntra(part):
			stats.intraCount += area
		default:
			stats.interCount += area
		}
	}
	if p.Rate.StatWrite {
		stats.vectorBits += int(costs.vectorBits)
		stats.coefficientBits += int(costs.coefficientBits)
		stats.otherBits += int(costs.bits) - int(costs.vectorBits+costs.coefficientBits)
	}
	d.rowStats[row].sumAdaptiveQP += float64(sum)
	d.ctuStats[c.address].totalBits = costs.bits
}

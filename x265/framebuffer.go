// The data of the rows for the rate buffer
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

// add adds the numbers of a coding tree unit.
//
// Parameters:
//   - c: The numbers of the coding tree unit.
//   - address: The number of the coding tree unit in the picture.
func (r *rowStatistics) add(c *ctuStatistics, address int) {
	r.satd += c.cost
	r.intraSatd += c.intraCost
	r.bits += c.totalBits
	r.sumRateQP += c.quantizer
	r.encoded = uint32(address)
}

// setQP sets the quantizer.
//
// Parameters:
//   - qp: The quantizer.
func (r *rowStatistics) setQP(qp float64) { r.qp, r.qpScale = qp, qpToScale(qp) }

// startBufferStatistics sets the quantizer of a coding tree unit, and its costs from the lookahead.
//
// Parameters:
//   - t: The row.
//   - c: The coding tree unit.
//   - column: The position of the unit in the row.
func (e *frameEncoder[P]) startBufferStatistics(t *rowTask, c *cuData, column int) {
	p, d, low := e.params, e.frame.data, &e.frame.low
	e.rate.mutex.Lock()
	defer e.rate.mutex.Unlock()
	restarted := t.slice.restarted == t.row
	if t.first && !restarted {
		d.rowStats[t.row].setQP(d.rateQP)
	}
	stats := &d.ctuStats[c.address]
	switch {
	case t.first || restarted:
		stats.quantizer = d.rowStats[t.row].qp
	case !p.Wavefront:
		stats.quantizer = d.rowStats[t.row-1].qp
	case t.row-t.slice.first >= column:
		stats.quantizer = d.ctuStats[c.address-e.columns+1].quantizer
	default:
		stats.quantizer = d.rowStats[t.row].qp
	}
	stats.cost, stats.intraCost = 0, 0
	blocks, columns := p.MaxCUSize/16, (p.Width+15)/16
	firstX, firstY := column*blocks, t.row*blocks
	for y := firstY; y < min(firstY+blocks, t.slice.endBlock); y++ {
		for x := firstX; x < min(firstX+blocks, columns); x++ {
			stats.cost += uint32(low.rateCosts[y*columns+x] & lowResCostMask)
			stats.intraCost += uint32(low.intraCosts[y*columns+x])
		}
	}
}

// checkBuffer adds the numbers of a coding tree unit to the numbers of its row. At one position of each row, it also
// calculates a new quantizer. It returns true if the encoder must start the row again.
//
// Parameters:
//   - t: The row.
//   - column: The position of the unit in the row.
//   - address: The number of the unit in the picture.
func (e *frameEncoder[P]) checkBuffer(t *rowTask, column, address int) bool {
	p, d := e.params, e.frame.data
	e.rate.mutex.Lock()
	defer e.rate.mutex.Unlock()
	row, unit := &d.rowStats[t.row], &d.ctuStats[address]
	// The sums for a constant result do not depend on the speed of the goroutines. addDiagonal calculates them.
	diagonal := p.Wavefront && p.Rate.ConstVBV
	if !diagonal || address == t.slice.first*e.columns {
		row.add(unit, address)
	}
	if p.Wavefront {
		if t.first || t.row-t.slice.first != column {
			return false
		}
		if diagonal {
			e.addDiagonal(t, column)
		}
	} else if column != e.columns-1 {
		return false
	}
	qp, again := e.rate.checkRow(d, &e.entry, t.row, t.last, unit.quantizer)
	e.rows[t.row].again = again
	qp = clip3(float64(p.Rate.QPMin), float64(p.Rate.QPMax), qp)
	row.setQP(qp)
	if again {
		p.log(LogDebug, "POC %d row %d - encode restart required for VBV, to %.2f from %.2f",
			e.frame.order, t.row, qp, unit.quantizer)
	}
	return again
}

// addDiagonal adds the units that are on or before a diagonal line, and that are not in the sums of the rows.
//
// Parameters:
//   - t: The last row of the line.
//   - column: The last position in this row.
func (e *frameEncoder[P]) addDiagonal(t *rowTask, column int) {
	d := e.frame.data
	first, last := t.row*e.columns, t.row*e.columns+column
	for row := t.row; row >= t.slice.first; row-- {
		for i := first; i <= min(last, (row+1)*e.columns-1); i++ {
			d.rowStats[row].add(&d.ctuStats[i], i)
		}
		if e.rows[t.row].again {
			return // The sums of the rows above are complete since the first time.
		}
		first = last - e.columns
		last = first + 1
	}
}

// finishRow completes the statistics of a row. It also gives the first results of the frame to the rate control, for the
// next frames.
//
// Parameters:
//   - t: The row.
func (e *frameEncoder[P]) finishRow(t *rowTask) {
	p, d := e.params, e.frame.data
	diagonal := p.Wavefront && p.Rate.ConstVBV
	if diagonal && t.last {
		e.rate.mutex.Lock()
		for row := t.slice.first; row < t.slice.end; row++ {
			for i := int(d.rowStats[row].encoded) + 1; i < (row+1)*e.columns; i++ {
				d.rowStats[row].add(&d.ctuStats[i], i)
			}
		}
		e.rate.mutex.Unlock()
	}
	if !e.rate.needsUpdate() {
		return
	}
	count := t.slice.end - t.slice.first - 1
	switch {
	case e.entry.encodeOrder == 0:
	case e.entry.encodeOrder <= 2*(p.FrameRateNum/p.FrameRateDen):
		count = min((count+2)/2, count)
	default:
		count = min(e.delay/p.Slices, count)
	}
	if t.row-t.slice.first != count {
		return
	}
	sum := uint32(0)
	first, end := t.slice.first, t.slice.first+count
	if p.hasBuffer() && !diagonal {
		e.rate.mutex.Lock()
		for i := first; i < end; i++ {
			sum += d.rowStats[i].bits
		}
		e.rate.mutex.Unlock()
	} else {
		for i := first * e.columns; i < end*e.columns; i++ {
			sum += d.ctuStats[i].totalBits
		}
	}
	e.mutex.Lock()
	e.slicesSummed++
	e.summedBits += int64(sum)
	complete := e.slicesSummed == p.Slices
	e.mutex.Unlock()
	if complete {
		e.rate.update(&e.entry, e.summedBits)
	}
}

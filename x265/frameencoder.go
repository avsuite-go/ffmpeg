// The encoder for one frame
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

import (
	"math"
	"sync"
)

// encoderTools has the data that all frame encoders use.
type encoderTools[P sample] struct {
	params     *Parameters
	headers    *streamHeaders
	rate       *rateControl
	geometries []*geometryList   // The positions of the coding units in each coding tree unit.
	analyzers  chan *analyzer[P] // The analyzers that no goroutine uses. Their number is the limit of the parallel work.
	emergency  *[emergencySteps]noiseOffsets
}

// sliceRows is a range of rows of coding tree units that one slice has.
type sliceRows struct {
	index        int
	first, end   int
	endBlock     int // The row after the last row of blocks of 16x16 pixels in the slice.
	restarted    int // The last row that the encoder coded again because of the rate buffer, or -1.
	stoppedAfter int // The rows after this row must wait, if it is not -1.
}

// frameEncoder encodes one frame at a time. Some frame encoders can operate in parallel.
type frameEncoder[P sample] struct {
	*encoderTools[P]
	frame      *frame[P]
	entry      rateEntry
	out        streamWriter
	filter     *frameFilter[P]
	weights    weightFinder[P]
	references [2][maxReferences + 1]reference[P]
	initial    entropyCoder // The state of the entropy coder at the start of a slice.
	slices     []sliceRows
	rows       []codedRow
	streams    []bitstream // The data of each row. Without the parallel rows, the first element has all data.
	noise      *noiseReduction
	columns    int
	delay      int // The number of rows of the references below the current row that must be complete.

	// The mutex protects the fields below and the state of the rows.
	mutex        sync.Mutex
	rowComplete  sync.Cond
	slicesSummed int   // The number of slices with a sum of bits for the rate control.
	summedBits   int64 // The sum of these bits.

	previousPeriod int   // The number of the last frame before this frame with a message about the buffer.
	bits           int64 // The number of bits of the frame.
	done           chan struct{}
}

// newFrameEncoder returns a frame encoder with its buffers.
//
// Parameters:
//   - tools: The data that all frame encoders use.
func newFrameEncoder[P sample](tools *encoderTools[P]) *frameEncoder[P] {
	p, sps := tools.params, &tools.headers.seq
	e := &frameEncoder[P]{
		encoderTools: tools, filter: newFrameFilter[P](p, tools.geometries), weights: weightFinder[P]{params: p},
		columns: sps.cusInWidth, rows: make([]codedRow, sps.cusInHeight), done: make(chan struct{}),
		streams: make([]bitstream, 1),
	}
	e.out.list.annexB, e.out.single = p.AnnexB, p.SingleSEI
	e.rowComplete.L = &e.mutex
	if p.Wavefront {
		e.streams = make([]bitstream, sps.cusInHeight)
	}
	for i := range e.rows {
		e.rows[i].ready.L = &e.mutex
	}
	if p.NoiseIntra != 0 || p.NoiseInter != 0 {
		e.noise = &noiseReduction{offsets: new(noiseOffsets)}
		for i := range e.rows {
			e.rows[i].noise = &noiseReduction{}
		}
	}
	rows := divideRows(sps.cusInHeight, p.Slices)
	blocks := divideRows((p.Height+15)/16, p.Slices)
	for i := range p.Slices {
		e.slices = append(e.slices, sliceRows{index: i, first: rows[i], end: rows[i+1], endBlock: blocks[i+1]})
	}
	reach := p.SearchRange + toInt(p.Search <= searchHexagon) + 4 + 2 + (halfIterations(p.Subpel)+1)/2
	e.delay = 1 + (reach+p.MaxCUSize-1)/p.MaxCUSize
	return e
}

// divideRows divides rows between slices. It returns the first row of each slice, and the number of rows.
//
// Parameters:
//   - rows: The number of rows.
//   - slices: The number of slices.
func divideRows(rows, slices int) []int {
	first := make([]int, slices+1)
	// The sizes have 8 bits for the fraction.
	size := rows << 8 / slices
	for i, slice, limit := 0, 0, size; i < rows && slice < slices-1; i++ {
		if i >= limit>>8 {
			limit += size
			slice++
			first[slice] = i
		}
	}
	first[slices] = rows
	return first
}

// start encodes a frame in a goroutine.
//
// Parameters:
//   - f: The frame.
func (e *frameEncoder[P]) start(f *frame[P]) {
	e.frame = f
	go func() {
		e.encode()
		e.done <- struct{}{}
	}()
}

// wait waits for the end of a frame and returns the frame. It returns nil if there is no frame.
func (e *frameEncoder[P]) wait() *frame[P] {
	f := e.frame
	if f != nil {
		<-e.done
		e.frame = nil
	}
	return f
}

// encode encodes the frame.
func (e *frameEncoder[P]) encode() {
	p, f := e.params, e.frame
	s := f.data.slice
	f.data.stats = frameStatistics{}
	if p.Rate.AQMode != aqEdge && p.RecursionSkip == recursionSkipEdge {
		source, edges := &f.source.planes[0], &f.edges
		markEdges(edges.pix[edges.origin:], nil, edges.stride, source.pix[source.origin:], source.stride,
			source.width, source.height, edgeThreshold(p.BitDepth), 1)
	}
	e.writeStart()
	if p.Rate.StatRead && p.MultiPassReferenceSet {
		s.setIndex = e.rate.saved[f.encodeOrder].setIndex
	}
	e.prepareReferences()
	e.selectQP()
	e.initial.resetContexts(s)
	e.filter.start(f, &e.initial)
	e.writeMessages()
	e.rate.skipUpdate(&e.entry)
	e.encodeRows()
	if p.Rate.StatWrite {
		e.sumStatistics()
	}
	if s.sao {
		e.writeRows()
	}
	e.writeSlices()
	if p.PictureHash != 0 {
		e.writeHash()
	}
	e.finishBits()
	if n := len(f.dolbyVision); n != 0 {
		e.out.list.add(nalUnspecified, f.dolbyVision, 1)
	}
	for list := range f.references {
		for _, r := range f.references[list][:s.count[list]] {
			r.users.Add(-1)
		}
	}
	if e.noise != nil && (e.entry.qp < qpMaxSpec || p.Rate.VBVBufferSize == 0) {
		for i := range e.rows {
			e.noise.add(e.rows[i].noise)
		}
		e.noise.update(p.NoiseIntra, p.NoiseInter)
	}
}

// writeStart writes the units before the messages of the frame.
func (e *frameEncoder[P]) writeStart() {
	p, f, s, w := e.params, e.frame, e.frame.data.slice, &e.out
	if p.EndOfSequence && f.low.kind == typeIDR && f.order != 0 {
		w.list.add(nalEOS, nil, 1)
	}
	if p.AccessUnitDelimiters && (f.order != 0 || p.RepeatHeaders) {
		w.unit(nalAUD, func(b *bitstream) { b.writeAUD(s.kind) })
		if w.single {
			w.bits.reset()
		}
	}
	if !f.low.keyframe || !p.RepeatHeaders {
		return
	}
	if p.OptimizeReferences {
		e.headers.selectReferenceCounts()
	}
	if p.Rate.StatRead && p.MultiPassReferenceSet {
		e.headers.selectReferenceSets()
	}
	e.headers.write(w)
}

// prepareReferences calculates the weights and prepares the references for the search.
func (e *frameEncoder[P]) prepareReferences() {
	f, s := e.frame, e.frame.data.slice
	if s.hasWeights() {
		e.weights.find(f)
	} else {
		s.disableWeights()
	}
	for list := range s.count {
		for i, r := range f.references[list][:s.count[list]] {
			var weights *[3]weight
			if s.hasWeights() && s.weights[list][i][0].present {
				weights = &s.weights[list][i]
			}
			e.references[list][i].start(r.recon, weights, e.params)
		}
	}
}

// selectQP gets the quantizer of the frame from the rate control. It can wait for earlier frames.
func (e *frameEncoder[P]) selectQP() {
	p, s := e.params, e.frame.data.slice
	qp := e.rate.start(&e.frame.frameInfo, &e.entry)
	e.entry.qp = qp
	if e.noise != nil {
		emergency := qp > qpMaxSpec && p.Rate.VBVBufferSize != 0
		for i := range e.rows {
			r := &e.rows[i]
			r.emergency = nil
			r.noise.offsets = e.noise.offsets
			if emergency {
				r.emergency = &noiseReduction{offsets: &e.emergency[qp-qpMaxSpec-1]}
			}
		}
	}
	s.qp = clip3(-6*(p.BitDepth-8), qpMaxSpec, qp)
	if p.HDR10Optimize {
		change := clip3(-12, 0, int(math.Floor(float64(-.46*float64(qp))+9.26+0.5)))
		for i, offset := range s.pps.chromaOffset {
			s.chromaOffset[i] = change
			if offset+change < -12 {
				s.chromaOffset[i] = -12 - offset
			}
		}
	}
	if p.OptimizeQP && p.RepeatHeaders {
		e.headers.countQP(s.qp)
	}
}

// writeMessages writes the messages before the picture.
func (e *frameEncoder[P]) writeMessages() {
	p, f, s, w := e.params, e.frame, e.frame.data.slice, &e.out
	recovery := f.low.kind == typeIDR && p.IDRRecovery
	if f.low.keyframe {
		if p.HRD {
			period := e.rate.startPeriod(s.sps, p.HRDConcatenate && f.order == 0)
			w.prefix(1, messageBufferingPeriod, func(b *bitstream) { b.writeBufferingPeriod(&period, &s.sps.display.buffer) })
		}
		if recovery {
			w.prefix(1, messageRecoveryPoint, (*bitstream).writeRecoveryPoint)
		}
	}
	if p.HRD || p.Interlace != 0 {
		e.setTiming()
		w.prefix(1, messagePictureTiming, func(b *bitstream) { b.writePictureTiming(&e.entry.timing, &s.sps.display) })
	}
	if p.TransferPreferred > -1 && s.isIRAP() {
		w.prefix(1, messageTransferPreferred, func(b *bitstream) { b.write(uint32(p.TransferPreferred), 8) })
	}
	for _, m := range f.messages {
		switch m.Type {
		case messageUnregistered:
			w.prefix(1, m.Type, func(b *bitstream) {
				b.addBytes(messageID[:])
				b.addBytes(m.Data)
			})
		case messageRegistered:
			w.prefix(1, m.Type, func(b *bitstream) { b.addBytes(m.Data) })
		default:
			p.log(LogError, "Unrecognized SEI type")
		}
	}
	if w.single && (f.low.keyframe && p.RepeatHeaders || p.HRD || p.Interlace != 0 || recovery || len(f.messages) != 0) {
		w.bits.align()
		w.list.add(nalPrefixSEI, w.bits.bytes, 1)
	}
}

// setTiming calculates the values for the message about the time of the picture.
func (e *frameEncoder[P]) setTiming() {
	p, f, s, t := e.params, e.frame, e.frame.data.slice, &e.entry.timing
	if s.sps.display.fieldInfoPresent {
		t.structure, t.progressive = p.PictureStructure, p.Interlace == 0
		if p.Interlace != 0 {
			// The values are 1 and 2 for one field, and 3 and 4 for a pair of fields.
			second := s.order&1 != 0
			if p.Field {
				second = s.fieldNumber != 1
			}
			if p.Interlace == 2 {
				second = !second
			}
			t.structure = 1 + 2*toInt(p.Field) + toInt(second)
		}
	}
	if p.HRD {
		t.removalDelay = min(max(1, f.encodeOrder-e.previousPeriod), 1<<s.sps.display.buffer.removalLength)
		t.outputDelay = s.sps.reorder[f.temporal] + s.order - f.encodeOrder
	}
}

// sumStatistics adds the numbers of all rows for the file with the statistics.
func (e *frameEncoder[P]) sumStatistics() {
	to := &e.frame.data.stats
	for i := range e.rows {
		from := &e.rows[i].stats
		to.vectorBits += from.vectorBits
		to.coefficientBits += from.coefficientBits
		to.otherBits += from.otherBits
		to.intraCount += from.intraCount
		to.interCount += from.interCount
		to.skipCount += from.skipCount
	}
	total := float64(to.intraCount + to.interCount + to.skipCount)
	to.intraShare, to.interShare = float64(to.intraCount)/total, float64(to.interCount)/total
	to.skipShare = float64(to.skipCount) / total
}

// writeRows writes the data of the coding tree units. This occurs after the filter for the offsets, because the data of
// a unit starts with its offsets.
func (e *frameEncoder[P]) writeRows() {
	var coder entropyCoder
	d := e.frame.data
	for i := range d.ctus {
		c := &d.ctus[i]
		row, column := i/e.columns, i%e.columns
		coder.out = &e.streams[row%len(e.streams)]
		if column == 0 {
			if c.firstRow {
				coder.load(&e.initial)
			} else if e.params.Wavefront {
				coder.load(&e.initial)
				coder.loadContexts(&e.rows[row-1].saved)
			}
		}
		d.sao.codeUnit(&coder, c)
		coder.encodeCTU(c, e.geometries[i])
		if !e.params.Wavefront {
			continue
		}
		if column == 1 {
			e.rows[row].saved.loadContexts(&coder)
		}
		if column == e.columns-1 {
			coder.finishSlice()
		}
	}
	if !e.params.Wavefront {
		coder.finishSlice()
	}
}

// writeSlices writes the units with the data of the picture.
func (e *frameEncoder[P]) writeSlices() {
	p, d, s, w := e.params, e.frame.data, e.frame.data.slice, &e.out
	layer := 1 + toInt(s.nalType == nalTSAN)
	if p.TemporalLayers != 0 {
		layer = e.frame.temporal + 1
	}
	addressBits := bitLength(uint32(len(d.ctus)-1)) + 1
	for i := range e.slices {
		part := &e.slices[i]
		if p.OptimizeReferences {
			e.headers.countReferences(s)
		}
		w.bits.reset()
		w.bits.writeSliceHeader(s, d.sao, part.first*e.columns, addressBits)
		streams := e.streams
		if p.Wavefront {
			streams = streams[part.first:part.end]
		}
		sizes, largest := w.list.addRows(streams)
		if p.Wavefront {
			w.bits.writeEntryPoints(sizes, largest)
		}
		w.bits.align()
		w.list.add(s.nalType, w.bits.bytes, layer)
	}
}

// writeHash writes the message with the check values of the decoded picture.
func (e *frameEncoder[P]) writeHash() {
	single := e.out.single
	e.out.single = false
	e.out.message(nalSuffixSEI, 1, messagePictureHash, func(b *bitstream) {
		b.write(uint32(e.params.PictureHash-1), 8)
		for plane := range e.frame.recon.planeCount() {
			b.addBytes(e.filter.hash.digest(plane))
		}
	})
	e.out.single = single
}

// finishBits gives the number of bits to the rate control. It adds more bits if the rate control asks for them.
func (e *frameEncoder[P]) finishBits() {
	list, size := &e.out.list, 0
	for i := range list.units {
		u := &list.units[i]
		if u.kind != nalPrefixSEI && u.kind != nalSuffixSEI {
			// The start code is not a part of the size.
			size += u.size() - 3 - toInt(i == 0 || u.kind == nalSPS || u.kind == nalPPS)
		}
	}
	filler := e.rate.end(&e.frame.frameInfo, &e.entry, int64(size)*8)
	if filler > 0 {
		const overhead = 6
		count := max((filler-overhead*8)>>3, 0)
		e.out.unit(nalFiller, func(b *bitstream) {
			for range count {
				b.write(0xff, 8)
			}
		})
		size += list.units[len(list.units)-1].size() - 3
	}
	e.bits = int64(size) * 8
}

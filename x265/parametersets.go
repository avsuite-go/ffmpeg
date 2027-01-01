// The parameter sets of the stream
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

// Ported to Go from encoder.cpp in x265 4.2, commit e444744c.

package x265

import (
	"fmt"
	"math/bits"
	"slices"
	"sync"
)

const maxCodedQP = 70 // The number of quantizers that the cost table for the parameter set has.

// streamHeaders has the parameter sets. The frame encoders can change some values between the groups of pictures.
type streamHeaders struct {
	params *Parameters
	lists  *scalingList
	rate   *rateControl
	video  videoParameterSet
	seq    sequenceParameterSet
	pic    pictureParameterSet

	// The mutex protects the fields below, and the fields of the sets that change.
	mutex        sync.Mutex
	baseQP       int                   // The start value of the quantizer, less 26.
	qpCosts      [maxCodedQP]int64     // The number of bits for the slices of a group, for each start value.
	qpFrames     int                   // The number of frames in these costs.
	refCounts    [2][maxReferences]int // How frequently each number of references occurs in a group.
	framesInSets int                   // The number of frames with a set in the parameters of the sequence.
	groupStart   int                   // The number of the first frame after the group that has sets of references.
}

// newStreamHeaders returns the parameter sets for the settings.
//
// Parameters:
//   - p: The settings.
//   - video: The set for the full stream, with the level.
func newStreamHeaders(p *Parameters, video *videoParameterSet) *streamHeaders {
	h := &streamHeaders{params: p, video: *video}
	h.startSequence()
	h.startPicture()
	return h
}

// startSequence sets the values for a sequence of pictures.
func (h *streamHeaders) startSequence() {
	p, v, s := h.params, &h.video, &h.seq
	for i := range v.layers {
		v.maxLatencyIncrease[i] = p.BFrames
	}
	columns, rows := (p.Width+p.MaxCUSize-1)/p.MaxCUSize, (p.Height+p.MaxCUSize-1)/p.MaxCUSize
	*s = sequenceParameterSet{
		chromaFormat: p.ColorSpace, width: p.Width, height: p.Height, conformance: p.conformance,
		cusInWidth: columns, cusInHeight: rows, cusInFrame: columns * rows, partitions: p.partitions,
		log2MinCUSize: p.log2CUSize - p.cuDepth, log2DiffCUSize: p.cuDepth, log2MaxOrder: p.Log2MaxOrder,
		log2MaxTUSize: min(p.log2CUSize, ceilLog2(p.MaxTUSize)), log2MinTUSize: 2,
		interDepth: p.InterDepth, intraDepth: p.IntraDepth, maxAMPDepth: toInt(p.Asymmetric) * p.cuDepth,
		layers: v.layers, maxBuffering: v.maxBuffering, maxLatencyIncrease: v.maxLatencyIncrease, reorder: v.reorder,
		sao: p.SAO, asymmetric: p.Asymmetric, strongIntra: p.StrongIntraSmoothing,
		temporalPrediction: p.TemporalPrediction, timingInfo: p.TimingInfo, bufferInfoPresent: p.HRDInfo,
	}
	// The stream has only the low bits of the position of a picture. They must be sufficient for all references.
	distance := (p.BFrames + 2) * (toInt(p.BPyramid) + 1) * 2
	for 1<<s.log2MaxOrder <= distance*2 {
		s.log2MaxOrder++
	}
	if s.log2MaxOrder != p.Log2MaxOrder {
		p.log(LogWarning, "Reset log2MaxPocLsb to %d to account for all POC values", s.log2MaxOrder)
	}
	s.display = displayInfo{
		DisplayParameters: p.Display, aspectRatioPresent: p.Display.AspectRatio != 0,
		fieldInfoPresent: p.Interlace != 0 || p.PictureStructure >= 0, fieldSequence: p.Interlace != 0,
		bufferPresent: p.HRD, unitsInTick: p.FrameRateDen, timeScale: p.FrameRateNum,
	}
}

// startPicture sets the values for the pictures.
func (h *streamHeaders) startPicture() {
	p := h.params
	h.pic = pictureParameterSet{
		deltaQP:      !p.Lossless && (p.Rate.AQMode != aqNone || p.hasBuffer() || p.AQMotion),
		chromaOffset: [2]int{p.CbOffset, p.CrOffset}, sliceChromaOffset: p.HDR10Optimize,
		constrainedIntra: p.ConstrainedIntra, weightedP: p.WeightedP, weightedB: p.WeightedB,
		bypass: p.CULossless || p.Lossless, transformSkip: p.TransformSkip, signHiding: p.SignHiding,
		deblockControl: !p.Deblock || p.DeblockBeta != 0 || p.DeblockTC != 0, deblockOff: !p.Deblock,
		betaOffset: p.DeblockBeta, tcOffset: p.DeblockTC, wavefront: p.Wavefront, defaultReferences: [2]int{1, 1},
	}
	if h.pic.deltaQP {
		h.pic.maxDeltaQPDepth = p.log2CUSize - ceilLog2(p.Rate.QuantGroupSize)
	}
}

// write writes the parameter sets and the messages for the start of a stream.
//
// Parameters:
//   - w: The output.
func (h *streamHeaders) write(w *streamWriter) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	p := h.params
	if p.DolbyProfile != 0 && !p.RepeatHeaders {
		w.list.add(nalAUD, []byte{0x10}, 1)
	}
	w.unit(nalVPS, func(b *bitstream) { b.writeVPS(&h.video) })
	w.unit(nalSPS, func(b *bitstream) { b.writeSPS(&h.seq, h.lists, &h.video.profile, p.BitDepth) })
	w.unit(nalPPS, func(b *bitstream) { b.writePPS(&h.pic, p.Slices <= 1, h.baseQP) })
	if w.single {
		w.bits.reset()
	}
	if p.HDR10 {
		if p.EmitCLL {
			w.prefix(1, messageContentLight, func(b *bitstream) { b.writeContentLight(p) })
		}
		if p.MasteringDisplay != "" {
			var display masteringDisplay
			if display.parse(p.MasteringDisplay) {
				w.prefix(1, messageMasteringDisplay, func(b *bitstream) { b.writeMasteringDisplay(&display) })
			} else {
				p.log(LogWarning, "unable to parse mastering display color volume info")
			}
		}
	}
	if p.Info {
		text := fmt.Sprintf("x265 (build %d) - %s:%s - H.265/HEVC codec - Copyright 2013-2018 (c) Multicoreware, Inc - "+
			"http://x265.org - options: %s", buildNumber, versionText, p.buildInfo(), p.describe())
		w.prefix(1, messageUnregistered, func(b *bitstream) {
			b.addBytes(messageID[:])
			b.addBytes([]byte(text))
		})
	}
	if p.HRD || p.Interlace != 0 {
		// The messages with the times are permitted only after this message.
		w.prefix(1, messageActiveSets, (*bitstream).writeActiveSets)
	}
}

// countQP adds the number of bits that the quantizer of a slice needs with each start value.
//
// Parameters:
//   - qp: The quantizer of the slice.
func (h *streamHeaders) countQP(qp int) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for i := range h.qpCosts {
		delta := qp - (i + 1)
		code := uint32(-delta*2) + 1
		if delta > 0 {
			code = uint32(delta * 2)
		}
		h.qpCosts[i] += int64(bits.Len32(code)*2 - 1)
	}
	h.qpFrames++
}

// selectBaseQP selects the start value of the quantizer for the next group of pictures. It removes the old costs.
func (h *streamHeaders) selectBaseQP() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if h.qpFrames > 0 {
		best := 0
		for i, cost := range h.qpCosts {
			if cost < h.qpCosts[best] {
				best = i
			}
		}
		// A group with only one frame is not sufficient for a decision.
		if h.qpFrames > 1 {
			h.baseQP = best + 1 - 26
		}
		h.qpFrames = 0
	}
	h.qpCosts = [maxCodedQP]int64{}
}

// countReferences counts the numbers of references of a slice.
//
// Parameters:
//   - s: The slice.
func (h *streamHeaders) countReferences(s *slice) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for list, n := range s.count {
		if n > 0 && n < maxReferences {
			h.refCounts[list][n]++
		}
	}
}

// selectReferenceCounts selects the usual numbers of references for the next group of pictures.
func (h *streamHeaders) selectReferenceCounts() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	for list := range h.refCounts {
		best, most := 1, 0
		for n, count := range h.refCounts[list] {
			if count > most {
				best, most = n, count
			}
		}
		h.pic.defaultReferences[list] = best
	}
	h.refCounts = [2][maxReferences]int{}
}

// commonSet is a set of references and the number of times that it occurs.
type commonSet struct {
	set   *referenceSet
	index int // The number of the set in the sequence of their first use.
	count int
}

// selectReferenceSets puts the sets of references that occur most frequently in the next group of pictures into the
// parameters of the sequence. The data comes from the earlier pass.
func (h *streamHeaders) selectReferenceSets() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	saved := h.rate.saved
	first := h.groupStart + 1
	end := len(saved)
	if h.params.RepeatHeaders {
		for end = first; end < len(saved); end++ {
			if saved[end].kind == sliceI && (h.params.KeyframeMin == 0 || end-first+1 >= h.params.KeyframeMin) {
				break
			}
		}
	}
	h.groupStart = end
	first = min(first, len(saved))
	var sets []commonSet
	for i := first; i < end; i++ {
		e := &saved[i]
		e.setIndex = -1
		if e.kind == sliceI {
			continue
		}
		at := 0
		for at < len(sets) && !sets[at].set.equals(&e.set) {
			at++
		}
		if at == len(sets) {
			e.setIndex = len(sets)
			sets = append(sets, commonSet{&e.set, len(sets), 1})
			continue
		}
		e.setIndex = sets[at].index
		sets[at].count++
		for ; at > 0 && sets[at-1].count <= sets[at].count; at-- {
			sets[at-1], sets[at] = sets[at], sets[at-1]
		}
	}
	sets = sets[:min(len(sets), maxReferenceSets)]
	h.seq.referenceSets = h.seq.referenceSets[:0]
	position := map[int]int{}
	for i := range sets {
		h.seq.referenceSets = append(h.seq.referenceSets, *sets[i].set)
		position[sets[i].index] = i
		h.framesInSets += sets[i].count
	}
	for i := first; i < end; i++ {
		e := &saved[i]
		if at, ok := position[e.setIndex]; ok {
			e.setIndex = at
		} else {
			e.setIndex = -1
		}
	}
}

// equals returns true if two sets have the same pictures, relative to the current picture.
//
// Parameters:
//   - o: The other set.
func (r *referenceSet) equals(o *referenceSet) bool {
	return r.pictures == o.pictures && r.negative == o.negative && r.positive == o.positive &&
		slices.Equal(r.delta[:r.pictures], o.delta[:r.pictures]) && slices.Equal(r.used[:r.pictures], o.used[:r.pictures])
}

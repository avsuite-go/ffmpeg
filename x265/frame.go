// The frames in the x265 encoder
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

// Ported to Go from common/frame.h, common/frame.cpp, common/lowres.h and common/lowres.cpp in x265 4.2, commit e444744c.

package x265

import "sync/atomic"

const maxDistance = maxBFrames + 2 // The number of distances between two frames in the lookahead, with the distance 0.

// lowResolution has the data that the lookahead calculates for a frame from a picture of half the size.
type lowResolution struct {
	kind           int // The type that the lookahead selected.
	requested      int // The type that the caller asked for.
	width, height  int // The size of the picture, as a multiple of 8.
	columns, rows  int // The number of blocks of 8x8 pixels.
	stride         int
	origin         int
	leadingB       int // The number of B frames before this frame.
	sceneCut       bool
	keyframe       bool
	lastB          bool // The frame is the last B frame of a group.
	fadeEnd        bool
	costRatio      float64
	costs          [maxDistance][maxDistance]int64 // The cost of the frame for the distances to the two references.
	costsAdaptive  [maxDistance][maxDistance]int64 // The same costs with the adaptive quantizer.
	rowCosts       [maxDistance][maxDistance][]int32
	intraBlocks    [maxDistance]int // The number of blocks with a prediction from the same picture.
	intraCosts     []int32
	intraModes     []uint8
	cost           int64
	rateCosts      []uint16 // The costs of the blocks for the rate control.
	blockCosts     [maxDistance][maxDistance][]uint16
	vectorCosts    [2][maxDistance][]int32
	vectors        [2][maxDistance][]vector
	searched       [2][maxDistance]bool // True if the vectors for a distance are ready.
	plannedType    [maxLookahead + 1]int
	plannedCost    [maxLookahead + 1]int64
	indexB         int
	aqOffsets      []float64 // The change of the quantizer for each block, from the adaptive quantizer.
	treeOffsets    []float64 // The change of the quantizer for each block, also with the data from later frames.
	motionOffsets  []float64
	inverseScales  []int32 // The factor of the quantizer for each block.
	halfScales     []int32 // The factors for groups of 8x8 pixels.
	variances      []uint32
	edgeInclined   []int32
	squares        [3]uint64 // The sum of the squares less the square of the sum, for each plane.
	sums           [3]uint64
	variance       float64
	propagated     []uint16 // The value of each block for later frames.
	weightedDeltas [maxDistance]float64
	layers         [maxCUDepths]adaptationLayer
	layerCount     int
}

// adaptationLayer has the changes of the quantizer for one size of the coding units.
type adaptationLayer struct {
	width, height int // The size of a part.
	columns, rows int
	smallest      bool
	activity      []float64
	offsets       []float64
	tree          []float64
	treeSmall     []float64
}

// frameInfo has the data of a frame that does not depend on the type of the pixels.
type frameInfo struct {
	params        *Parameters
	data          *frameData // The data of the encoded picture, or nil before the encoder starts.
	order         int        // The position in the display order.
	encodeOrder   int
	gopOffset     int
	pts           int64
	reorderedPTS  int64
	dts           int64
	forcedQP      int // The quantizer from the caller plus 1, or 0.
	userData      any
	low           lowResolution
	lowReady      bool
	quantOffsets  []float32 // The changes of the quantizer from the caller, or nil.
	messages      []Message // The messages from the caller.
	pictureStruct int
	dolbyVision   []byte
	light         brightness
	temporal      int
	fieldNumber   int
	sameLayer     bool
	rate          rateFrame
	bufferEnd     int
}

// Message is supplemental information that a caller adds to a frame.
type Message struct {
	Type int
	Data []byte
}

// rateFrame has the values of the rate control at the start of a frame.
type rateFrame struct {
	quantizer  float64
	frameSize  float64
	bufferFill float64
}

// frame is a frame with its pixels.
type frame[P sample] struct {
	frameInfo
	source         *picture[P]
	recon          *picture[P] // The decoded picture, or nil before the encoder starts.
	planes         [4]plane[P] // The picture of half the size, and the pictures at half positions between its pixels.
	weighted       []plane[P]  // The buffers for pictures of half the size with weights.
	edges          plane[P]    // The edges in the picture, if an option uses them.
	chromaExtended bool
	references     [2][maxReferences + 1]*frame[P] // The reference pictures of the frame.
	users          atomic.Int32                    // The number of frame encoders that use the frame, and 1 more until the output.
}

// newFrame returns a frame with its buffers.
//
// Parameters:
//   - p: The settings.
func newFrame[P sample](p *Parameters) *frame[P] {
	f := &frame[P]{source: newPicture[P](p)}
	f.params = p
	f.allocateLow()
	return f
}

// allocateLow allocates the data for the lookahead.
func (f *frame[P]) allocateLow() {
	p, l := f.params, &f.low
	luma := &f.source.planes[0]
	l.columns, l.rows = (p.Width/2+lowResCUSize-1)>>lowResCUBits, (p.Height/2+lowResCUSize-1)>>lowResCUBits
	l.width, l.height = l.columns*lowResCUSize, l.rows*lowResCUSize
	stride := roundUp(p.Width/2+2*luma.marginX, 32)
	for i := range f.planes {
		f.planes[i] = newPlane[P](l.width, l.height, max(stride, l.width+2*luma.marginX), l.height, luma.marginX, luma.marginY)
	}
	l.stride, l.origin = f.planes[0].stride, f.planes[0].origin
	blocks := l.columns * l.rows
	fine := blocks
	if p.Rate.QuantGroupSize <= 8 {
		fine = blocks * 4
	}
	if p.Rate.AQMode != aqNone || p.Rate.HEVCAQ || p.AQMotion || p.WeightedP || p.WeightedB {
		l.aqOffsets, l.treeOffsets = make([]float64, fine), make([]float64, fine)
		l.inverseScales, l.edgeInclined = make([]int32, fine), make([]int32, fine)
		if p.Rate.QuantGroupSize == 8 {
			l.halfScales = make([]int32, blocks)
		}
	}
	if p.AQMotion {
		l.motionOffsets = make([]float64, fine)
	}
	if p.Fades {
		l.variances = make([]uint32, fine)
	}
	l.propagated, l.intraCosts, l.intraModes = make([]uint16, blocks), make([]int32, blocks), make([]uint8, blocks)
	count := p.BFrames + 2
	for i := range count {
		for j := range count {
			l.rowCosts[i][j], l.blockCosts[i][j] = make([]int32, l.rows), make([]uint16, blocks)
		}
		for list := range 2 {
			l.vectors[list][i], l.vectorCosts[list][i] = make([]vector, blocks), make([]int32, blocks)
		}
	}
}

// startLow prepares the lookahead for a new source picture.
func (f *frame[P]) startLow() {
	p, l := f.params, &f.low
	l.lastB, l.keyframe, l.fadeEnd = false, false, false
	l.leadingB, l.indexB = 0, 0
	for i := range l.costs {
		for j := range l.costs[i] {
			l.costs[i][j], l.costsAdaptive[i][j] = -1, -1
		}
	}
	l.weightedDeltas = [maxDistance]float64{}
	count := p.BFrames + 2
	for i := range count {
		for j := range count {
			l.rowCosts[i][j][0] = -1
		}
	}
	l.searched = [2][maxDistance]bool{}
	l.intraBlocks = [maxDistance]int{}
	if p.Rate.VBVBufferSize != 0 {
		l.plannedType = [maxLookahead + 1]int{}
	}
	source, out := &f.source.planes[0], &f.planes
	pixels := [4][]P{out[0].pix, out[1].pix, out[2].pix, out[3].pix}
	shrinkPicture(&pixels, out[0].origin, out[0].stride, source.pix[source.origin:], source.stride, l.width, l.height)
	for i := range out {
		out[i].extend()
	}
	if p.AQMotion && p.Rate.AQMode == aqNone && !p.Rate.CUTree && !p.Rate.HEVCAQ {
		clear(l.aqOffsets)
		clear(l.motionOffsets)
	}
}

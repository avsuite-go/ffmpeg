// The parameter sets and the slices of the x265 encoder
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

// Ported to Go from common/slice.h and common/slice.cpp in x265 4.2, commit e444744c.

package x265

// These are the limits for the reference pictures.
const (
	maxReferencePictures = 16
	maxReferenceSets     = 64
	maxMergeCandidates   = 5
)

// referenceSet tells a decoder which pictures it must keep.
type referenceSet struct {
	pictures int // The number of pictures in the set.
	negative int // The number of pictures that are before the current picture.
	positive int // The number of pictures that are after the current picture.
	order    [maxReferencePictures]int
	delta    [maxReferencePictures]int // The distance from the current picture.
	used     [maxReferencePictures]bool
}

// sort puts the pictures before the current picture first. In each part, the nearest picture is first.
func (r *referenceSet) sort() {
	for j := 1; j < r.pictures; j++ {
		delta, used := r.delta[j], r.used[j]
		for k := j - 1; k >= 0; k-- {
			if other := r.delta[k]; delta < other {
				r.delta[k+1], r.used[k+1] = other, r.used[k]
				r.delta[k], r.used[k] = delta, used
			}
		}
	}
	for j, k := 0, r.negative-1; j < r.negative>>1; j, k = j+1, k-1 {
		r.delta[j], r.delta[k] = r.delta[k], r.delta[j]
		r.used[j], r.used[k] = r.used[k], r.used[j]
	}
}

// These are the numbers of the profiles.
const (
	profileNone = iota
	profileMain
	profileMain10
	profileMainStillPicture
	profileMainRExt
	profileHighThroughputRExt
)

// These are the numbers of the levels that the code uses by name.
const (
	levelNone = 0
	level85   = 255
)

// profileTierLevel tells a decoder what it must be able to do.
type profileTierLevel struct {
	profile                int
	level                  int
	minCompression         int
	maxLumaRate            uint64
	bitDepthConstraint     int
	chromaFormatConstraint int
	highTier               bool
	progressiveSource      bool
	interlacedSource       bool
	nonPacked              bool
	frameOnly              bool
	compatible             [32]bool
	intraConstraint        bool
	onePictureOnly         bool
	lowerBitRate           bool
}

// bufferInfo describes the buffer of the decoder for the stream.
type bufferInfo struct {
	bitRateScale         int
	cpbSizeScale         int
	initialRemovalLength int
	removalLength        int
	outputLength         int
	bitRateValue         int
	cpbSizeValue         int
	constantRate         bool
}

// window is a part of a picture, as the number of pixels to remove from each side.
type window struct {
	left, right, top, bottom int
	enabled                  bool
}

// displayInfo has the data in the stream that tells a decoder how to show the pictures.
type displayInfo struct {
	DisplayParameters
	aspectRatioPresent bool
	fieldInfoPresent   bool
	fieldSequence      bool
	bufferPresent      bool
	buffer             bufferInfo
	window             window
	unitsInTick        int
	timeScale          int
}

// videoParameterSet has the data for the full stream.
type videoParameterSet struct {
	buffer             bufferInfo
	profile            profileTierLevel
	layers             int // The number of temporal layers.
	reorder            [maxLayers]int
	maxBuffering       [maxLayers]int
	maxLatencyIncrease [maxLayers]int
}

// sequenceParameterSet has the data for a sequence of pictures.
type sequenceParameterSet struct {
	chromaFormat       int
	width              int
	height             int
	cusInWidth         int // The number of coding tree units in a row.
	cusInHeight        int
	cusInFrame         int
	partitions         int // The number of units of 4x4 pixels in a coding tree unit.
	log2MinCUSize      int
	log2DiffCUSize     int
	log2MaxOrder       int
	log2MaxTUSize      int
	log2MinTUSize      int
	interDepth         int
	intraDepth         int
	maxAMPDepth        int
	layers             int
	maxBuffering       [maxLayers]int
	maxLatencyIncrease [maxLayers]int
	reorder            [maxLayers]int
	referenceSets      []referenceSet
	sao                bool
	asymmetric         bool
	strongIntra        bool
	temporalPrediction bool
	timingInfo         bool
	bufferInfoPresent  bool
	conformance        window
	display            displayInfo
}

// pictureParameterSet has the data for pictures with the same tools.
type pictureParameterSet struct {
	maxDeltaQPDepth   int
	chromaOffset      [2]int
	betaOffset        int
	tcOffset          int
	weightedP         bool
	weightedB         bool
	deltaQP           bool
	constrainedIntra  bool
	bypass            bool
	transformSkip     bool
	wavefront         bool
	signHiding        bool
	deblockControl    bool
	deblockOff        bool
	defaultReferences [2]int
	sliceChromaOffset bool
}

// These are the types of the units in the stream.
const (
	nalTrailN    = 0
	nalTrailR    = 1
	nalTSAN      = 2
	nalTSAR      = 3
	nalSTSAN     = 4
	nalSTSAR     = 5
	nalRADLN     = 6
	nalRADLR     = 7
	nalRASLN     = 8
	nalRASLR     = 9
	nalBLAWLP    = 16
	nalBLAWRADL  = 17
	nalBLANLP    = 18
	nalIDRWRADL  = 19
	nalIDRNLP    = 20
	nalCRA       = 21
	nalVPS       = 32
	nalSPS       = 33
	nalPPS       = 34
	nalAUD       = 35
	nalEOS       = 36
	nalEOB       = 37
	nalFiller    = 38
	nalPrefixSEI = 39
	nalSuffixSEI = 40
	nalInvalid   = 64
)

// slice has the data for all slices of one picture. This encoder uses the same data for each slice.
type slice struct {
	params         *Parameters
	sps            *sequenceParameterSet
	pps            *pictureParameterSet
	references     [2][maxReferences + 1]*frameData // The data of the reference pictures.
	weights        [2][maxReferences][3]weight      // The index is the list, the reference and the plane.
	set            referenceSet
	setIndex       int
	nalType        int
	kind           int // Refer to sliceB, sliceP and sliceI.
	originalKind   int
	qp             int
	chromaOffset   [2]int
	order          int // The position of the picture in the display order.
	lastIDR        int
	collocated     int // The index of the picture for the prediction of a vector in time.
	fromList0      bool
	count          [2]int // The number of references in each list.
	orders         [2][maxReferences + 1]int
	mergeLimit     int
	endAddress     int
	lowDelay       bool // All references are before the picture.
	filterAcross   bool
	sao            bool
	baseQP         int // The start value of the quantizer in the parameter set, less 26.
	defaultCount   [2]int
	setsInSequence int
	temporal       bool
	fieldNumber    int
}

// newSlice returns a slice with the start values.
//
// Parameters:
//   - p: The settings.
func newSlice(p *Parameters) *slice {
	s := &slice{params: p, filterAcross: true, setIndex: -1, defaultCount: [2]int{1, 1}}
	s.disableWeights()
	return s
}

// disableWeights removes the weights of all references.
func (s *slice) disableWeights() {
	for list := range s.weights {
		for i := range s.weights[list] {
			for plane := range s.weights[list][i] {
				s.weights[list][i][plane] = weight{scale: 1}
			}
		}
	}
}

// isRandomAccess returns true if a decoder can start at this picture.
func (s *slice) isRandomAccess() bool { return s.isIDR() || s.nalType == nalCRA }

// isIDR returns true if this picture starts a new sequence.
func (s *slice) isIDR() bool { return s.nalType == nalIDRWRADL || s.nalType == nalIDRNLP }

// isIRAP returns true if the type of the unit is one of the types for random access.
func (s *slice) isIRAP() bool { return s.nalType >= 16 && s.nalType <= 23 }

// isIntra returns true if the slice has no predictions from other pictures.
func (s *slice) isIntra() bool { return s.kind == sliceI }

// isB returns true if the slice has predictions from two lists.
func (s *slice) isB() bool { return s.kind == sliceB }

// hasWeights returns true if the stream has weights for the references of the slice.
func (s *slice) hasWeights() bool {
	return s.kind == sliceP && s.pps.weightedP || s.kind == sliceB && s.pps.weightedB
}

// realEndAddress returns the address of the unit after the last unit that is in the picture.
//
// Parameters:
//   - end: The address after the last coding tree unit, in units of 4x4 pixels.
func (s *slice) realEndAddress(end int) int {
	partitions := s.params.partitions
	internal, external := (end-1)%partitions, (end-1)/partitions
	right := s.sps.width - (external%s.sps.cusInWidth)*s.params.MaxCUSize
	bottom := s.sps.height - (external/s.sps.cusInWidth)*s.params.MaxCUSize
	for int(zscanToX[internal]) >= right || int(zscanToY[internal]) >= bottom {
		internal--
	}
	internal++
	if internal == partitions {
		internal = 0
		external++
	}
	return external*partitions + internal
}

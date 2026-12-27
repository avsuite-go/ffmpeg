// Blocks of VVC pictures
// Copyright (C) 2022 Nuo Mi
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

// Ported to Go from libavcodec/vvc/ctu.h in FFmpeg 9.1.

package vvc

// These are the trees that a coding block can belong to.
const (
	treeSingle = iota // The block has all planes.
	treeLuma
	treeChroma
)

// These are the types of prediction of a coding block.
const (
	modeInter = iota
	modeIntra
	modeSkip
	modePalette
	modeCopy // The prediction is a part of the current picture.
)

// These are the types of prediction that a part of the tree permits.
const (
	allModes = iota
	onlyInter
	onlyIntra
)

// These are the directions of the division of an intra block for the prediction.
const (
	partsNone = iota
	partsAbove
	partsBeside
)

// These are the modes of the intra prediction that have a special function.
const (
	intraPlanar       = 0
	intraDC           = 1
	intraHorizontal   = 18
	intraDiagonal     = 34
	intraVertical     = 50
	intraLastDiagonal = 66
	intraFromLuma     = 81 // The chroma is a linear function of the luma. The subsequent two modes use only one side of the block.
	intraFromLeft     = 82
	intraFromAbove    = 83
	intraInvalid      = -1
)

// transformBlock is a block of coefficients of one plane.
type transformBlock struct {
	plane                 int
	x, y                  int  // The position in the luma plane.
	widthBits, heightBits uint // The logarithms of the size in the plane.
	width, height         int
	isCoded               bool
	isDirect              bool    // The coefficients are the residual, without a transform.
	firstX, firstY        int     // The smallest coordinates of the coefficients that are not 0.
	lastX, lastY          int     // The largest coordinates.
	quantizer             int     // This includes the offset for the depth of the samples.
	coefficients          []int32 // In a palette block: the samples.
}

// transformUnit is the group of the transform blocks of an area.
type transformUnit struct {
	x, y, width, height int
	isCoded             [3]bool // The plane has a residual.
	isJoint             bool    // The two chroma planes have a common residual.
	count               int     // The number of blocks.
	blocks              [3]transformBlock
}

// block is a coding block.
type block struct {
	rectangle
	tree      uint8
	channel   int // 0, or 1 for a block of the tree of chroma.
	mode      uint8
	quadDepth int // The number of divisions into four parts.

	isSkipped          bool    // The block has no residual and no difference of the motion vectors.
	hasResidual        bool    //
	isDirect           [3]bool // The residual has the differences between adjacent samples.
	isTransformed      bool    // The residual has an adaptive transform of the colors.
	isCombined         bool    // The block has intra and inter prediction.
	isMatrix           bool    // The intra prediction multiplies the adjacent samples by a matrix.
	isMatrixTransposed bool
	matrix             int  // The number of the matrix.
	isChromaMatrix     bool // The chroma uses the same matrix as the luma.
	line               int  // The distance of the row of samples that the prediction uses.
	parts              uint8
	partCount          int
	lumaMode           int
	chromaMode         int

	isHalfCoded  bool // Only one part of the block has a residual.
	isHorizontal bool // The two parts are one above the other.
	isSecond     bool // The second part has the residual.
	quarters     int  // The size of the first part in quarters of the size of the block.

	secondary    int     // The number of the secondary transform, or 0.
	hasSecondary [3]bool // The planes with a secondary transform.
	transform    int     // The number of the pair of transforms for luma.
	quantizers   [4]int  // For luma without the offset for the depth of the samples. For chroma and the common residual with it.

	prediction
}

// place is the size and the position of the coding block that contains a cell.
type place struct {
	x, y          uint16
	width, height uint8
	quadDepth     uint8
	mode          uint8
	isDirect      bool // The residual has the differences between adjacent samples.
}

// cell has the properties of the smallest coding blocks that the subsequent blocks and the filters use.
type cell struct {
	quantizer   int8
	lumaMode    uint8
	matrix      uint8 // Bit 0: the block uses a matrix. Bit 1: transposed. The other bits: the number of the matrix.
	motionModel uint8 // The number of motion vectors of the corners, minus 1.
	isSkipped   bool
	isSubMerged bool // The motion of each part comes from another block.
	isAffine    bool
}

// unit has the properties of the transform blocks at an area of 4x4 samples.
type unit struct {
	widths, heights [2]uint8 // In samples of the plane, for luma and chroma.
	isCoded         [3]bool
	isJoint         bool
	quantizers      [2]int8 // For the two chroma planes.
}

// sampleOffsets is the sample adaptive offset of a coding tree block in one plane.
type sampleOffsets struct {
	kind    uint8
	class   uint8 // The direction of the edges, or the first band.
	offsets [4]int16
}

// These are the types of the sample adaptive offsets.
const (
	offsetNone = iota
	offsetBands
	offsetEdges
)

// treeBlock has the parameters of the filters for a coding tree block.
type treeBlock struct {
	offsets     [3]sampleOffsets
	isFiltered  [3]bool  // The adaptive filter operates on the plane.
	lumaSet     int      // The set of the filters for luma: 16 fixed sets, and then those from the stream.
	alternative [2]int   // The number of the filter for each chroma plane.
	cross       [2]uint8 // The number of the filter that uses luma for each chroma plane, or 0.
}

// neighbors tells which adjacent blocks a coding block can use.
type neighbors struct {
	left, above, aboveLeft bool
	aboveRight             bool
	aboveRightSamples      bool // The same as aboveRight, but it can be true after the right edge of the picture.
}

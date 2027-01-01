// HEVC tables
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

// Ported to Go from libavcodec/hevc/cabac.c, hevc/ps.c, hevc/data.c and hevc/dsp.c in FFmpeg 9.1.

package hevc

// These are the first contexts of each element of the stream.
const (
	contextFilterMerge       = 0
	contextFilterType        = 1
	contextSplit             = 2
	contextBypass            = 5
	contextSkip              = 6
	contextQuantizer         = 9
	contextIntra             = 12
	contextPartition         = 13
	contextLikelyMode        = 17
	contextChromaMode        = 18
	contextMerge             = 20
	contextMergeIndex        = 21
	contextLists             = 22
	contextReference         = 27
	contextVector            = 31
	contextPredictor         = 35
	contextResidual          = 36
	contextSplitTransform    = 37
	contextCodedLuma         = 40
	contextCodedChroma       = 42
	contextSkipTransform     = 47
	contextSum               = 49
	contextSumDirection      = 51
	contextLastX             = 53
	contextLastY             = 71
	contextGroup             = 89
	contextNonzero           = 93
	contextAboveOne          = 137
	contextAboveTwo          = 161
	contextScale             = 167
	contextScaleSign         = 175
	contextChromaOffset      = 177
	contextChromaOffsetIndex = 178
	contextCount             = 179
)

// initialContexts gives the slope and the offset of each context for the three types of slices.
var initialContexts = [3][contextCount]uint8{
	{
		153, 200, 139, 141, 157, 154, 154, 154, 154, 154, 154, 154, 154, 184, 154, 154, 154, 184, 63, 139,
		154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 153, 138, 138,
		111, 141, 94, 138, 182, 154, 154, 139, 139, 139, 139, 139, 139, 110, 110, 124, 125, 140, 153, 125,
		127, 140, 109, 111, 143, 127, 111, 79, 108, 123, 63, 110, 110, 124, 125, 140, 153, 125, 127, 140,
		109, 111, 143, 127, 111, 79, 108, 123, 63, 91, 171, 134, 141, 111, 111, 125, 110, 110, 94, 124,
		108, 124, 107, 125, 141, 179, 153, 125, 107, 125, 141, 179, 153, 125, 107, 125, 141, 179, 153, 125,
		140, 139, 182, 182, 152, 136, 152, 136, 153, 136, 139, 111, 136, 139, 111, 141, 111, 140, 92, 137,
		138, 140, 152, 138, 139, 153, 74, 149, 92, 139, 107, 122, 152, 140, 179, 166, 182, 140, 227, 122,
		197, 138, 153, 136, 167, 152, 152, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154,
	},
	{
		153, 185, 107, 139, 126, 154, 197, 185, 201, 154, 154, 154, 149, 154, 139, 154, 154, 154, 152, 139,
		110, 122, 95, 79, 63, 31, 31, 153, 153, 153, 153, 140, 198, 140, 198, 168, 79, 124, 138, 94,
		153, 111, 149, 107, 167, 154, 154, 139, 139, 139, 139, 139, 139, 125, 110, 94, 110, 95, 79, 125,
		111, 110, 78, 110, 111, 111, 95, 94, 108, 123, 108, 125, 110, 94, 110, 95, 79, 125, 111, 110,
		78, 110, 111, 111, 95, 94, 108, 123, 108, 121, 140, 61, 154, 155, 154, 139, 153, 139, 123, 123,
		63, 153, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154,
		170, 153, 123, 123, 107, 121, 107, 121, 167, 151, 183, 140, 151, 183, 140, 140, 140, 154, 196, 196,
		167, 154, 152, 167, 182, 182, 134, 149, 136, 153, 121, 136, 137, 169, 194, 166, 167, 154, 167, 137,
		182, 107, 167, 91, 122, 107, 167, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154,
	},
	{
		153, 160, 107, 139, 126, 154, 197, 185, 201, 154, 154, 154, 134, 154, 139, 154, 154, 183, 152, 139,
		154, 137, 95, 79, 63, 31, 31, 153, 153, 153, 153, 169, 198, 169, 198, 168, 79, 224, 167, 122,
		153, 111, 149, 92, 167, 154, 154, 139, 139, 139, 139, 139, 139, 125, 110, 124, 110, 95, 94, 125,
		111, 111, 79, 125, 126, 111, 111, 79, 108, 123, 93, 125, 110, 124, 110, 95, 94, 125, 111, 111,
		79, 125, 126, 111, 111, 79, 108, 123, 93, 121, 140, 61, 154, 170, 154, 139, 153, 139, 123, 123,
		63, 124, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154,
		170, 153, 138, 138, 122, 121, 122, 121, 167, 151, 183, 140, 151, 183, 140, 140, 140, 154, 196, 167,
		167, 154, 152, 167, 182, 182, 134, 149, 136, 153, 121, 136, 122, 169, 208, 166, 167, 154, 152, 167,
		182, 107, 167, 91, 107, 107, 167, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154, 154,
	},
}

// defaultIntraList has the usual factors of the coefficients for blocks without motion.
var defaultIntraList = [64]uint8{
	16, 16, 16, 16, 17, 18, 21, 24,
	16, 16, 16, 16, 17, 19, 22, 25,
	16, 16, 17, 18, 20, 22, 25, 29,
	16, 16, 18, 21, 24, 27, 31, 36,
	17, 17, 20, 24, 30, 35, 41, 47,
	18, 19, 22, 27, 35, 44, 54, 65,
	21, 22, 25, 31, 41, 54, 70, 88,
	24, 25, 29, 36, 47, 65, 88, 115,
}

// defaultInterList has the usual factors of the coefficients for blocks with motion.
var defaultInterList = [64]uint8{
	16, 16, 16, 16, 17, 18, 20, 24,
	16, 16, 16, 17, 18, 20, 24, 25,
	16, 16, 17, 18, 20, 24, 25, 28,
	16, 17, 18, 20, 24, 25, 28, 33,
	17, 18, 20, 24, 25, 28, 33, 41,
	18, 20, 24, 25, 28, 33, 41, 54,
	20, 24, 25, 28, 33, 41, 54, 71,
	24, 25, 28, 33, 41, 54, 71, 91,
}

// These are the sequences in which the stream has the coefficients.
const (
	scanDiagonal = iota
	scanRows
	scanColumns
)

// place is a position in a block.
type place struct{ x, y uint8 }

// scanOrder has the positions of the coefficients in a block with 4x4 coefficients, or of such blocks in a larger block.
type scanOrder struct {
	places  [64]place
	indexes [8][8]uint8 // The inverse of places, for each row and column.
}

// newScanOrder makes the inverse of a list of positions.
//
// Parameters:
//   - places: the positions.
func newScanOrder(places []place) *scanOrder {
	s := &scanOrder{}
	copy(s.places[:], places)
	for i, p := range places {
		s.indexes[p.y][p.x] = uint8(i)
	}
	return s
}

// diagonalOrder returns the positions along the diagonals, from the lower left to the upper right.
//
// Parameters:
//   - size: the number of rows.
func diagonalOrder(size int) *scanOrder {
	var places []place
	for sum := range 2*size - 1 {
		for x := range size {
			if y := sum - x; y >= 0 && y < size {
				places = append(places, place{uint8(x), uint8(y)})
			}
		}
	}
	return newScanOrder(places)
}

// lineOrder returns the positions along the rows or the columns.
//
// Parameters:
//   - size: the number of rows.
//   - columns: true for columns.
func lineOrder(size int, columns bool) *scanOrder {
	var places []place
	for i := range size * size {
		p := place{uint8(i % size), uint8(i / size)}
		if columns {
			p.x, p.y = p.y, p.x
		}
		places = append(places, p)
	}
	return newScanOrder(places)
}

// blockScans has the sequences for the coefficients in a block with 4x4 coefficients.
var blockScans = [3]*scanOrder{diagonalOrder(4), lineOrder(4, false), lineOrder(4, true)}

// groupScans has the sequences for the blocks with 4x4 coefficients, for the four sizes of a transform. Only small transforms
// use the rows and the columns.
var groupScans = [3][4]*scanOrder{
	{diagonalOrder(1), diagonalOrder(2), diagonalOrder(4), diagonalOrder(8)},
	{lineOrder(1, false), lineOrder(2, false)},
	{lineOrder(1, true), lineOrder(2, true)},
}

// chromaQuantizers gives the quantizer of chroma in 4:2:0 for the values from 30 to 43 before the change.
var chromaQuantizers = [14]int8{29, 30, 31, 32, 33, 33, 34, 34, 35, 35, 36, 36, 37, 37}

// chromaQuantizer changes a quantizer of luma to the one for chroma.
//
// Parameters:
//   - q: the quantizer with the offset for chroma.
//   - chroma: the chroma format.
func chromaQuantizer(q, chroma int) int {
	switch {
	case chroma != 1:
		return min(q, 51)
	case q < 30:
		return q
	case q > 43:
		return q - 6
	}
	return int(chromaQuantizers[q-30])
}

// mostListed is the largest number of pictures in a list of references.
const mostListed = mostPictures

// zOrder gives the sequence of the small blocks in a coding tree block. The sequence does not depend on the size of the blocks.
var zOrder = func() (order [16][16]uint8) {
	for y := range order {
		for x := range order[y] {
			for bit := range 4 {
				order[y][x] |= uint8(x>>bit&1<<(2*bit) | y>>bit&1<<(2*bit+1))
			}
		}
	}
	return order
}()

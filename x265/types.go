// The types and constants of the x265 encoder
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

// Ported to Go from common/common.h, common/mv.h and common/constants.cpp in x265 4.2, commit e444744c.

package x265

import "math/bits"

// sample is the type of a pixel. Pictures with 8 bits use bytes, and pictures with 10 or 12 bits use words.
type sample interface{ ~uint8 | ~uint16 }

// integer is each type of number that the small functions here accept.
type integer interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// These are the limits of the encoder.
const (
	maxLog2CUSize  = 6                  // The largest coding tree unit has 64 pixels on each side.
	maxCUSize      = 1 << maxLog2CUSize // This is also the distance between two rows of a source block.
	maxCUDepths    = 4                  // The number of sizes of a coding unit.
	maxFullDepths  = 5                  // The number of sizes, with the size of 4x4 pixels.
	maxLog2TUSize  = 5                  // The largest transform has 32 pixels on each side.
	maxTUSize      = 1 << maxLog2TUSize
	log2UnitSize   = 2 // The smallest unit of data has 4 pixels on each side.
	unitSize       = 1 << log2UnitSize
	log2RasterSize = maxLog2CUSize - log2UnitSize
	rasterSize     = 1 << log2RasterSize // The number of units in a row of the largest unit.
	maxPartitions  = rasterSize * rasterSize
	maxGeometries  = 85 // The number of coding units of all sizes in one coding tree unit.

	maxReferences   = 16
	maxLayers       = 7
	maxLookahead    = 250
	maxBFrames      = 16
	maxFrameThreads = 16
	maxNeighbors    = 6 // The number of candidates that the prediction of a vector examines.

	qpMin        = 0
	qpMaxSpec    = 51 // The largest quantizer that a stream can have.
	maxQPMax     = 69 // The largest quantizer that the rate control can use.
	minQuantStep = 0.21249999999999999
	maxQuantStep = 615.46574234477100

	coefficientGroup     = 16 // The number of coefficients in a group.
	log2CoefficientGroup = 4
	maxGroups            = 64
	quantShift           = 14
	inverseQuantShift    = 20
	costScaleBits        = 15 // The number of bits for the fraction in the cost of a symbol.
	maxDynamicRange      = 15 // The number of bits of a coefficient, without the sign.

	interpolationPrecision = 14 // The number of bits of the values between two passes of a filter.
	interpolationOffset    = 1 << (interpolationPrecision - 1)
	filterPrecision        = 6

	lowResCUBits = 3 // The lookahead uses blocks of 8x8 pixels in a picture of half the size.
	lowResCUSize = 1 << lowResCUBits
)

// These are the modes for the prediction from the same picture.
const (
	modePlanar     = 0
	modeDC         = 1
	modeHorizontal = 10
	modeVertical   = 26
	modeFromLuma   = 36 // The color planes use the mode of the brightness.
	modeUnset      = 0xff
	intraModes     = 35
	chromaModes    = 5
)

// These are the formats of the color planes.
const (
	chroma400 = iota
	chroma420
	chroma422
	chroma444
)

// These are the types of a slice.
const (
	sliceB = iota
	sliceP
	sliceI
)

// These are the types of a frame that the lookahead selects and that a caller can ask for.
const (
	typeAuto = iota
	typeIDR
	typeI
	typeP
	typeBRef // A B frame that other frames can refer to.
	typeB
)

// isTypeI returns true if a frame has only predictions from the same picture.
//
// Parameters:
//   - t: The type of the frame.
func isTypeI(t int) bool { return t == typeI || t == typeIDR }

// isTypeB returns true if a frame is a B frame.
//
// Parameters:
//   - t: The type of the frame.
func isTypeB(t int) bool { return t == typeB || t == typeBRef }

// These are the shapes of the prediction units in a coding unit.
const (
	size2Nx2N = iota
	size2NxN
	sizeNx2N
	sizeNxN
	size2NxnU
	size2NxnD
	sizenLx2N
	sizenRx2N
)

// These are the modes of a coding unit. The mode "skip" has the bit of the mode "inter".
const (
	modeNone  = 0
	modeInter = 1 << 0
	modeIntra = 1 << 1
	modeSkip  = 1<<2 | modeInter
)

// These are the orders in which the coefficients of a block go to the stream.
const (
	scanDiagonal = iota
	scanHorizontal
	scanVertical
	scanTypes
)

// These are the methods for the search of a vector.
const (
	searchDiamond = iota
	searchHexagon
	searchUMH
	searchStar
	searchSEA
	searchFull
)

// These are the methods of the rate control.
const (
	rateABR = iota
	rateCQP
	rateCRF
)

// These are the methods for the changes of the quantizer in a picture.
const (
	aqNone = iota
	aqVariance
	aqAutoVariance
	aqAutoVarianceBiased
	aqEdge
)

// vector is a motion vector, in quarters of a pixel in most functions.
type vector struct{ x, y int32 }

// add returns the sum of two vectors.
//
// Parameters:
//   - o: The other vector.
func (v vector) add(o vector) vector { return vector{v.x + o.x, v.y + o.y} }

// sub returns the difference of two vectors.
//
// Parameters:
//   - o: The vector to subtract.
func (v vector) sub(o vector) vector { return vector{v.x - o.x, v.y - o.y} }

// shl returns the vector with more bits for the fraction.
//
// Parameters:
//   - n: The number of bits.
func (v vector) shl(n uint) vector { return vector{v.x << n, v.y << n} }

// shr returns the vector with fewer bits for the fraction.
//
// Parameters:
//   - n: The number of bits.
func (v vector) shr(n uint) vector { return vector{v.x >> n, v.y >> n} }

// roundToFull changes a vector from quarters of a pixel to full pixels.
func (v vector) roundToFull() vector { return vector{(v.x + 2) >> 2, (v.y + 2) >> 2} }

// toQuarter changes a vector from full pixels to quarters of a pixel.
func (v vector) toQuarter() vector { return v.shl(2) }

// isZero returns true if there is no motion.
func (v vector) isZero() bool { return v.x|v.y == 0 }

// isSubpel returns true if the vector points between two pixels.
func (v vector) isSubpel() bool { return (v.x|v.y)&3 != 0 }

// clipped moves the vector into a range.
//
// Parameters:
//   - low, high: The limits of the range.
func (v vector) clipped(low, high vector) vector {
	return vector{max(min(v.x, high.x), low.x), max(min(v.y, high.y), low.y)}
}

// inRange returns true if the vector is in a range, which includes the limits.
//
// Parameters:
//   - low, high: The limits of the range.
func (v vector) inRange(low, high vector) bool {
	return v.x >= low.x && v.x <= high.x && v.y >= low.y && v.y <= high.y
}

// weight has the factors for the prediction from one plane of a reference picture.
type weight struct {
	log2Denominator int
	scale           int
	offset          int
	present         bool
}

// setFromScale changes a weight with 7 bits for the fraction to a weight that a stream can have.
//
// Parameters:
//   - scale: The factor.
//   - offset: The value to add.
//   - denominator: The number of bits for the fraction.
//   - normalize: True to decrease the number of bits until the factor is less than 128.
func (w *weight) setFromScale(scale, offset, denominator int, normalize bool) {
	w.offset, w.log2Denominator = offset, denominator
	for normalize && w.log2Denominator > 0 && scale > 127 {
		w.log2Denominator--
		scale >>= 1
	}
	w.scale = min(scale, 127)
}

// clip3 moves a value into a range.
//
// Parameters:
//   - low, high: The limits of the range.
//   - v: The value.
func clip3[T integer | ~float32 | ~float64](low, high, v T) T { return min(max(low, v), high) }

// abs returns the size of a number without the sign.
//
// Parameters:
//   - v: The number.
func abs[T ~int | ~int16 | ~int32 | ~int64 | ~float64](v T) T {
	if v < 0 {
		return -v
	}
	return v
}

// signOf returns -1, 0 or 1 for the sign of a number.
//
// Parameters:
//   - v: The number.
func signOf(v int) int8 {
	switch {
	case v < 0:
		return -1
	case v > 0:
		return 1
	}
	return 0
}

// toInt returns 1 for true and 0 for false.
//
// Parameters:
//   - b: The value.
func toInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// log2 returns the integer part of the logarithm of a size.
//
// Parameters:
//   - size: The size. For 0, the result is 0.
func log2(size int) int { return bits.Len32(uint32(size)|1) - 1 }

// fill sets all elements of a slice.
//
// Parameters:
//   - s: The slice.
//   - v: The value for each element.
func fill[T any](s []T, v T) {
	for i := range s {
		s[i] = v
	}
}

// Transforms of VVC
// Copyright (C) 2023 Nuo Mi
// /* The copyright in this software is being made available under the BSD
// Copyright (c) 2010-2021, ITU/ISO/IEC
// THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/itx_1d.c and libavcodec/vvc/intra.c and libavcodec/vvc/dsp_template.c in FFmpeg 9.1.

package vvc

import (
	"math"
	"sync"
)

// These are the types of transforms.
const (
	transformCosine = iota // DCT-2
	transformSine          // DST-7
	transformHalf          // DCT-8
)

// cosineFactors has the factor cos(i*pi/128), for i from 0. The unit is 1/90.5.
var cosineFactors = [65]int16{
	64, 91, 90, 90, 90, 90, 90, 90, 89, 88, 88, 87, 87, 86, 85, 84, 83, 83, 82, 81, 80, 79, 78, 77, 75, 73, 73, 71, 70, 69, 67, 65, 64,
	62, 61, 59, 57, 56, 54, 52, 50, 48, 46, 44, 43, 41, 38, 37, 36, 33, 31, 28, 25, 24, 22, 20, 18, 15, 13, 11, 9, 7, 4, 2, 0,
}

// sineFactors has the factor sin(i*pi/(2*size+1)) for each size, for i from 1.
var sineFactors = [4][]int16{
	{29, 55, 74, 84},
	{17, 32, 46, 60, 71, 78, 85, 86},
	{8, 17, 25, 33, 40, 48, 55, 62, 68, 73, 77, 81, 85, 87, 88, 88},
	{4, 9, 13, 17, 21, 26, 30, 34, 38, 42, 46, 50, 53, 56, 60, 63, 66, 68, 72, 74, 77, 78, 80, 82, 84, 85, 86, 87, 88, 89, 90, 90},
}

// cosine returns the factor for an angle.
//
// Parameters:
//   - angle: the angle, in units of pi/128.
func cosine(angle int) int16 {
	if angle &= 255; angle > 128 {
		angle = 256 - angle
	}
	if angle > 64 {
		return -cosineFactors[128-angle]
	}
	return cosineFactors[angle]
}

// sine returns the factor for an angle of a list from [sineFactors].
//
// Parameters:
//   - list: the list.
//   - angle: the angle, in units of pi/(2*size+1).
func sine(list []int16, angle int) int16 {
	half := 2*len(list) + 1
	angle %= 2 * half
	sign := int16(1)
	if angle >= half {
		angle, sign = angle-half, -1
	}
	if angle > len(list) {
		angle = half - angle
	}
	if angle == 0 {
		return 0
	}
	return sign * list[angle-1]
}

// mostInputs is the largest number of input rows for a matrix.
const mostInputs = 16

// factorsOf returns the matrices of a transform. The first index is the type, and the second index is the logarithm of the size.
// The matrices for the odd rows of the levels of the cosine transform have the index of the size of the level.
var factorsOf = sync.OnceValue(func() *[3][7][]int16 {
	var all [3][7][]int16
	for bits := 1; bits <= 6; bits++ {
		size := 1 << bits
		// Each output has 16 factors for the inputs, or fewer if the transform has fewer.
		odd := make([]int16, size/2*mostInputs)
		for i := range size / 2 {
			for k := range min(size/2, mostInputs) {
				odd[i*mostInputs+k] = cosine((2*k + 1) * (2*i + 1) * (64 >> bits))
			}
		}
		all[transformCosine][bits] = odd
		if bits < 2 || bits > 5 {
			continue
		}
		list := sineFactors[bits-2]
		sines, halves := make([]int16, size*mostInputs), make([]int16, size*mostInputs)
		for i := range size {
			for k := range min(size, mostInputs) {
				sines[i*mostInputs+k] = sine(list, (2*k+1)*(i+1))
				v := sine(list, (2*k+1)*(size-i))
				if k&1 != 0 {
					v = -v
				}
				halves[i*mostInputs+k] = v
			}
		}
		all[transformSine][bits], all[transformHalf][bits] = sines, halves
	}
	return &all
})

// transformPass is one pass of an inverse transform.
type transformPass struct {
	kind    int  // The type of the transform.
	bits    uint // The logarithm of the size of the transform.
	columns int  // The number of columns.
	count   int  // The number of input rows. The other coefficients are 0.
	shift   uint // The number of bits after the point in the result.
	most    int32
	isWide  bool // The coefficients can have more than 16 bits.
}

// transformFunc does one pass of an inverse transform for each column of the input. Each column of the input gives a row of the
// output.
type transformFunc func(to, from []int32, p *transformPass)

// transformPlain is a [transformFunc].
//
// Parameters:
//   - to: the output.
//   - from: the coefficients.
//   - p: the properties of the pass.
func transformPlain(to, from []int32, p *transformPass) {
	size := 1 << p.bits
	factors := &factorsOf()[p.kind]
	var in, sums [64]int32
	for column := range p.columns {
		for k := range p.count {
			in[k] = from[k*p.columns+column]
		}
		if p.kind == transformCosine {
			cosineTransform(&sums, &in, p.bits, p.count, factors)
		} else {
			matrix := factors[p.bits]
			for i := range size {
				sums[i] = multiplyRow(matrix[i*mostInputs:], in[:p.count], 0, 1)
			}
		}
		out := to[column<<p.bits:][:size]
		for i := range out {
			out[i] = min(max((sums[i]+1<<(p.shift-1))>>p.shift, -p.most-1), p.most)
		}
	}
}

// multiplyRow returns the sum of the products of coefficients and factors.
//
// Parameters:
//   - factors: the factors.
//   - in: the coefficients.
//   - first, step: the first coefficient, and the distance to the next one.
func multiplyRow(factors []int16, in []int32, first, step int) (sum int32) {
	for k := first; k < len(in); k += step {
		sum += in[k] * int32(factors[0])
		factors = factors[1:]
	}
	return sum
}

// cosineTransform does the inverse cosine transform.
//
// Parameters:
//   - sums: the output.
//   - in: the coefficients.
//   - bits: the logarithm of the size.
//   - count: the number of coefficients that can be different from 0.
//   - factors: the matrices for each level.
func cosineTransform(sums, in *[64]int32, bits uint, count int, factors *[7][]int16) {
	size := 1 << bits
	sums[0] = 64 * in[0]
	for level := uint(1); level <= bits; level++ {
		step := size >> level
		last := 1<<level - 1
		for i := range 1 << (level - 1) {
			odd := multiplyRow(factors[level][i*mostInputs:], in[:count], step, 2*step)
			even := sums[i]
			sums[i], sums[last-i] = even+odd, even-odd
		}
	}
}

// transformTypes has the types of the horizontal and the vertical transform for each number of a pair.
var transformTypes = [5][2]int{
	{transformCosine, transformCosine}, {transformSine, transformSine}, {transformHalf, transformSine},
	{transformSine, transformHalf}, {transformHalf, transformHalf},
}

// restore calculates the residual of a group of transform blocks from the coefficients.
//
// Parameters:
//   - u: the group.
//   - channel: 0 for luma or 1 for chroma. If the block has a transform of the colors, 0 is for all planes.
func (t *tree) restore(u *transformUnit, channel int) {
	b := &t.block
	if b.isTransformed && channel == 1 {
		return
	}
	for i := range u.blocks[:u.count] {
		from := &u.blocks[i]
		if !from.isCoded || !b.isTransformed && (from.plane > 0) != (channel == 1) {
			continue
		}
		if b.isDirect[from.plane] {
			t.addDifferences(from)
		}
		t.scale(u, from)
		if !from.isDirect {
			if b.hasSecondary[from.plane] {
				t.transformSecondary(from)
			}
			horizontal, vertical := t.transformsOf(from)
			t.transformBlock(from, horizontal, vertical)
		}
		if from.plane > 0 {
			t.restoreChroma(u, from, i)
		}
	}
	if b.isTransformed {
		restoreColors(u.blocks[planeY].coefficients, u.blocks[planeCb].coefficients, u.blocks[planeCr].coefficients, t.depth)
	}
}

// restoreChroma calculates the residual of the other chroma plane from a common residual, and applies the factor for the
// brightness.
//
// Parameters:
//   - u: the group of blocks.
//   - b: the block.
//   - index: the number of the block in the group.
func (t *tree) restoreChroma(u *transformUnit, b *transformBlock, index int) {
	h := t.slice.picture
	if u.isJoint {
		other := &u.blocks[index-b.plane+planeCb+boolean(u.isCoded[planeCb])].coefficients
		shift := uint(boolean(u.isCoded[planeCb] != u.isCoded[planeCr]))
		if h.JointCbCrSignFlag {
			for i, v := range b.coefficients {
				(*other)[i] = -v >> shift
			}
		} else {
			for i, v := range b.coefficients {
				(*other)[i] = v >> shift
			}
		}
		t.scaleChroma(*other)
	}
	t.scaleChroma(b.coefficients)
}

// scaleChroma multiplies the residual of chroma by the factor for the brightness of the adjacent luma.
//
// Parameters:
//   - residual: the residual.
func (t *tree) scaleChroma(residual []int32) {
	h := t.slice.picture
	if !t.slice.LMCSUsedFlag || !h.ChromaResidualScaleFlag || len(residual) <= 4 || h.curves == nil {
		return
	}
	factor := t.painter.chromaFactor(t)
	most := int32(1)<<uint(t.depth) - 1
	for i, v := range residual {
		if v = min(max(v, -most-1), most); v > 0 {
			residual[i] = (v*factor + 1<<10) >> 11
		} else {
			residual[i] = -((-v*factor + 1<<10) >> 11)
		}
	}
}

// addDifferences calculates the coefficients from the differences between adjacent ones.
//
// Parameters:
//   - b: the block.
func (t *tree) addDifferences(b *transformBlock) {
	mode := t.block.lumaMode
	if b.plane != planeY {
		mode = t.block.chromaMode
	}
	c, width := b.coefficients, b.width
	most := int32(1)<<uint(t.rangeBits) - 1
	if mode == intraVertical {
		for i := width; i < len(c); i++ {
			c[i] = min(max(c[i]+c[i-width], -most-1), most)
		}
		b.lastY = b.height - 1
		return
	}
	for y := range b.height {
		row := c[y*width:][:width]
		for x := 1; x < width; x++ {
			row[x] = min(max(row[x]+row[x-1], -most-1), most)
		}
	}
	b.lastX = width - 1
}

// colorOffsets has the offsets of the quantizers for a block with a transform of the colors.
var colorOffsets = [4]int{-5, 1, 3, 1}

// scalingNumbers has the number of the list of factors for the coefficients. The indexes are the type of prediction, the plane, and
// the logarithm of the largest dimension of the block less 1.
var scalingNumbers = [2][3][6]uint8{
	{{0, 2, 8, 14, 20, 26}, {0, 3, 9, 15, 21, 21}, {0, 4, 10, 16, 22, 22}},
	{{0, 5, 11, 17, 23, 27}, {0, 6, 12, 18, 24, 24}, {1, 7, 13, 19, 25, 25}},
}

// scale multiplies the coefficients of a block by the size of the steps of the quantizer.
//
// Parameters:
//   - u: the group of the block.
//   - b: the block.
func (t *tree) scale(u *transformUnit, b *transformBlock) {
	c := &t.block
	index := b.plane
	if u.isJoint && b.plane > 0 && u.isCoded[planeCb] && u.isCoded[planeCr] {
		index = planeJoint
	}
	quantizer := c.quantizers[index]
	if index == planeY {
		quantizer += t.depthOffset
	}
	if c.isTransformed {
		quantizer += colorOffsets[index]
	}
	shift, isOdd := uint(10), 0
	if b.isDirect {
		quantizer = max(quantizer, 4+6*t.MinQPPrimeTS)
	} else {
		sizes := int(b.widthBits + b.heightBits)
		isOdd = sizes & 1
		shift = uint(t.depth + isOdd + sizes/2 + 10 - t.rangeBits + boolean(t.slice.DepQuantUsedFlag))
	}
	quantizer = min(max(quantizer, 0), mostQuantizer+t.depthOffset)
	if t.slice.DepQuantUsedFlag && !b.isDirect {
		quantizer++
	}
	step := int64(quantizerScales[isOdd][quantizer%6]) << uint(quantizer/6)
	half, most := int64(1)<<shift>>1, int64(1)<<uint(t.rangeBits)-1

	list := t.scalingList(b)
	if list == nil {
		step *= 16
		for y := b.firstY; y <= b.lastY; y++ {
			row := b.coefficients[y<<b.widthBits:][b.firstX : b.lastX+1]
			for x, v := range row {
				if v != 0 {
					row[x] = int32(min(max((int64(v)*step+half)>>shift, -most-1), most))
				}
			}
		}
		return
	}
	bits := uint(3)
	if list.number < 2 {
		bits = 1
	} else if list.number < 8 {
		bits = 2
	}
	for y := b.firstY; y <= b.lastY; y++ {
		row := b.coefficients[y<<b.widthBits:][:b.width]
		factors := list.factors[y<<bits>>b.heightBits<<bits:]
		for x := b.firstX; x <= b.lastX; x++ {
			if v := row[x]; v != 0 {
				factor := int64(factors[x<<bits>>b.widthBits])
				if x == 0 && y == 0 && list.number >= firstWithDC {
					factor = int64(list.first)
				}
				row[x] = int32(min(max((int64(v)*step*factor+half)>>shift, -most-1), most))
			}
		}
	}
}

// scalingList is a list of factors for the coefficients.
type scalingList struct {
	number  int
	factors *[64]uint8
	first   uint8 // The factor for the first coefficient of large blocks.
}

// scalingList returns the factors for the coefficients of a block. The result is nil if all factors are equal.
//
// Parameters:
//   - b: the block.
func (t *tree) scalingList(b *transformBlock) *scalingList {
	c, all := &t.block, t.slice.picture.scaling
	if !t.slice.ExplicitScalingListUsedFlag || all == nil || b.isDirect ||
		t.ScalingMatrixForLFNSTDisabledFlag && c.hasSecondary[b.plane] ||
		t.ScalingMatrixForAlternativeColourSpaceDisabledFlag && t.ScalingMatrixDesignatedColourSpaceFlag == c.isTransformed {
		return nil
	}
	number := int(scalingNumbers[boolean(c.mode != modeIntra)][b.plane][max(b.widthBits, b.heightBits)-1])
	return &scalingList{number, &all.factors[number], all.first[number]}
}

// secondarySet returns the number of the set of secondary transforms for a mode of the intra prediction.
//
// Parameters:
//   - mode: the mode.
func secondarySet(mode int) int {
	switch {
	case mode < 0 || mode >= 56:
		return 1
	case mode < 2:
		return 0
	case mode < 13:
		return 1
	case mode < 24:
		return 2
	case mode < 45:
		return 3
	}
	return 2
}

// transformSecondary does the secondary inverse transform.
//
// Parameters:
//   - b: the block.
func (t *tree) transformSecondary(b *transformBlock) {
	mode := t.block.lumaMode
	if b.plane != planeY {
		if mode = t.block.chromaMode; mode >= intraFromLuma {
			mode = t.modeForSecondary()
		}
	} else if t.block.isMatrix {
		mode = intraPlanar
	}
	mode = t.block.wideAngle(b.width, b.height, b.plane, mode)
	set, number := secondarySet(mode), t.block.secondary-1
	size, count, inputs := 4, 16, 16
	var factors [16][]int8
	if b.width >= 8 && b.height >= 8 {
		size, count = 8, 48
		for i := range factors {
			factors[i] = constants.secondary8[set][number][i][:]
		}
	} else {
		for i := range factors {
			factors[i] = constants.secondary4[set][number][i][:]
		}
	}
	if b.width == b.height && b.width <= 8 {
		inputs = 8
	}
	var in [16]int32
	for i, p := range scans[2][2][:inputs] {
		in[i] = b.coefficients[int(p.y)<<b.widthBits+int(p.x)]
	}
	most := int32(1)<<uint(t.rangeBits) - 1
	for i := range count {
		sum := int32(64)
		for k, v := range in[:inputs] {
			sum += v * int32(factors[k][i])
		}
		// The first four rows have the full width, and the other rows have four coefficients.
		x, y := i%size, i/size
		if i >= 32 {
			x, y = i&3, i>>2-4
		}
		if mode > intraDiagonal {
			x, y = y, x
		}
		b.coefficients[y<<b.widthBits+x] = min(max(sum>>7, -most-1), most)
	}
	b.lastX, b.lastY = size-1, size-1
}

// modeForSecondary returns the mode for luma at the center of a block whose chroma uses a prediction from luma.
func (t *tree) modeForSecondary() int {
	b := &t.block
	at := (b.y+b.height/2)>>t.cellBits*t.cellColumns + (b.x+b.width/2)>>t.cellBits
	c, mode := &t.cells[at], t.places[0][at].mode
	switch {
	case c.matrix != 0:
		return intraPlanar
	case mode == modeCopy || mode == modePalette:
		return intraDC
	}
	return int(c.lumaMode)
}

// transformsOf returns the types of the horizontal and the vertical transform of a block.
//
// Parameters:
//   - b: the transform block.
func (t *tree) transformsOf(b *transformBlock) (horizontal, vertical int) {
	c := &t.block
	isDivided := c.parts != partsNone
	if b.plane != planeY || isDivided && c.secondary != 0 {
		return transformCosine, transformCosine
	}
	isImplicit := t.MTSEnabledFlag && (isDivided || c.isHalfCoded && max(b.width, b.height) <= 32 ||
		!t.ExplicitMTSIntraEnabledFlag && c.mode == modeIntra && c.secondary == 0 && !c.isMatrix)
	if !isImplicit {
		return transformTypes[c.transform][0], transformTypes[c.transform][1]
	}
	if c.isHalfCoded {
		horizontal, vertical = transformSine, transformSine
		if !c.isSecond {
			if c.isHorizontal {
				vertical = transformHalf
			} else {
				horizontal = transformHalf
			}
		}
		return horizontal, vertical
	}
	if b.width >= 4 && b.width <= 16 {
		horizontal = transformSine
	}
	if b.height >= 4 && b.height <= 16 {
		vertical = transformSine
	}
	return horizontal, vertical
}

// transformBlock does the inverse transform of a block.
//
// Parameters:
//   - b: the block.
//   - horizontal, vertical: the types of the transforms.
func (t *tree) transformBlock(b *transformBlock, horizontal, vertical int) {
	c := b.coefficients
	columns, rows := b.lastX+1, b.lastY+1
	isWide, most, last := t.rangeBits > 15, int32(1)<<uint(t.rangeBits)-1, uint(5+t.rangeBits-t.depth)
	isFlat := columns == 1 && rows == 1 && horizontal == transformCosine && vertical == transformCosine
	if b.width > 1 && b.height > 1 {
		if isFlat {
			v := (c[0]*64 + 64) >> 7
			fill(c, (v*64+1<<(last-1))>>last)
			return
		}
		// The first pass needs only the columns with coefficients.
		if columns < b.width {
			for y := 1; y < rows; y++ {
				copy(c[y*columns:][:columns], c[y<<b.widthBits:])
			}
		}
		t.transform(t.turned[:], c, &transformPass{vertical, b.heightBits, columns, rows, 7, most, isWide})
		t.transform(c, t.turned[:], &transformPass{horizontal, b.widthBits, b.height, columns, last, math.MaxInt32 >> 1, isWide})
		return
	}
	last++
	if b.width == 1 {
		horizontal, columns = vertical, rows
	}
	if columns == 1 && horizontal == transformCosine {
		fill(c, (c[0]*64+1<<(last-1))>>last)
		return
	}
	t.transform(t.turned[:], c, &transformPass{horizontal, max(b.widthBits, b.heightBits), 1, columns, last, math.MaxInt32 >> 1, isWide})
	copy(c, t.turned[:])
}

// restoreColors does the inverse transform of the colors.
//
// Parameters:
//   - y, cb, cr: the residual of each plane.
//   - depth: the number of bits in a sample.
func restoreColors(y, cb, cr []int32, depth int) {
	most := int32(2)<<uint(depth) - 1
	limit := func(v int32) int32 { return min(max(v, -most-1), most) }
	for i := range y {
		green, orange := limit(cb[i]), limit(cr[i])
		base := limit(y[i]) - green>>1
		y[i] = green + base
		cb[i] = base - orange>>1
		cr[i] = orange + cb[i]
	}
}

// Intra prediction of Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavs.c and libavcodec/cavsdec.c in FFmpeg 9.1.

package cavs

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// These are the modes of the prediction for the luma.
const (
	lumaVertical = iota
	lumaHorizontal
	lumaSmooth // The mean of the two directions.
	lumaDownLeft
	lumaDownRight
	lumaSmoothHorizontal
	lumaSmoothVertical
	lumaGray
)

// lumaModes gives the function for each mode of the luma.
var lumaModes = [8]predictor{
	predictVertical, predictHorizontal, predictSmooth, predictDownLeft, predictDownRight, predictSmoothHorizontal,
	predictSmoothVertical, predictGray,
}

// chromaModes gives the function for each mode of the chroma.
var chromaModes = [7]predictor{
	predictSmooth, predictHorizontal, predictVertical, predictPlane, predictSmoothHorizontal, predictSmoothVertical, predictGray,
}

// These tables replace the modes if the pixels to the left or above are not available. A negative number shows a mode that is not
// permitted.
var (
	lumaWithoutLeft    = [8]int8{lumaVertical, -1, lumaSmoothVertical, -1, -1, lumaGray, lumaSmoothVertical, lumaGray}
	lumaWithoutAbove   = [8]int8{-1, lumaHorizontal, lumaSmoothHorizontal, -1, -1, lumaSmoothHorizontal, lumaGray, lumaGray}
	chromaWithoutLeft  = [7]int8{5, -1, 2, -1, 6, 5, 6}
	chromaWithoutAbove = [7]int8{4, 1, -1, -1, 4, 6, 6}
)

// replaceMode changes a mode for a macroblock without a neighbor. As in FFmpeg, the result is mode 0 if the mode is not permitted.
//
// Parameters:
//   - table: the new mode for each mode.
//   - mode: the mode.
func replaceMode(table []int8, mode *int8) { *mode = max(table[*mode], 0) }

// predictor predicts a block of 8x8 pixels from its neighbors.
//
// Parameters:
//   - dst, stride: gets the pixels.
//   - above: the pixels above. The first one is above to the left. The mode for down and left uses 18 pixels, and the other ones 10.
//   - left: the pixels to the left in the same order.
type predictor func(dst []byte, stride int, above, left []byte)

// fill writes a row of 8 pixels to all rows of a block.
//
// Parameters:
//   - dst, stride: gets the pixels.
//   - row: the pixels.
func fill(dst []byte, stride int, row uint64) {
	for y := range 8 {
		binary.LittleEndian.PutUint64(dst[y*stride:], row)
	}
}

// allBytes is a number with the value 1 in each byte.
const allBytes = 0x0101010101010101

// predictVertical implements predictor.
func predictVertical(dst []byte, stride int, above, _ []byte) {
	fill(dst, stride, binary.LittleEndian.Uint64(above[1:]))
}

// predictGray implements predictor.
func predictGray(dst []byte, stride int, _, _ []byte) { fill(dst, stride, 128*allBytes) }

// predictHorizontal implements predictor.
func predictHorizontal(dst []byte, stride int, _, left []byte) {
	for y, v := range left[1:9] {
		binary.LittleEndian.PutUint64(dst[y*stride:], uint64(v)*allBytes)
	}
}

// predictPlane implements predictor. The pixels are on a plane.
func predictPlane(dst []byte, stride int, above, left []byte) {
	var right, down int32
	for i := range 4 {
		right += int32(i+1) * (int32(above[5+i]) - int32(above[3-i]))
		down += int32(i+1) * (int32(left[5+i]) - int32(left[3-i]))
	}
	right, down = (17*right+16)>>5, (17*down+16)>>5
	start := (int32(above[8])+int32(left[8]))<<4 + 16
	for y := range 8 {
		row := dst[y*stride:][:8]
		for x := range row {
			row[x] = clipByte((start + int32(x-3)*right + int32(y-3)*down) >> 5)
		}
	}
}

// smooth applies a filter to a line of pixels.
//
// Parameters:
//   - dst: gets the results for the pixels from the second one.
//   - line: the pixels. There are two more than in dst.
func smooth(dst []uint32, line []byte) {
	line = line[:len(dst)+2]
	for i := range dst {
		dst[i] = (uint32(line[i]) + 2*uint32(line[i+1]) + uint32(line[i+2]) + 2) >> 2
	}
}

// predictSmooth implements predictor.
func predictSmooth(dst []byte, stride int, above, left []byte) {
	var a, l [8]uint32
	smooth(a[:], above)
	smooth(l[:], left)
	for y := range l {
		row := dst[y*stride:][:8]
		for x := range row {
			row[x] = byte((a[x] + l[y]) >> 1)
		}
	}
}

// predictSmoothHorizontal implements predictor.
func predictSmoothHorizontal(dst []byte, stride int, _, left []byte) {
	var l [8]uint32
	smooth(l[:], left)
	for y, v := range l {
		binary.LittleEndian.PutUint64(dst[y*stride:], uint64(v)*allBytes)
	}
}

// predictSmoothVertical implements predictor.
func predictSmoothVertical(dst []byte, stride int, above, _ []byte) {
	var a [8]uint32
	smooth(a[:], above)
	var row [8]byte
	for x, v := range a {
		row[x] = byte(v)
	}
	fill(dst, stride, binary.LittleEndian.Uint64(row[:]))
}

// predictDownLeft implements predictor.
func predictDownLeft(dst []byte, stride int, above, left []byte) {
	var a, l [16]uint32
	smooth(a[:], above)
	smooth(l[:], left)
	var line [15]byte
	for i := range line {
		line[i] = byte((a[i+1] + l[i+1]) >> 1)
	}
	for y := range 8 {
		copy(dst[y*stride:][:8], line[y:])
	}
}

// predictDownRight implements predictor.
func predictDownRight(dst []byte, stride int, above, left []byte) {
	var a, l [7]uint32
	smooth(a[:], above)
	smooth(l[:], left)
	var line [15]byte // The values on the diagonals, from the bottom to the top.
	line[7] = byte((uint32(left[1]) + 2*uint32(above[0]) + uint32(above[1]) + 2) >> 2)
	for i := range a {
		line[8+i], line[6-i] = byte(a[i]), byte(l[i])
	}
	for y := range 8 {
		copy(dst[y*stride:][:8], line[7-y:])
	}
}

// intraState has the information for the prediction from the neighbors. The pixels are from before the loop filter.
type intraState struct {
	modes      []int8  // The modes of the luma in the row above. There are two for each macroblock.
	aboveModes [2]int8 // The modes of the blocks above the macroblock.
	leftModes  [2]int8 // The modes of the blocks to the left.

	above   [3][]byte // The last rows of the macroblocks above.
	left    [3][26]byte
	half    [26]byte // The pixels to the left of the second column of blocks.
	corners [3]byte  // The pixels above to the left of the macroblock.
}

// The planes have different distances between the pixels of two macroblocks in intraState.above. In the chroma, there is one more
// pixel at each side of a macroblock.
const chromaPitch = 10

// setSize makes the lists.
//
// Parameters:
//   - width: the number of macroblocks in a row.
func (s *intraState) setSize(width int) {
	s.modes = make([]int8, 2*width)
	s.above = [3][]byte{make([]byte, (width+1)*macroblockSize), make([]byte, width*chromaPitch), make([]byte, width*chromaPitch)}
}

// clearLeftModes sets the modes to the left to unavailable.
func (s *intraState) clearLeftModes() { s.leftModes = [2]int8{unavailable, unavailable} }

// setDefaultModes sets the modes of a macroblock with motion for its neighbors.
func (d *decoder) setDefaultModes() {
	mode := int8(lumaSmooth)
	if d.isNewRevision {
		mode = unavailable
	}
	d.leftModes = [2]int8{mode, mode}
	copy(d.modes[2*d.x:], d.leftModes[:])
}

// repeatLast copies a pixel to all pixels after it.
//
// Parameters:
//   - line: the pixels. The first one is correct.
func repeatLast(line []byte) {
	pixel := line[0]
	for i := range line {
		line[i] = pixel
	}
}

// lumaNeighbors returns the pixels around a block of the luma.
//
// Parameters:
//   - i: the number of the block.
//   - above: memory for the pixels above.
func (d *decoder) lumaNeighbors(i int, above *[18]byte) (left []byte) {
	pix, stride := d.target(0)
	row := d.intraState.above[0][d.x*macroblockSize:]
	switch i {
	case 0:
		left = d.left[0][:]
		left[0] = left[1]
		repeatLast(left[16:])
		copy(above[1:], row[:16])
		above[17], above[0] = above[16], above[1]
		if d.neighbors&(hasLeft|hasAbove) == hasLeft|hasAbove {
			left[0], above[0] = d.corners[0], d.corners[0]
		}
	case 1:
		left = d.half[:]
		for y := range 8 {
			left[y+1] = pix[7+y*stride]
		}
		repeatLast(left[8:18])
		left[0] = left[1]
		copy(above[1:], row[8:16])
		if d.neighbors&hasAboveRight != 0 {
			copy(above[9:], row[16:24])
			above[17] = above[16]
		} else {
			repeatLast(above[8:])
		}
		if above[0] = above[1]; d.neighbors&hasAbove != 0 {
			left[0], above[0] = row[7], row[7]
		}
	case 2:
		left = d.left[0][8:]
		copy(above[1:], pix[7*stride:][:16])
		above[17], above[0] = above[16], above[1]
		if d.neighbors&hasLeft != 0 {
			above[0] = left[0]
		}
	case 3:
		left = d.half[8:]
		for y := range 8 {
			left[y+1] = pix[7+(y+8)*stride]
		}
		repeatLast(left[8:])
		copy(above[:], pix[7+7*stride:][:9])
		repeatLast(above[8:])
	}
	return left
}

// chromaNeighbors returns the pixels around a block of the chroma.
//
// Parameters:
//   - plane: the number of the plane.
func (d *decoder) chromaNeighbors(plane int) (above, left []byte) {
	above, left = d.intraState.above[plane][d.x*chromaPitch:], d.left[plane][:chromaPitch]
	left[9] = left[8]
	if above[9] = above[8]; d.neighbors&hasAboveRight != 0 {
		above[9] = above[11]
	}
	if d.neighbors&(hasLeft|hasAbove) == hasLeft|hasAbove {
		above[0], left[0] = d.corners[plane], d.corners[plane]
	} else {
		above[0], left[0] = above[1], left[1]
	}
	return above, left
}

// readModes reads the modes of the four blocks of the luma and of the chroma.
func (d *decoder) readModes() (luma [4]int8, chroma int8, err error) {
	for i := range luma {
		left, above := d.leftModes[i>>1], d.aboveModes[i&1]
		if i&1 != 0 {
			left = luma[i-1]
		}
		if i >= 2 {
			above = luma[i-2]
		}
		mode := min(left, above)
		if mode == unavailable {
			mode = lumaSmooth
		}
		if !d.r.Flag() {
			other := int8(d.r.Bits(2))
			if other >= mode {
				other++
			}
			mode = other
		}
		luma[i] = mode
	}
	code := readCode(&d.r, 0)
	if uint(code) >= uint(len(chromaModes)) {
		return luma, 0, picture.Invalid("prediction mode of the chroma")
	}
	chroma = int8(code)
	d.leftModes = [2]int8{luma[1], luma[3]}
	copy(d.modes[2*d.x:], luma[2:])
	if d.neighbors&hasLeft == 0 {
		replaceMode(lumaWithoutLeft[:], &luma[0])
		replaceMode(lumaWithoutLeft[:], &luma[2])
		replaceMode(chromaWithoutLeft[:], &chroma)
	}
	if d.neighbors&hasAbove == 0 {
		replaceMode(lumaWithoutAbove[:], &luma[0])
		replaceMode(lumaWithoutAbove[:], &luma[1])
		replaceMode(chromaWithoutAbove[:], &chroma)
	}
	return luma, chroma, nil
}

// decodeIntra decodes a macroblock without motion.
//
// Parameters:
//   - code: the number of the pattern of the blocks with coefficients, or a negative number if it is in the stream.
func (d *decoder) decodeIntra(code int) error {
	d.startMacroblock()
	luma, chroma, err := d.readModes()
	if err != nil {
		return err
	}
	pattern, err := d.readPattern(&intraPatterns, code)
	if err != nil {
		return err
	}
	pix, stride := d.target(0)
	for i, mode := range luma {
		dst := pix[i&1*8+i>>1*8*stride:]
		var above [18]byte
		left := d.lumaNeighbors(i, &above)
		lumaModes[mode](dst, stride, above[:], left)
		if pattern&(1<<i) == 0 {
			continue
		}
		if err := d.addResidual(intraSets, 1, d.quantizer, dst, stride); err != nil {
			return err
		}
	}
	for i := 1; i <= 2; i++ {
		dst, stride := d.target(i)
		above, left := d.chromaNeighbors(i)
		chromaModes[chroma](dst, stride, above, left)
	}
	if err := d.addChromaResidual(pattern); err != nil {
		return err
	}
	d.filter(kindIntra)
	d.setBothDirections(isIntra)
	if d.kind != avutil.PictureB {
		d.lastKinds[d.index] = kindIntra
	}
	return nil
}

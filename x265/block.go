// The blocks of pixels in the x265 encoder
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

// Ported to Go from common/yuv.cpp and common/shortyuv.cpp in x265 4.2, commit e444744c.

package x265

// block has the pixels, or the differences of pixels, of one coding unit in all planes.
type block[T any] struct {
	size           int // The size of the plane for the brightness. This is also the distance between two rows.
	planes         [3][]T
	strides        [3]int
	shiftX, shiftY int
	count          int // The number of planes.
}

// newBlock returns an empty block.
//
// Parameters:
//   - size: The size of the coding unit.
//   - format: The format of the color planes.
func newBlock[T any](size, format int) *block[T] {
	b := &block[T]{size: size, shiftX: chromaShiftX(format), shiftY: chromaShiftY(format), count: 1}
	b.planes[0], b.strides[0] = make([]T, size*size), size
	if format != chroma400 {
		b.count = 3
		for i := 1; i < 3; i++ {
			b.strides[i] = size >> b.shiftX
			b.planes[i] = make([]T, b.strides[i]*(size>>b.shiftY))
		}
	}
	return b
}

// at returns the position of a unit of 4x4 pixels in a plane.
//
// Parameters:
//   - plane: The number of the plane.
//   - part: The position of the unit.
func (b *block[T]) at(plane, part int) int {
	x, y := int(zscanToX[part]), int(zscanToY[part])
	if plane != 0 {
		x, y = x>>b.shiftX, y>>b.shiftY
	}
	return y*b.strides[plane] + x
}

// from returns the values of a plane that start at a unit of 4x4 pixels.
//
// Parameters:
//   - plane, part: Refer to at.
func (b *block[T]) from(plane, part int) []T { return b.planes[plane][b.at(plane, part):] }

// area returns the size of a part in a plane.
//
// Parameters:
//   - plane: The number of the plane.
//   - width, height: The size in the plane for the brightness.
func (b *block[T]) area(plane, width, height int) (int, int) {
	if plane != 0 {
		return width >> b.shiftX, height >> b.shiftY
	}
	return width, height
}

// copyAll copies a block of the same size.
//
// Parameters:
//   - src: The source.
func (b *block[T]) copyAll(src *block[T]) {
	for i := range b.count {
		copy(b.planes[i], src.planes[i])
	}
}

// copyPlanes copies a square of pixels between two blocks.
//
// Parameters:
//   - dst, to: The output and the position of the first unit in it.
//   - src, from: The input and the position of the first unit in it.
//   - size: The size of the square in the plane for the brightness.
//   - first, last: The range of the planes. The last plane is not in the range.
func copyPlanes[D, S integer](dst *block[D], to int, src *block[S], from, size, first, last int) {
	for i := first; i < min(last, src.count); i++ {
		w, h := src.area(i, size, size)
		convertBlock(dst.from(i, to), dst.strides[i], src.from(i, from), src.strides[i], w, h)
	}
}

// loadBlock copies a coding unit from a picture.
//
// Parameters:
//   - dst: The output.
//   - src: The picture.
//   - x, y: The position of the coding unit in the picture.
func loadBlock[P sample](dst *block[P], src *picture[P], x, y int) {
	for i := range dst.count {
		w, h := dst.area(i, dst.size, dst.size)
		from := &src.planes[i]
		copyBlock(dst.planes[i], dst.strides[i], from.pix[src.at(i, x, y):], from.stride, w, h)
	}
}

// storeBlock copies a coding unit to a picture.
//
// Parameters:
//   - dst: The picture.
//   - x, y: The position of the coding unit in the picture.
//   - src: The coding unit.
func storeBlock[P sample](dst *picture[P], x, y int, src *block[P]) {
	for i := range src.count {
		w, h := src.area(i, src.size, src.size)
		to := &dst.planes[i]
		copyBlock(to.pix[dst.at(i, x, y):], to.stride, src.planes[i], src.strides[i], w, h)
	}
}

// subtractBlocks calculates the difference between the source and a prediction.
//
// Parameters:
//   - dst: The output.
//   - source, prediction: The two blocks.
func subtractBlocks[P sample](dst *block[int16], source, prediction *block[P]) {
	for i := range dst.count {
		w, h := dst.area(i, dst.size, dst.size)
		fastest[P]().subtract(dst.planes[i], dst.strides[i], source.planes[i], source.strides[i], prediction.planes[i], prediction.strides[i], w, h)
	}
}

// addBlocks calculates the sum of a prediction and a residual.
//
// Parameters:
//   - dst: The output.
//   - prediction, residual: The two blocks.
//   - limit: The largest value of a pixel.
func addBlocks[P sample](dst, prediction *block[P], residual *block[int16], limit int) {
	for i := range dst.count {
		w, h := dst.area(i, dst.size, dst.size)
		fastest[P]().addResidual(dst.planes[i], dst.strides[i], prediction.planes[i], prediction.strides[i],
			residual.planes[i], residual.strides[i], w, h, limit)
	}
}

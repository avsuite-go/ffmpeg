// Planes and wavelet transform of the CineForm codec
// Copyright (c) 2015-2016 Kieran Kunhya <kieran@kunhya.com>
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

// Ported to Go from libavcodec/cfhd.c in FFmpeg 9.1.

package cineform

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const (
	bayerPlanes  = 4
	mostBands    = 17 // The number of bands in a plane of a group of two pictures.
	leastSize    = 3  // The smallest number of rows and columns in a band.
	spatialSteps = 3
	largest      = spatialSteps - 1 // The step with the largest bands.
)

// The bands of a step. The band low is the result of the step before it.
const (
	low = iota
	horizontal
	vertical
	diagonal
)

// The groups of bands. A group of two pictures has the groups first to second, and the other pictures have the first three.
const (
	first         = iota
	middle        // In the first picture, or in the sum of two pictures.
	last          // Only if there is no second picture.
	difference    // The step middle for the difference of the two pictures. It also has a band low.
	secondPicture // The step last for the second picture.
	firstPicture  // The step last for the first picture.
)

// groups has the number of the first band for each group, as if the group had a band low.
var groups = [...]int{first: 0, middle: 3, last: 6, difference: 7, secondPicture: 10, firstPicture: 13}

// bandInfo has the size of a band.
type bandInfo struct {
	columns, rows int // The size of the memory.
	width, height int
	stride        int // The distance between two rows of the coefficients.
	isRead        bool
}

// isCorrect tells if the band has a size that is possible.
//
// Parameters:
//   - stride: the distance between two rows of the other bands in the same step.
func (b *bandInfo) isCorrect(stride int) bool {
	return b.width >= leastSize && b.height >= leastSize && b.width <= b.columns && b.height <= b.rows && stride > 0
}

// plane has the coefficients of a plane. The layout of the memory is the same as in the C version, because the bands of damaged
// pictures can have parts of other bands.
type plane struct {
	width, height int
	coefficients  []int16
	work          []int16 // The samples between the steps.
	areas         [spatialSteps]int
	starts        [mostBands]int // The position of each band in the coefficients.
	bands         [2 * spatialSteps][4]bandInfo
}

// newPlane makes the memory.
//
// Parameters:
//   - width, height: the size of the plane.
//   - isGroup: the plane has two pictures.
func newPlane(width, height int, isGroup bool) (*plane, error) {
	const (
		blockSize = 8
		padding   = 64
	)
	p := &plane{width: width, height: height}
	columns, rows := (width/8+blockSize-1)&^(blockSize-1)+padding, (height+blockSize-1)/blockSize
	if err := avutil.CheckImageSize(2*columns, height); err != nil {
		return nil, picture.Invalid("size of the picture")
	}
	for i := range p.areas {
		p.areas[i] = columns * rows << (2 * i)
	}
	size := 4 * p.areas[largest]
	steps := []int{0, 1, 2}
	if isGroup {
		size *= 2
		steps = []int{0, 1, 1, 2, 2, 2}
	}
	p.coefficients, p.work = make([]int16, size), make([]int16, size)
	for i, step := range steps {
		for j := range p.bands[i] {
			p.bands[i][j].columns, p.bands[i][j].rows = columns<<step, rows<<step
		}
	}
	// In the memory, the band vertical is the second one.
	place := func(group, start, step int) {
		p.starts[groups[group]+horizontal] = start + 2*p.areas[step]
		p.starts[groups[group]+vertical] = start + p.areas[step]
		p.starts[groups[group]+diagonal] = start + 3*p.areas[step]
	}
	place(first, 0, 0)
	place(middle, 0, 1)
	if !isGroup {
		place(last, 0, 2)
		return p, nil
	}
	p.starts[groups[difference]] = size / 2
	place(difference, size/2, 1)
	place(secondPicture, size/2, 2)
	place(firstPicture, 0, 2)
	return p, nil
}

// band returns the coefficients of a band.
//
// Parameters:
//   - group: the group of the band.
//   - kind: the band in the group.
//   - stride: the distance between two rows.
func (p *plane) band(group, kind, stride int) samples {
	return samples{p.coefficients[p.starts[groups[group]+kind]:], stride}
}

// joinStep does a step of the transform.
//
// Parameters:
//   - dst: gets the samples. It can be the same as in.
//   - in: the band low.
//   - group: the group of the other bands.
//   - step: the number of the step.
//   - size: a band with the size.
//   - stride: the distance between two rows of the other bands.
func (p *plane) joinStep(dst []int16, in samples, group, step int, size *bandInfo, stride int) {
	top, bottom := samples{p.work, size.columns}, samples{p.work[2*p.areas[step]:], size.columns}
	p.joinHalf(top, bottom, in, group, size, stride)
	joinColumns(samples{dst, size.columns}, top, bottom, size.width, 2*size.height)
}

// joinHalf does the vertical part of a step.
//
// Parameters:
//   - lowHalf, highHalf: get the samples for the horizontal part.
//   - in, group, size, stride: refer to joinStep.
func (p *plane) joinHalf(lowHalf, highHalf, in samples, group int, size *bandInfo, stride int) {
	joinRows(lowHalf, in, p.band(group, vertical, stride), size.width, size.height)
	joinRows(highHalf, p.band(group, horizontal, stride), p.band(group, diagonal, stride), size.width, size.height)
}

// joinFieldHalf does the horizontal part of the last step of an interlaced picture. The parameters are the same as for joinHalf. The
// output has the sums and the differences of the fields.
func (p *plane) joinFieldHalf(lowHalf, highHalf, in samples, group int, size *bandInfo, stride int) {
	joinColumns(lowHalf, in, p.band(group, horizontal, stride), size.width, size.height)
	joinColumns(highHalf, p.band(group, vertical, stride), p.band(group, diagonal, stride), size.width, size.height)
}

// scale multiplies samples by 4.
//
// Parameters:
//   - data: the samples.
//   - size: the band before the step that made the samples.
func scale(data []int16, size *bandInfo) {
	for y := range 2 * size.height {
		row := data[2*y*size.columns:][:2*size.width]
		for x := range row {
			row[x] *= 4
		}
	}
}

// halves returns the parts of the memory for the input of the last horizontal or temporal filter.
//
// Parameters:
//   - isSecond: selects the second picture.
func (p *plane) halves(isSecond bool) (lowHalf, highHalf samples) {
	start, size := 0, &p.bands[len(p.bands)-2][1]
	if isSecond {
		start = 4 * p.areas[largest]
	}
	if size.columns == 0 {
		size = &p.bands[largest][1]
	}
	return samples{p.work[start:], size.columns}, samples{p.work[start+2*p.areas[largest]:], size.columns}
}

// transform does all steps before the last filter.
//
// Parameters:
//   - isGroup: refer to newPlane.
//   - isProgressive: the rows are not from two fields.
//   - depth: the number of bits in a sample.
//
// The result is false if the size of a band is not correct.
func (p *plane) transform(isGroup, isProgressive bool, depth int) bool {
	// The first and the second step.
	size, stride := &p.bands[0][0], p.bands[0][1].stride
	if !size.isCorrect(stride) || p.bands[0][1].width > p.bands[0][1].columns {
		return false
	}
	lowHalf, highHalf := p.halves(false)
	out := p.coefficients
	if isGroup {
		out = highHalf.data // The next picture can use the coefficients again.
	}
	p.joinStep(out, samples{p.coefficients, size.width}, first, 0, size, stride)
	if depth == 12 {
		scale(out, size)
	}
	size = &p.bands[1][1]
	if !size.isCorrect(size.stride) {
		return false
	}
	p.joinStep(out, samples{out, size.columns}, middle, 1, size, size.stride)
	scale(out, size)

	joinHalf := p.joinHalf
	if !isProgressive {
		joinHalf = p.joinFieldHalf
	}
	if !isGroup {
		size = &p.bands[largest][1]
		if !size.isCorrect(size.stride) || 2*size.width > p.width {
			return false
		}
		joinHalf(lowHalf, highHalf, samples{out, size.columns}, last, size, size.stride)
		return true
	}

	// Two pictures have a sum and a difference.
	secondLow, secondHigh := p.halves(true)
	p.joinStep(secondHigh.data, p.band(difference, low, size.stride), difference, 1, size, size.stride)
	size = &p.bands[4][1]
	if !size.isCorrect(size.stride) || 2*size.width > p.width {
		return false
	}
	for y := range size.height {
		a, b := highHalf.row(y)[:size.width], secondHigh.row(y)[:size.width]
		for x, sum := range a {
			a[x], b[x] = int16((int32(sum)-int32(b[x]))/2), int16((int32(sum)+int32(b[x]))/2)
		}
	}
	joinHalf(lowHalf, highHalf, highHalf, firstPicture, size, size.stride)
	joinHalf(secondLow, secondHigh, secondHigh, secondPicture, size, size.stride)
	return true
}

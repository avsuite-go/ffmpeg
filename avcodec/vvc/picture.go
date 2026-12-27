// VVC pictures
// Copyright (C) 2023 Nuo Mi
// Copyright (C) 2021 Nuo Mi
// Copyright (C) 2022 Xu Mu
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

// Ported to Go from libavcodec/vvc/refs.c and libavcodec/vvc/dec.c in FFmpeg 9.1.

package vvc

import (
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avcodec/h26x"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/progress"
)

// sample is the type of one value in a picture: uint8 for a depth of 8 bits, and uint16 for the other depths.
type sample interface{ ~uint8 | ~uint16 }

// area is a rectangle of samples in a plane or in a temporary buffer.
type area[P sample] struct {
	pix    []P // The samples, from the first one of the rectangle.
	stride int // The distance between two rows.
}

// block returns the area as a block for the package h26x.
func (a area[P]) block() h26x.Block[P] { return h26x.Block[P]{Pix: a.pix, Stride: a.stride} }

// limit changes a number to the nearest value that is possible for a sample.
//
// Parameters:
//   - v: the number.
//   - most: the largest value of a sample.
func limit[P sample](v, most int32) P { return P(min(max(v, 0), most)) }

// samples has the values of the planes. Only one of the lists contains data.
type samples struct {
	bytes [3][]uint8
	words [3][]uint16 // For depths of more than 8 bits.
}

// samplesOf returns the planes with a specified type.
//
// Parameters:
//   - s: the samples. Their depth must agree with the type.
func samplesOf[P sample](s *samples) *[3][]P {
	if unsafe.Sizeof(P(0)) == 1 {
		return (*[3][]P)(unsafe.Pointer(&s.bytes))
	}
	return (*[3][]P)(unsafe.Pointer(&s.words))
}

// These are the reasons to keep a picture.
const (
	keepForOutput = 1 << iota // The user does not have the picture yet.
	keepNear                  // It is a short-term reference.
	keepFar                   // It is a long-term reference.
	keepSearch                // The references of the current picture are not complete, and this can be one of them.
	keepFirst                 // The user must get the picture before the buffer is full. This is not a reason to keep it.
	damaged                   // The picture depends on an absent picture. This is not a reason to keep it.
)

// vectorPadding is the number of samples after each plane. Thus the kernels can read complete vectors.
const vectorPadding = 64

// picture is a decoded picture with the data that other pictures need for their prediction.
type picture struct {
	samples
	rows       progress.Rows // The complete rows of luma.
	motionRows progress.Rows // The rows of luma with complete motion.
	buffer     *avutil.Buffer
	strides    [3]int       // In samples.
	frame      avutil.Frame // The properties for the user.

	discard  bool // The user does not get the picture.
	layout   *layout
	order    int32     // The position in the output sequence.
	sequence uint8     // The number of the coded sequence.
	keep     uint8     // The reasons to keep the picture.
	jobs     int       // The number of incomplete pictures that use this picture. It includes the picture itself, and the output.
	window   rectangle // The part that the scaling of the references uses.

	collocated *picture         // The picture from which this picture predicts its motion, or nil.
	motion     []motion         // For each unit of 4x4 samples. It includes the refinement of the decoder.
	lists      []referenceLists // The references of each slice.
	owners     []uint16         // The index in lists, for each coding tree block.
}

// allocate gives the picture the memory for a format. The picture must not have a buffer.
//
// Parameters:
//   - l: the format.
func (p *picture) allocate(l *layout) {
	const alignment = 64
	size := 1
	if l.depth > 8 {
		size = 2
	}
	var lengths [3]int
	total := 0
	p.layout = l
	p.frame = avutil.Frame{PixelFormat: l.format, Width: l.width, Height: l.height}
	for plane := range l.planes {
		width, height := l.planeSize(plane)
		p.strides[plane] = (width + alignment - 1) &^ (alignment - 1)
		lengths[plane] = p.strides[plane] * height * size
		p.frame.Linesize[plane] = p.strides[plane] * size
		total += lengths[plane] + vectorPadding*size
	}
	p.buffer = avutil.NewBuffer(total)
	p.samples = samples{}
	all := p.buffer.Data
	p.frame.Data = make([][]byte, l.planes)
	for plane, length := range lengths[:l.planes] {
		data := all[:length+vectorPadding*size]
		all = all[len(data):]
		p.frame.Data[plane] = data[:length:length]
		if size == 1 {
			p.bytes[plane] = data
		} else {
			p.words[plane] = unsafe.Slice((*uint16)(unsafe.Pointer(&data[0])), len(data)/2)
		}
	}
	w, stepX, stepY := &l.pps.ScalingWindow, 1<<l.shiftX[planeCb], 1<<l.shiftY[planeCb]
	p.window = rectangle{w.LeftOffset * stepX, w.TopOffset * stepY, 0, 0}
	p.window.width = l.width - p.window.x - w.RightOffset*stepX
	p.window.height = l.height - p.window.y - w.BottomOffset*stepY
	p.motion = cleared(p.motion, l.unitColumns*l.unitRows)
	p.owners = cleared(p.owners, l.columns*l.rows)
	p.lists, p.collocated = nil, nil
	p.rows.Reset()
	p.motionRows.Reset()
}

// release gives the memory of the samples back.
func (p *picture) release() {
	if p.buffer != nil {
		p.buffer.Release()
		p.buffer = nil
	}
}

// complete tells the other goroutines that they must not wait for the picture.
func (p *picture) complete() {
	p.motionRows.Report(progress.All)
	p.rows.Report(progress.All)
}

// fill gives all samples the value in the middle.
//
// Parameters:
//   - depth: the number of bits in a sample.
func (p *picture) fill(depth int) {
	for plane := range p.bytes {
		fill(p.bytes[plane], 1<<uint(depth-1))
		fill(p.words[plane], 1<<uint(depth-1))
	}
}

// fill gives all elements of a list the same value.
//
// Parameters:
//   - list: the list.
//   - value: the value.
func fill[T any](list []T, value T) {
	for i := range list {
		list[i] = value
	}
}

// cleared returns a list that contains zeros. It uses the memory of a different list if that is large enough.
//
// Parameters:
//   - list: the other list.
//   - size: the number of elements.
func cleared[T any](list []T, size int) []T {
	if cap(list) < size {
		return make([]T, size)
	}
	list = list[:size]
	clear(list)
	return list
}

// reference is an element of a list of references.
type reference struct {
	picture        *picture
	order          int32 // The position of the picture in the output sequence.
	far            bool  // The picture is a long-term reference.
	isScaled       bool  // The size of the picture is different from that of the current picture.
	scaleX, scaleY int   // The size of the reference divided by the size of the current picture, with 14 bits after the point.
}

// referenceLists has the two lists of references of a slice.
type referenceLists struct {
	counts [2]int
	lists  [2][mostListed]reference
}

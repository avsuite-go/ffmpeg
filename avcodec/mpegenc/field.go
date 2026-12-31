// Motion search for the encoders of other packages
// Copyright (c) 2000, 2001 Fabrice Bellard
// Copyright (c) 2002-2004 Michael Niedermayer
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

// Ported to Go from libavcodec/motion_est.c and libavcodec/svq1enc.c in FFmpeg 9.1.

package mpegenc

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// MotionOptions has the names of the options for [NewMotionField]. The descriptor of the encoder must have them.
var MotionOptions = slices.Clone(optionNames)

// Plane is one plane of a picture with a border.
type Plane struct {
	Pixels []byte // The pixels start with the first row and column of the picture.
	Stride int    // The distance between two rows.
}

// Vector is a motion vector. The unit is half a pixel.
type Vector struct{ X, Y int }

// MotionField finds the motion between two versions of one plane. The encoders in different packages use it. A macroblock has 16x16
// pixels, and the vectors do not go out of the picture.
type MotionField struct{ slice *slice }

// NewMotionField makes the memory for a plane.
//
// Parameters:
//   - width, height: the size of the plane.
//   - o: the options of the user.
func NewMotionField(width, height int, o *avutil.Options) (*MotionField, error) {
	s, err := newSearcher(width, height, o)
	if err != nil {
		return nil, err
	}
	s.current, s.previous = s.newPicture(), s.newPicture()
	return &MotionField{slice: s}, nil
}

// newSearcher makes the state for a motion search in one plane. The other parts of an encoder have no function in it.
//
// Parameters: refer to [NewMotionField].
func newSearcher(width, height int, o *avutil.Options) (*slice, error) {
	makeH263Tables()
	e := &encoder{properties: properties{vectorCosts: &h263VectorCosts, smallestRange: 8}, options: readOptions(o), messages: o}
	used := &e.options
	used.bPictures, used.flags, used.own, used.intraPenalty = 0, 0, 0, 0 // These options are only for MPEG.
	for _, method := range [3]*comparison{&used.compareFull, &used.compareSub, &used.compareFinal} {
		*method &^= compareChroma
		switch *method {
		case compareDCT, comparePSNR, compareBits, compareRate, compareDCTMax:
			return nil, errComparison // These methods need the format of the macroblocks.
		}
	}
	e.width, e.height, e.kind = width, height, avutil.PictureP
	e.mbWidth, e.mbHeight = (width+15)/16, (height+15)/16
	e.mbCount, e.mbStride, e.blockStride, e.vectorShift = e.mbWidth*e.mbHeight, e.mbWidth+1, 2*e.mbWidth+1, 1
	row := newPlane(16*e.mbWidth, 1)
	e.stride, e.chromaStride = row.stride, row.stride
	if err := e.setComparers(); err != nil {
		return nil, err
	}
	e.allocate(1)
	s := e.slices[0]
	s.searchCodes = [2]int{1, 1}
	return s, nil
}

// setLambda sets the weight of one bit in the scores of a search.
//
// Parameters:
//   - lambda: the Lagrange factor.
func (s *slice) setLambda(lambda int) {
	s.lambda, s.lambda2 = lambda, (lambda*lambda+lambdaScale/2)>>lambdaShift
	s.qscale = (lambda*139 + lambdaScale*64) >> (lambdaShift + 7)
	s.motion.sceneChange, s.motion.diameter = 0, s.options.diameter
}

// view returns a plane for a different package.
func (p *plane) view() Plane { return Plane{Pixels: p.at(0, 0), Stride: p.stride} }

// Source returns the pixels of the current plane before the compression. The size is a multiple of the size of a macroblock.
func (f *MotionField) Source() Plane { return f.slice.current.source[0].view() }

// Decoded returns the pixels of the current plane that the decoder shows.
func (f *MotionField) Decoded() Plane { return f.slice.current.planes[0].view() }

// Reference returns the pixels of the last plane that the decoder shows.
func (f *MotionField) Reference() Plane { return f.slice.previous.planes[0].view() }

// Load copies the pixels of a plane to [MotionField.Source] and makes them the current ones. The pixels at the edges fill the last
// macroblocks. The last plane becomes the reference.
//
// Parameters:
//   - src: the plane.
func (f *MotionField) Load(src Plane) {
	e := f.slice.encoder
	e.current.planes[0], e.previous.planes[0] = e.previous.planes[0], e.current.planes[0]
	e.current.source[0].load(src, e.width, e.height)
}

// load copies the pixels of a plane from a different package. It repeats the pixels at the edges.
//
// Parameters:
//   - src: the plane.
//   - width, height: its size.
func (p *plane) load(src Plane, width, height int) {
	for y := range height {
		copy(p.at(0, y)[:width], src.Pixels[y*src.Stride:])
	}
	p.extend(width, height)
}

// Find finds the vectors for all macroblocks.
//
// Parameters:
//   - lambda: the Lagrange factor for the cost of a bit.
func (f *MotionField) Find(lambda int) {
	s := f.slice
	s.setLambda(lambda)
	s.endY = 0 // As in FFmpeg, the search does not use the old vectors of the row below.
	for y := range s.mbHeight {
		s.findRow(y, y == 0)
	}
	s.removeLong(s.vectors.inter, nil, 0, 1, candidateInter, false)
}

// MotionBlock is the result for a macroblock.
type MotionBlock struct {
	CanBeIntra, CanBeInter bool // The types that the encoder must try.
	Vector, Predicted      Vector
}

// Block returns the result for a macroblock, without the predicted vector.
//
// Parameters:
//   - x, y: the position in macroblocks.
func (f *MotionField) Block(x, y int) MotionBlock {
	e := f.slice.encoder
	v, kinds := e.current.vectors[e.blockIndexes(x, y)[0]], e.candidates[e.mbIndex(x, y)]
	return MotionBlock{CanBeIntra: kinds&candidateIntra != 0, CanBeInter: kinds&candidateInter != 0, Vector: Vector{int(v.x), int(v.y)}}
}

// Predict makes a macroblock the current one and returns its predicted vector. The encoder must call it for each macroblock in the
// sequence of the bitstream, because the result depends on the calls of [MotionField.RemoveVector].
//
// Parameters:
//   - x, y: the position in macroblocks.
func (f *MotionField) Predict(x, y int) Vector {
	s := f.slice
	s.startRow(y)
	s.setPosition(x)
	s.firstLine = y == 0
	v := s.predictVector(0)
	return Vector{v.x, v.y}
}

// RemoveVector sets the vector of the current macroblock to zero, because the macroblock does not use it.
func (f *MotionField) RemoveVector() { f.slice.setBlockVectors(vector{}) }

// Write writes the difference between the vector and its prediction with the codes of H.263.
//
// Parameters:
//   - w: the output.
func (b *MotionBlock) Write(w *bitio.Writer) {
	writeVector(w, point{b.Vector.X - b.Predicted.X, b.Vector.Y - b.Predicted.Y}, 1, h263VectorBits)
}

// Size returns the number of bits that [MotionBlock.Write] writes.
func (b *MotionBlock) Size() (bits int) {
	for _, v := range [2]int{b.Vector.X - b.Predicted.X, b.Vector.Y - b.Predicted.Y} {
		const unused = 64 - h263VectorBits
		v = v << unused >> unused
		bits += int(mpegtables.VectorCodes[absolute(v)].Length)
		if v != 0 {
			bits++
		}
	}
	return bits
}

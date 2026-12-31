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

// Ported to Go from libavcodec/motion_est.c and libavcodec/snowenc.c in FFmpeg 9.1.

package mpegenc

import (
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// SearchMargin is the number of pixels that a block can be out of the picture in [BlockSearch]. The filter for the positions between the
// pixels uses three more pixels.
const SearchMargin = 13

// BlockMover copies a block that moves by a part of a pixel. Thus an encoder can use its own filter.
//
// Parameters:
//   - dst: gets the block.
//   - src: the pixels. It has the block at full pixels, and the pixels around it.
//   - at: the index of the first pixel of the block in src.
//   - stride: the distance between two rows of dst and src.
//   - size: the number of columns and rows.
//   - right, down: the part of a pixel, in quarters.
type BlockMover func(dst, src []byte, at, stride, size, right, down int)

// BlockSearch finds the motion of single blocks. An encoder can use its result for a block before it searches for the next one. The blocks
// have 16x16 or 8x8 pixels.
type BlockSearch struct {
	slice      *slice
	source     plane
	draft      plane
	references []plane // The first one is the last picture.
}

// NewBlockSearch makes the memory for a plane.
//
// Parameters:
//   - width, height: the size of the plane.
//   - references: the number of the pictures before the current one that the search can use.
//   - move: the filter for parts of a pixel.
//   - hasQuarters: true if the unit of the vectors is a quarter of a pixel, or false if it is half a pixel.
//   - o: the options of the user. Refer to [MotionOptions].
func NewBlockSearch(width, height, references int, move BlockMover, hasQuarters bool, o *avutil.Options) (*BlockSearch, error) {
	s, err := newSearcher(width, height, o)
	if err != nil {
		return nil, err
	}
	s.options.predictors, s.endY = 0, 0 // The search has no vectors of other blocks.
	if s.move, s.quarter = move, hasQuarters; hasQuarters {
		s.vectorShift = 2
	}
	b := &BlockSearch{slice: s, references: make([]plane, references)}
	for _, p := range append([]*plane{&b.source, &b.draft}, pointers(b.references)...) {
		*p = newPlane(16*s.mbWidth, 16*s.mbHeight)
	}
	return b, nil
}

// pointers returns the addresses of the elements of a list.
//
// Parameters:
//   - list: the list.
func pointers[T any](list []T) []*T {
	all := make([]*T, len(list))
	for i := range list {
		all[i] = &list[i]
	}
	return all
}

// Load copies the pixels of the current picture before the compression.
//
// Parameters:
//   - src: the plane.
//   - lambda: the Lagrange factor for the cost of a bit.
func (b *BlockSearch) Load(src Plane, lambda int) {
	b.source.load(src, b.slice.width, b.slice.height)
	b.slice.setLambda(lambda)
	b.slice.setPenalties()
}

// AddReference copies the pixels that the decoder shows. They become the first reference.
//
// Parameters:
//   - src: the plane.
func (b *BlockSearch) AddReference(src Plane) {
	last := b.references[len(b.references)-1]
	copy(b.references[1:], b.references)
	b.references[0] = last
	last.load(src, b.slice.width, b.slice.height)
}

// Pixels has the pixels from a position in a plane. The position can be out of the picture.
type Pixels []byte

// Source returns the pixels of the current picture. The distance between two rows is [BlockSearch.Stride].
//
// Parameters:
//   - x, y: the position.
func (b *BlockSearch) Source(x, y int) Pixels { return b.source.at(x, y) }

// Draft returns the memory for a prediction that an encoder can compare with the current picture.
//
// Parameters: refer to [BlockSearch.Source].
func (b *BlockSearch) Draft(x, y int) Pixels { return b.draft.at(x, y) }

// Stride returns the distance between two rows of the planes.
func (b *BlockSearch) Stride() int { return b.source.stride }

// Neighbors has the vectors around a block. They are the first positions of a search.
type Neighbors struct {
	Left, Top, TopRight Vector
	Last, LastRight     Vector // The vectors of the last picture at the position of the block and at the right of it.
	IsFirstRow          bool   // The left vector is the only one with an effect on the cost.
}

// point returns the vector for the search.
func (v Vector) point() point { return point{v.X, v.Y} }

// sizeIndex returns the number of a size. Refer to [blocks.Sizes].
//
// Parameters:
//   - size: the number of columns, 16 or 8.
func sizeIndex(size int) int {
	if size == 16 {
		return blocks.Size16
	}
	return blocks.Size8
}

// Find finds the vector of a block. The score is the difference between the block and its prediction, without the cost of the vector.
//
// Parameters:
//   - x, y: the position of the block in pixels.
//   - size: the number of columns and rows, 16 or 8.
//   - reference: the number of the reference.
//   - n: the vectors around the block.
func (b *BlockSearch) Find(x, y, size, reference int, n *Neighbors) (v Vector, score int) {
	s := b.slice
	m, shift := &s.motion, s.vectorShift
	m.source[0].planes[0], m.source[0].at[0] = b.source.pixels, b.source.index(x, y)
	from := &b.references[reference]
	m.target[0].planes[0], m.target[0].at[0] = from.pixels, from.index(x, y)

	farthest := point{maxVector >> shift, maxVector >> shift}
	corner := point{x, y}
	end := point{16*s.mbWidth - size + SearchMargin, 16*s.mbHeight - size + SearchMargin}
	m.limits.low = point{-SearchMargin, -SearchMargin}.sub(corner).clip(farthest.scale(-1), farthest)
	m.limits.high = end.sub(corner).clip(farthest.scale(-1), farthest)
	low, high := m.limits.low.scale(1<<shift), m.limits.high.scale(1<<shift)

	const lowest = -1 << 31
	around := predictors{left: n.Left.point(), top: n.Top.point(), topRight: n.TopRight.point()}
	around.left = around.left.clip(point{lowest, lowest}, high)
	around.top = around.top.clip(point{lowest, lowest}, high)
	around.topRight = around.topRight.clip(point{low.x, lowest}, high)
	around.median = medianPoint(around.left, around.top, around.topRight)
	if m.predicted = around.median; n.IsFirstRow {
		m.predicted = around.left
	}
	if m.costs = &s.vectorCosts[1]; reference == 0 {
		m.still = false // If the first reference has no motion, FFmpeg also uses no motion for the other ones.
	}

	p := s.newProbe(sizeIndex(size), size, 0, 0)
	p.search(&around, []vector{n.Last.point().vector(), n.LastRight.point().vector()}, 1<<16>>shift)
	p.finish()
	mask := 1<<shift - 1
	return Vector{p.best.x, p.best.y}, p.compare(&s.compareFinal, p.best.shift(shift), point{p.best.x & mask, p.best.y & mask})
}

// Compare returns the difference between two blocks with the first method of the search.
//
// Parameters:
//   - a, c: the blocks.
//   - size: the number of columns and rows, 16 or 8.
func (b *BlockSearch) Compare(a, c Pixels, size int) int {
	return b.slice.compareFull.functions[sizeIndex(size)](b.slice, a, c, b.source.stride, size)
}

// Penalty returns the cost of a bit for the results of [BlockSearch.Compare].
func (b *BlockSearch) Penalty() int { return b.slice.motion.penalty.full }

// Weight returns the cost of a bit for squared errors. It has [avcodec.LambdaScale] as its unit.
func (b *BlockSearch) Weight() int { return b.slice.lambda2 }

// Quantizer returns the quantizer of MPEG that agrees with the Lagrange factor.
func (b *BlockSearch) Quantizer() int { return b.slice.qscale }

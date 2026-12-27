// filters that calculate each output line or column from some input lines or columns
// Copyright (C) 2001-2012 Michael Niedermayer <michaelni@gmx.at>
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

package swscale

import (
	"errors"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Filter has the weights of a scaling filter for one direction.
type Filter struct {
	Size      int       // The number of weights for each output position.
	Weights   []float32 // The weights of position i start at i*Size. Their sum is 1.
	Positions []int32   // The first input position for each output position.
}

// newFilter converts the coefficients of a filter bank.
//
// Parameters:
//   - b: the filter bank.
//   - unity: the sum of its coefficients.
func newFilter(b *filterBank, unity float32) Filter {
	f := Filter{Size: b.size, Weights: make([]float32, len(b.coefficients)), Positions: b.positions}
	for i, c := range b.coefficients {
		f.Weights[i] = float32(c) / unity
	}
	return f
}

// PlaneFilter has the filters for the two directions of a plane.
type PlaneFilter struct{ Horizontal, Vertical Filter }

// Filters has the filters for a frame. A program for a graphics card can use them to get the same picture as a [Context].
type Filters struct{ Luma, Chroma PlaneFilter }

// NewFilters calculates the filters. They are for full chroma: if one of the formats is RGB, it has chroma for each pixel.
//
// Parameters:
//   - dst, src: the frames. Only their properties are necessary.
func (o Options) NewFilters(dst, src *avutil.Frame) (*Filters, error) {
	from, to := newDescription(src, 0), newDescription(dst, 0)
	inferLocation(&from, &to)
	inferLocation(&to, &from)
	o.Flags |= FullChromaInput | FullChromaInt
	j := job{from.side(o.InputChroma), to.side(o.OutputChroma), noAdjustment, o}
	replace(&j.src.pixels, alphaFormats)
	replace(&j.dst.pixels, alphaFormats)
	s, err := newSetup(&j, describe(j.src.pixels), describe(j.dst.pixels))
	if err == nil {
		err = s.makeFilters(&j)
	}
	if err != nil {
		if errors.Is(err, ErrUnsupported) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	return &Filters{
		Luma:   PlaneFilter{newFilter(s.horizontal.luma, horizontalUnity), newFilter(s.vertical.luma, verticalUnity)},
		Chroma: PlaneFilter{newFilter(s.horizontal.chroma, horizontalUnity), newFilter(s.vertical.chroma, verticalUnity)},
	}, nil
}

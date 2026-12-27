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
	"math"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// TestFilters examines the sizes and the sums of the filters for a graphics card.
func TestFilters(t *testing.T) {
	for _, test := range []struct {
		dst, src      avutil.PixelFormat
		width, height int // The size of the chroma in the output.
	}{
		{avutil.PixelFormatYUV420P, avutil.PixelFormatYUV420P, 40, 23},
		{avutil.PixelFormatBGR0, avutil.PixelFormatYUV420P, 80, 45},
		{avutil.PixelFormatYUV422P, avutil.PixelFormatRGBA, 40, 45},
	} {
		dst := &avutil.Frame{PixelFormat: test.dst, Width: 80, Height: 45}
		src := &avutil.Frame{PixelFormat: test.src, Width: 320, Height: 180}
		f, err := DefaultOptions().NewFilters(dst, src)
		if err != nil {
			t.Fatal(err)
		}
		for i, direction := range []struct {
			filter Filter
			count  int
		}{{f.Luma.Horizontal, 80}, {f.Luma.Vertical, 45}, {f.Chroma.Horizontal, test.width}, {f.Chroma.Vertical, test.height}} {
			n := direction.filter
			if len(n.Positions) != direction.count || len(n.Weights) != direction.count*n.Size {
				t.Fatalf("%s: filter %d has %d positions instead of %d", test.dst, i, len(n.Positions), direction.count)
			}
			for at := range n.Positions {
				sum := 0.0
				for _, w := range n.Weights[at*n.Size : (at+1)*n.Size] {
					sum += float64(w)
				}
				if math.Abs(sum-1) > 1e-3 {
					t.Fatalf("%s: the sum of filter %d is %g", test.dst, i, sum)
				}
			}
		}
	}
	if _, err := DefaultOptions().NewFilters(&avutil.Frame{Width: 1, Height: 1}, &avutil.Frame{Width: 16000, Height: 16}); err == nil {
		t.Error("the filter for a very small output has no error")
	}
}

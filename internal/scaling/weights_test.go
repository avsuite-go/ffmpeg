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

package scaling

import (
	"encoding/binary"
	"hash/fnv"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// TestInverse multiplies a matrix by its inverse.
func TestInverse(t *testing.T) {
	m, _ := avutil.SpaceBT709.FromRGB()
	inverse := Inverse(m)
	for i := range m {
		for j := range m {
			sum := 0.0
			for k := range m {
				sum += m[i][k] * inverse[k][j]
			}
			if want := map[bool]float64{true: 1}[i == j]; sum < want-1e-12 || sum > want+1e-12 {
				t.Errorf("the product has the value %g at (%d, %d)", sum, i, j)
			}
		}
	}
}

// TestFilter compares the positions and the weights with the results of libswscale/filters.c in FFmpeg 9.1.
func TestFilter(t *testing.T) {
	for _, test := range []struct {
		Resizing
		size int
		hash uint32
	}{
		{Resizing{Point, [2]float64{}, 64, 40, 0}, 1, 0x9617b485},
		{Resizing{Point, [2]float64{}, 40, 64, 0}, 1, 0xbbf1d7d5},
		{Resizing{Bilinear, [2]float64{}, 64, 40, 0}, 4, 0x9dda160c},
		{Resizing{Bilinear, [2]float64{}, 40, 97, 0}, 2, 0x9fd3f264},
		{Resizing{Bicubic, [2]float64{}, 64, 40, 0}, 4, 0xc1d59148},
		{Resizing{Bicubic, [2]float64{}, 64, 150, 0}, 2, 0x351e8053},
		{Resizing{Bicubic, [2]float64{0, 0.6}, 1920, 1280, 0}, 6, 0xcb4f04d5},
		{Resizing{Bicubic, [2]float64{1 / 3., 1 / 3.}, 33, 20, 0}, 7, 0x1c93f968},
		{Resizing{Lanczos, [2]float64{3}, 1920, 640, 0}, 18, 0xdcb54ab4},
		{Resizing{Lanczos, [2]float64{3}, 64, 100, 0}, 6, 0x291071e6},
		{Resizing{Lanczos, [2]float64{5}, 50, 20, 0}, 24, 0xaf4da7f5},
		{Resizing{Bicubic, [2]float64{}, 3, 3, 2.5}, 3, 0xb9239d64},
		{Resizing{Lanczos, [2]float64{3}, 960, 320, 319.5}, 18, 0x646e1fc4},
		{Resizing{Bicubic, [2]float64{}, 2, 9, 0}, 2, 0x67397275},
	} {
		f, err := test.Filter()
		if err != nil {
			t.Fatal(err)
		}
		h := fnv.New32a()
		binary.Write(h, binary.LittleEndian, f.Positions)
		binary.Write(h, binary.LittleEndian, f.Weights)
		if f.Size != test.size || h.Sum32() != test.hash {
			t.Errorf("%+v: %d weights with the checksum %#x instead of %d with %#x", test.Resizing, f.Size, h.Sum32(), test.size, test.hash)
		}
	}
	for _, r := range []Resizing{{Lanczos, [2]float64{0.5}, 9, 9, 0}, {Bicubic, [2]float64{3}, 9, 9, 0}, {Lanczos, [2]float64{3}, 9000, 9, 0}} {
		if _, err := r.Filter(); err == nil {
			t.Errorf("%+v: there is no error", r)
		}
	}
}

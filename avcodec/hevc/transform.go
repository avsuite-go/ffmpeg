// HEVC inverse transforms
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

// Ported to Go from libavcodec/hevc/dsp_template.c in FFmpeg 9.1.

package hevc

// fillValue gives all elements of a residual the same value.
//
// Parameters:
//   - list: the residual.
//   - value: the value.
func fillValue(list []int16, value int16) {
	for i := range list {
		list[i] = value
	}
}

// scaleSkipped changes the size of the coefficients in a block without a transform.
//
// Parameters:
//   - list: the coefficients.
//   - shift: the number of low bits that are not necessary. It can be negative.
func scaleSkipped(list []int16, shift int) {
	switch {
	case shift > 0:
		half := int32(1) << uint(shift-1)
		for i, v := range list {
			list[i] = int16((int32(v) + half) >> uint(shift))
		}
	case shift < 0:
		for i, v := range list {
			list[i] = v << uint(-shift)
		}
	}
}

// sumDifferences adds each value of a residual to the subsequent value.
//
// Parameters:
//   - list: the residual.
//   - size: the number of rows.
//   - rows: true if the subsequent value is in the row below.
func sumDifferences(list []int16, size int, rows bool) {
	if rows {
		for i := size; i < size*size; i++ {
			list[i] += list[i-size]
		}
		return
	}
	for i := range list {
		if i%size != 0 {
			list[i] += list[i-1]
		}
	}
}

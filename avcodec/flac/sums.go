// Copyright (c) 2012 Mans Rullgard <mans@mansr.com>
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

package flac

import (
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

// sumZigzag returns the sum of the unsigned numbers that the stream contains for a residual.
//
// Parameters:
//   - residual: the residual.
var sumZigzag = kernel.New(sumZigzagPlain)

// sumZigzagPlain is the plain version of [sumZigzag].
func sumZigzagPlain(residual []int32) uint64 {
	sum := uint64(0)
	for _, v := range residual {
		sum += uint64(bitio.Zigzag(v))
	}
	return sum
}

// sumDifferences returns the sums of the absolute second differences of the left channel, the right channel, their mean and
// their difference.
//
// Parameters:
//   - left, right: the samples.
var sumDifferences = kernel.New(sumDifferencesPlain)

// sumDifferencesPlain is the plain version of [sumDifferences].
func sumDifferencesPlain(left, right []int32) (sums [4]uint64) {
	right = right[:len(left)]
	for i := 2; i < len(left); i++ {
		l := left[i] - 2*left[i-1] + left[i-2]
		r := right[i] - 2*right[i-1] + right[i-2]
		mean, side := (l+r)>>1, l-r
		sums[0] += uint64(max(l, -l))
		sums[1] += uint64(max(r, -r))
		sums[2] += uint64(max(mean, -mean))
		sums[3] += uint64(max(side, -side))
	}
	return sums
}

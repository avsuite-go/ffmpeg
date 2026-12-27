//go:build goexperiment.simd && (amd64 || arm64 || wasm)

// Vector operations for the samples of the SID
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2004, 2010 Dag Lem <resid@nimrod.no>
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

package residfp

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/ffmpeg/internal/vec"
)

func init() { convolve.Add(vec.NameAVX2, convolveAVX2, vec.HasAVX2()) }

// convolveAVX2 is the AVX2 version of [convolve].
//
// Parameters: refer to convolve.
func convolveAVX2(samples, filter []int32) int32 {
	samples = samples[:len(filter)]
	total := vec.BroadcastInt32x8(0)
	for len(filter) >= lanes && len(samples) >= lanes {
		total = total.Add(vec.LoadInt32x8(samples).Mul(vec.LoadInt32x8(filter)))
		samples, filter = samples[lanes:], filter[lanes:]
	}
	half := total.GetLo().Add(total.GetHi())
	sum := convolveRounding + half.GetElem(0) + half.GetElem(1) + half.GetElem(2) + half.GetElem(3)
	vec.ClearUpperHalves()
	return sum >> convolveBits
}

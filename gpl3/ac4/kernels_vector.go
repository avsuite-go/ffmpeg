//go:build goexperiment.simd && (amd64 || arm64 || wasm)

// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/ffmpeg/internal/vec"
)

func init() {
	supported := vec.HasAVX2()
	fold.Add(vec.NameAVX2, foldAVX2, supported)
	unfold.Add(vec.NameAVX2, unfoldAVX2, supported)
	mix.Add(vec.NameAVX2, mixAVX2, supported)
}

// foldAVX2 is the AVX2 version of fold.
//
// Parameters: refer to fold.
func foldAVX2(dst *[foldLength]float32, samples, window *[filterLength]float32) {
	for i := 0; i < foldLength; i += 8 {
		var sum vec.Float32x8
		for k := i; k < filterLength; k += foldLength {
			sum = sum.Add(vec.LoadFloat32x8(samples[k:]).Mul(vec.LoadFloat32x8(window[k:])))
		}
		sum.Store(dst[i:])
	}
	vec.ClearUpperHalves()
}

// unfoldAVX2 is the AVX2 version of unfold.
//
// Parameters: refer to unfold.
func unfoldAVX2(dst *[bandCount]float32, memory *[synthesisLength]float32, window *[filterLength]float32) {
	for i := 0; i < bandCount; i += 8 {
		var sum vec.Float32x8
		for k := range filterLength / foldLength {
			m, w := memory[2*foldLength*k+i:], window[foldLength*k+i:]
			sum = sum.Add(vec.LoadFloat32x8(m).Mul(vec.LoadFloat32x8(w)))
			sum = sum.Add(vec.LoadFloat32x8(m[3*bandCount:]).Mul(vec.LoadFloat32x8(w[bandCount:])))
		}
		sum.Store(dst[i:])
	}
	vec.ClearUpperHalves()
}

// mixAVX2 is the AVX2 version of mix.
//
// Parameters: refer to mix.
func mixAVX2(output, input *slot, gains, step *spectralGains, first, end int) {
	k := first
	for ; k+8 <= end; k += 8 {
		gain := vec.LoadFloat32x8(gains[k:]).Add(vec.LoadFloat32x8(step[k:]))
		gain.Store(gains[k:])
		vec.LoadFloat32x8(output.re[k:]).Add(vec.LoadFloat32x8(input.re[k:]).Mul(gain)).Store(output.re[k:])
		vec.LoadFloat32x8(output.im[k:]).Add(vec.LoadFloat32x8(input.im[k:]).Mul(gain)).Store(output.im[k:])
	}
	vec.ClearUpperHalves()
	mixPlain(output, input, gains, step, k, end)
}

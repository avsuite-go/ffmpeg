//go:build goexperiment.simd && (amd64 || arm64 || wasm)

// Mixer for vector processors
//
// Copyright (C) 2003 Peter Hanappe and others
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

// Ported to Go from src/rvoice/fluid_rvoice_mixer.cpp in FluidSynth 2.6.4.

package midisynth

import (
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.

	"github.com/avsuite-go/ffmpeg/internal/vec"
)

func init() { mixBlock.Add(vec.NameAVX2, mixBlockAVX2, vec.HasAVX2()) }

// mixBlockAVX2 is the AVX2 version of [mixBlock].
//
// Parameters: refer to mixBlockPlain.
func mixBlockAVX2(out, samples *block, gain, step float64) {
	index, four := vec.LoadFloat64x4Array(&[4]float64{0, 1, 2, 3}), vec.BroadcastFloat64x4(4)
	first, change := vec.BroadcastFloat64x4(gain), vec.BroadcastFloat64x4(step)
	for i := 0; i < blockSize; i += 4 {
		gains := first.Add(change.Mul(index))
		vec.LoadFloat64x4(out[i:]).Add(gains.Mul(vec.LoadFloat64x4(samples[i:]))).Store(out[i:])
		index = index.Add(four)
	}
	vec.ClearUpperHalves()
}

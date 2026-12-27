// Mixer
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

import "github.com/avsuite-go/ffmpeg/internal/kernel"

// mixBlock adds a full block to an output. The gain is gain + step*i for sample i.
var mixBlock = kernel.New(mixBlockPlain)

// mixBlockPlain is the plain version of [mixBlock].
//
// Parameters:
//   - out: the output.
//   - samples: the samples.
//   - gain: the gain at the start.
//   - step: the change of the gain for each sample.
func mixBlockPlain(out, samples *block, gain, step float64) {
	for i, v := range samples {
		out[i] += float64((gain + float64(step*float64(i))) * v)
	}
}

// mix adds samples to an output. The gain changes slowly in the block.
//
// Parameters:
//   - out: the output.
//   - samples: the samples.
//   - count: the number of samples.
//   - from: the gain at the start of the block.
//   - to: the gain at the end of the block.
func mix(out, samples *block, count int, from, to float64) {
	if from == 0 && to == 0 {
		return
	}
	step := float64((to - from) / blockSize)
	if count == blockSize {
		mixBlock.Best(out, samples, from, step)
		return
	}
	// The original has different rounding errors for a part of a block.
	for i, v := range samples[:count] {
		out[i] += float64(from * v)
		from += step
	}
}

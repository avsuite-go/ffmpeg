// Functions of the VVC decoder that use the most time
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/dsp.c in FFmpeg 9.1.

package vvc

import "github.com/avsuite-go/ffmpeg/internal/kernel"

// kernels are the functions of this package that use the most time and depend on the type of the samples.
type kernels[P sample] struct {
	addResidual       func(pix []P, stride int, residual []int32, width int, most int32)
	interpolateLinear func(to []int16, src area[P], width, height int, fractionX, fractionY int32, depth int, rows []int16)
	findGradients     func(to *gradientRow, count int, above, first, second, below []P)
	adaptLuma         func(to, from area[P], width, height int, a *adaptiveState, boundary int, most int32)
	adaptChroma       func(to, from area[P], width, height int, c, l *[chromaCoefficients]int16, boundary int, most int32)
}

// plainKernels returns the functions that operate on each CPU.
func plainKernels[P sample]() kernels[P] {
	return kernels[P]{addResidual[P], interpolateLinear[P], findGradientRow[P], adaptLuma[P], adaptChroma[P]}
}

// These are the functions for samples of 8 bits, for the other samples, and for other values.
var (
	byteKernels      = kernel.New(plainKernels[uint8]())
	wordKernels      = kernel.New(plainKernels[uint16]())
	compareKernels   = kernel.New(compareRows)
	transformKernels = kernel.New[transformFunc](transformPlain)
)

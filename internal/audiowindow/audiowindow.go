// Kaiser-Bessel Derived window and sine window
// Copyright 2005 Balatoni Denes
// Copyright 2006 Loren Merritt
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

// Ported to Go from libavcodec/kbdwin.c and libavcodec/wma_freqs.c in FFmpeg 9.1.

// Package audiowindow has the windows and the critical bands that several audio codecs use. The functions that apply a window are in
// the package audiodsp of github.com/avsuite-go/kernels.
package audiowindow

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// The products in this file have an explicit conversion. It prevents a fused operation, which gives a different result.

// SineWindow calculates the first half of a sine window. An int32 window has 31 bits after the point.
//
// Parameters:
//   - window: the output. Its length is the half of the length of the full window.
func SineWindow[T float32 | int32](window []T) {
	step := math.Pi / (2 * float64(len(window)))
	for i := range window {
		v := libm.Sin32(float32((float64(i) + 0.5) * step))
		if T(1)/2 == 0 {
			window[i] = T(int32(math.Floor(float64(float64(v)*(1<<31)) + 0.5)))
		} else {
			window[i] = T(v)
		}
	}
}

// KBDWindow calculates the first half of a Kaiser-Bessel derived window. An int32 window has 31 bits after the point.
//
// Parameters:
//   - window: the output. Its length is the half of the length of the full window, and it is even.
//   - alpha: the shape of the window.
func KBDWindow[T float32 | int32](window []T, alpha float64) {
	n := len(window)
	step := alpha * math.Pi / float64(n)
	factor := 4 * step * step
	kaiser := make([]float64, n/2+1) // The other half of this function is symmetrical.
	scale := 0.0
	for i := range kaiser {
		kaiser[i] = libm.BesselI0(math.Sqrt(float64(i*(n-i)) * factor))
		if i > 0 && i < n/2 {
			scale += float64(2 * kaiser[i])
		} else {
			scale += kaiser[i]
		}
	}
	scale = 1 / (scale + 1)
	sum := 0.0
	for i := range window {
		sum += kaiser[min(i, n-i)]
		v := math.Sqrt(float64(sum * scale))
		if T(1)/2 == 0 {
			v = math.RoundToEven(float64(math.MaxInt32 * v))
		}
		window[i] = T(v)
	}
}

// CriticalFrequencies has the highest frequency of each critical band of the human hearing, in Hz.
var CriticalFrequencies = [25]int{
	100, 200, 300, 400, 510, 630, 770, 920, 1080, 1270, 1480, 1720, 2000, 2320, 2700, 3150, 3700, 4400, 5300, 6400, 7700,
	9500, 12000, 15500, 24500,
}

// The forward wavelet transforms of JPEG 2000
// Copyright (c) 2007 Kamil Nowosad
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

// Ported to Go from libavcodec/jpeg2000dwt.c in FFmpeg 9.1.

package jpeg2000

import "github.com/avsuite-go/kernels/base/kernel"

// These are the steps of the forward 5/3 transform. The first step of a forward transform is for the high frequency.
var (
	splitIntegerHigh = kernel.New(splitIntegerHighPlain)
	splitIntegerLow  = kernel.New(splitIntegerLowPlain)
)

// splitIntegerHighPlain is the first step of the 5/3 transform. Refer to [lifting].
func splitIntegerHighPlain(dst, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := range dst {
		dst[i] -= (a[i] + b[i]) >> 1
	}
}

// splitIntegerLowPlain is the second step of the 5/3 transform. Refer to [lifting].
func splitIntegerLowPlain(dst, a, b []int32) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := range dst {
		dst[i] += (a[i] + b[i] + 2) >> 2
	}
}

// A forwardWavelet is a transform from samples to coefficients.
type forwardWavelet struct {
	wavelet[int32]
	extraBits int // The number of bits after the point during the calculation.
	line      []int32
	block     []int32
}

// newForwardWavelet returns a transform.
//
// Parameters:
//   - kind: waveletInteger or waveletFixed.
func newForwardWavelet(kind uint8) *forwardWavelet {
	if kind == waveletInteger {
		return &forwardWavelet{wavelet: wavelet[int32]{
			steps: []lifting[int32]{splitIntegerHigh.Best, splitIntegerLow.Best}, first: 1,
			single: func(v int32, isHigh bool) int32 {
				if isHigh {
					return 2 * v
				}
				return v
			},
		}}
	}
	return &forwardWavelet{extraBits: 8, wavelet: wavelet[int32]{
		steps: []lifting[int32]{liftFixed(-103949), liftFixed(-3472), liftFixed(57862), liftFixed(29066)}, first: 1,
		single: func(v int32, isHigh bool) int32 {
			if isHigh {
				return int32((int64(v)*53274 + 1<<14) >> 15)
			}
			return int32((int64(v)*80621 + 1<<15) >> 16)
		},
	}}
}

// transform changes the samples of a component to coefficients.
//
// Parameters:
//   - values: the samples.
//   - full: the area of the component.
//   - levels: the number of resolution levels.
func (w *forwardWavelet) transform(values []int32, full area, levels int) {
	if w.extraBits != 0 {
		for i := range values {
			values[i] <<= w.extraBits
		}
	}
	p := plane[int32]{values, full.width()}
	for i := range levels - 1 {
		a := full.reduce(i)
		w.splitColumns(p, a)
		w.splitRows(p, a)
	}
	if w.extraBits != 0 {
		for i, v := range values {
			values[i] = (v + 1<<w.extraBits>>1) >> w.extraBits
		}
	}
}

// splitRows does the horizontal transform.
//
// Parameters:
//   - p: the samples. The function replaces them with the coefficients.
//   - a: the area of the resolution level.
func (w *forwardWavelet) splitRows(p plane[int32], a area) {
	width, odd := a.width(), a.left&1
	if width == 1 {
		for y := range a.height() {
			p.data[y*p.stride] = w.single(p.data[y*p.stride], odd != 0)
		}
		return
	}
	lowCount := (width + 1 - odd) / 2
	w.line = resize(w.line, width+4)
	low, high := w.line[:lowCount+2], w.line[lowCount+2:]
	for y := range a.height() {
		row := p.data[y*p.stride:][:width]
		first, second := low[1:len(low)-1], high[1:len(high)-1]
		if odd != 0 {
			first, second = second, first
		}
		separate(first, second, row)
		w.liftRow(low, high, odd)
		copy(row, low[1:len(low)-1])
		copy(row[lowCount:], high[1:])
	}
}

// separate is the opposite of [interleave].
//
// Parameters:
//   - first: receives the values with an even index.
//   - second: receives the values with an odd index.
//   - src: the values.
func separate[T number](first, second, src []T) {
	n := len(src) / 2
	a, b, in := first[:n], second[:n], src[:2*n]
	for i := range a {
		a[i], b[i] = in[2*i], in[2*i+1]
	}
	if len(src)&1 != 0 {
		first[n] = src[2*n]
	}
}

// splitColumns does the vertical transform.
//
// Parameters: refer to splitRows.
func (w *forwardWavelet) splitColumns(p plane[int32], a area) {
	width, height, odd := a.width(), a.height(), a.top&1
	if height == 1 {
		for x := range width {
			p.data[x] = w.single(p.data[x], odd != 0)
		}
		return
	}
	w.block = resize(w.block, width*height)
	row := func(y int) []int32 { return w.block[y*width:][:width] }
	for y := range height {
		copy(row(y), p.data[y*p.stride:])
	}
	w.liftColumns(row, height, odd)
	lowCount := (height + 1 - odd) / 2
	for y := range height {
		target := y / 2
		if (y+odd)&1 != 0 {
			target += lowCount
		}
		copy(p.data[target*p.stride:][:width], row(y))
	}
}

// resize returns a slice with a size. The values are not known.
//
// Parameters:
//   - s: the memory, which the function uses again if it is sufficiently large.
//   - size: the size.
func resize[T any](s []T, size int) []T {
	if cap(s) < size {
		return make([]T, size)
	}
	return s[:size]
}

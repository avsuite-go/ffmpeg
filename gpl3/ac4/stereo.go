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
	"github.com/avsuite-go/ffmpeg/internal/audiodsp"
	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

// The modes of the parameters for a pair of tracks.
const (
	pairSeparate  = iota // The tracks are channels.
	pairSelected         // Bits select the bands with a sum and a difference.
	pairSum              // All bands have a sum and a difference.
	pairPredicted        // The bands have a sum, and a difference with a prediction.
)

const alphaStep = 0.1

// matrix changes two lines at the same frequency: the first line becomes a*x+b*y and the second line becomes c*x+d*y.
type matrix struct{ a, b, c, d float32 }

var (
	identity      = matrix{a: 1, d: 1}
	sumDifference = matrix{1, 1, 1, -1}
)

// rotation contains the matrices for a pair of tracks, one for each group and band.
type rotation struct {
	mode     int
	matrices [mostWindows][mostBands + 1]matrix
}

// read reads the matrices.
//
// Parameters:
//   - r: the reader.
//   - f: the framing of the tracks.
func (p *rotation) read(r *reader, f *framing) {
	p.mode = r.number(2)
	if p.mode == pairPredicted {
		p.readPrediction(r, f)
		return
	}
	for g := range f.groups {
		for band := range f.bandCount(g) {
			if p.matrices[g][band] = identity; p.mode == pairSum || p.mode == pairSelected && r.Flag() {
				p.matrices[g][band] = sumDifference
			}
		}
	}
}

// readPrediction reads the matrices with a prediction. Two adjacent bands have the same matrix.
//
// Parameters:
//   - r, f: refer to [rotation.read].
func (p *rotation) readPrediction(r *reader, f *framing) {
	var used [mostWindows][mostBands + 1]bool
	isFull := r.Flag()
	for g := range f.groups {
		for band := 0; band < f.bandCount(g); band += 2 {
			used[g][band] = isFull || r.Flag()
		}
	}
	isTime := f.groups > 1 && r.Flag()
	var last, alphas [mostBands + 1]int
	for g := range f.groups {
		last, alphas = alphas, [mostBands + 1]int{}
		count := f.bandCount(g)
		hasLast := isTime && g > 0 && count == f.bandCount(g-1)
		for band := 0; band < count; band += 2 {
			m := identity
			if used[g][band] {
				alpha := r.difference(scaleFactorCodes)
				if hasLast {
					alpha += last[band]
				} else if band > 0 {
					alpha += alphas[band-2]
				}
				alphas[band] = alpha
				gain := float32(float32(alpha) * alphaStep)
				m = matrix{1 + gain, 1, 1 - gain, -1}
			}
			p.matrices[g][band] = m
			p.matrices[g][band+1] = m
		}
	}
}

// apply changes a pair of tracks.
//
// Parameters:
//   - f: the framing of the tracks.
//   - x, y: the tracks.
func (p *rotation) apply(f *framing, x, y *track) {
	start := 0
	for g := range f.groups {
		length := f.length(g)
		offsets := bandOffsets[length]
		for range f.windowsIn[g] {
			for band := range f.bandCount(g) {
				if m := p.matrices[g][band]; m != identity {
					from, to := start+offsets[band], start+offsets[band+1]
					rotate.Best(x.lines[from:to], y.lines[from:to], m)
				}
			}
			start += length
		}
	}
}

// rotate multiplies pairs of lines by a matrix. The parameters are:
//   - x, y: the lines. They have the same length.
//   - m: the matrix.
var rotate = kernel.New(func(x, y []float32, m matrix) {
	y = y[:len(x)]
	for i, v := range x {
		w := y[i]
		x[i] = float32(m.a*v) + float32(m.b*w)
		y[i] = float32(m.c*v) + float32(m.d*w)
	}
})

// tripleSteps contains the pairs of tracks for the two rotations of three tracks. The index is the number in the stream. The last
// numbers have no meaning.
var tripleSteps = [16][2][2]int{
	{{0, 1}, {0, 2}}, {{1, 0}, {1, 2}}, {{0, 2}, {0, 1}}, {{1, 2}, {0, 2}}, {{0, 2}, {1, 2}}, {{2, 1}, {0, 1}},
	{{1, 0}, {2, 0}}, {{0, 1}, {2, 1}}, {{2, 0}, {1, 0}}, {{2, 1}, {2, 0}}, {{2, 0}, {2, 1}}, {{1, 2}, {1, 0}},
}

// tripleCount is the number of elements of tripleSteps that have a meaning.
const tripleCount = 12

// The pairs of tracks for the rotations of four tracks, and for the last three rotations of five tracks.
var (
	quadSteps  = [][2]int{{0, 1}, {2, 3}, {0, 2}, {1, 3}}
	fiveExtras = [][2]int{{3, 4}, {0, 3}, {1, 4}}
)

// predict adds the prediction of a difference track from its sum track.
//
// Parameters:
//   - x: the sum track.
//   - y: the difference track.
func (p *rotation) predict(x, y *track) {
	start := 0
	for g := range x.groups {
		length := x.length(g)
		offsets := bandOffsets[length]
		for range x.windowsIn[g] {
			for band := range x.bandCount(g) {
				if gain := p.matrices[g][band].a - 1; gain != 0 {
					from, to := start+offsets[band], start+offsets[band+1]
					audiodsp.MulAdd.Best(y.lines[from:to], x.lines[from:to], gain)
				}
			}
			start += length
		}
	}
}

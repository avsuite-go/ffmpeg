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
	"github.com/avsuite-go/ffmpeg/avutil/tx"
	"github.com/avsuite-go/ffmpeg/internal/audiowindow"
	"github.com/avsuite-go/kernels/ffmpeg/audiodsp"
)

// inverse contains the transform and the window for one length.
type inverse struct {
	transform *tx.Transform[float32]
	window    []float32 // The first half of the window.
}

// transforms contains the transforms that the decoder used. All channels share them.
type transforms struct {
	inverses map[int]*inverse
	scratch  [mostLines]float32
}

// newTransforms makes an empty set of transforms.
func newTransforms() *transforms { return &transforms{inverses: map[int]*inverse{}} }

// get returns the transform for a length.
//
// Parameters:
//   - length: the number of spectral lines.
func (t *transforms) get(length int) *inverse {
	v := t.inverses[length]
	if v == nil {
		transform, err := tx.New[float32](tx.MDCT, length, true, -1/float64(length), 0)
		if err != nil {
			panic(err) // The framing permits only the lengths that the transform has.
		}
		v = &inverse{transform: transform, window: make([]float32, length)}
		audiowindow.KBDWindow(v.window, windowShape(length))
		t.inverses[length] = v
	}
	return v
}

// windowShape returns the parameter alpha of the window for a length.
//
// Parameters:
//   - length: the number of spectral lines.
func windowShape(length int) float64 {
	switch {
	case length >= 1536:
		return 3
	case length >= 768:
		return 4
	case length >= 384:
		return 4.5
	case length >= 192:
		return 5
	}
	return 6
}

// composer makes the samples of a channel from its spectral lines. Adjacent transforms overlap.
type composer struct {
	samples [mostLines * 3 / 2]float32 // The samples of a frame, and half a frame that the next transform can change.
	last    int                        // The length of the last transform.
}

// compose calculates the samples of a frame. They are at the start of c.samples until the next call of [composer.next].
//
// Parameters:
//   - t: the transforms.
//   - track: the spectral lines, or nil for silence.
//   - base: the length of a frame.
func (c *composer) compose(t *transforms, track *track, base int) {
	if track == nil {
		// The samples of the last transform have no partner. A smaller transform would not use all of them.
		c.add(t, nil, base/2, base)
		return
	}
	position := 0
	for g := range track.groups {
		length := track.length(g)
		for range track.windowsIn[g] {
			c.add(t, track.lines[position:position+length], base/2+position, length)
			position += length
		}
	}
}

// add adds one transform.
//
// Parameters:
//   - t: the transforms.
//   - lines: the spectral lines, or nil for silence.
//   - position: the middle of the overlap between the last transform and this one in c.samples.
//   - length: the length of the transform.
func (c *composer) add(t *transforms, lines []float32, position, length int) {
	if c.last == 0 {
		c.last = length
	}
	overlap := min(length, c.last)
	c.last = length
	half := overlap / 2
	output := c.samples[position : position+length]
	var last [mostLines / 2]float32
	copy(last[:half], c.samples[position-half:position])
	if lines == nil {
		clear(output)
	} else {
		t.get(length).transform.Real(output, lines, 1)
	}
	next := t.scratch[:half]
	copy(next, output)
	audiodsp.Overlap.Best(c.samples[position-half:position+half], last[:half], next, t.get(overlap).window)
}

// next prepares the memory for the next frame.
//
// Parameters:
//   - base: the length of a frame.
func (c *composer) next(base int) { copy(c.samples[:base/2], c.samples[base:base*3/2]) }

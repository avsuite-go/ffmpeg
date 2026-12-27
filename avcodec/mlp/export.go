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

package mlp

import "github.com/avsuite-go/ffmpeg/internal/bitio"

// Predictor is the prediction filter of a channel. The decoder for Dolby Atmos in the module atmos uses it, because the
// substream with the objects has the same filters as the other substreams.
type Predictor struct{ filter predictionFilter }

// Read reads the changes of the two parts of the filter. The result is false if they are incorrect.
//
// Parameters:
//   - r: the data of the substream.
//   - forward: the stream can contain the part that uses the last samples.
//   - feedback: the stream can contain the part that uses the last differences.
func (p *Predictor) Read(r *bitio.Reader, forward, feedback bool) bool {
	a, b := &p.filter.forward, &p.filter.feedback
	if forward && r.Flag() && !a.read(r, maxForward, false) {
		return false
	}
	if feedback && r.Flag() && !b.read(r, maxFeedback, true) {
		return false
	}
	if a.order+b.order > maxForward || a.order > 0 && b.order > 0 && a.shift != b.shift {
		return false
	}
	if a.order == 0 && b.order > 0 {
		a.shift = b.shift
	}
	return true
}

// Apply adds the prediction to the samples.
//
// Parameters:
//   - samples: the residual of a block. The function changes it to samples. The maximum length is 160.
//   - mask: the bits of a sample that are not always zero.
func (p *Predictor) Apply(samples []int32, mask int32) { p.filter.apply(samples, mask) }

// ResidualCode returns the variable-length codes for the high bits of the residual.
//
// Parameters:
//   - index: the number of the table in the stream, from 1 to 3.
func ResidualCode(index int) *bitio.VLC { return residualCodes[index-1] }

// NoiseTable returns the values of the noise that the matrices add.
func NoiseTable() *[256]int8 { return &noiseTable }

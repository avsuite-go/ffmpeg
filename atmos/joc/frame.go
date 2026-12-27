// Copyright 2026 chyinan and the contributors of OpenJOC
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Ported to Go from openjoc-joc/src/parser.rs, openjoc-joc/src/reconstruction.rs and openjoc-joc/src/clip_gain.rs in OpenJOC
// 0.23.0.

// Package joc calculates the objects of a Dolby Atmos program from the channels of a Dolby Digital Plus stream. The name of the
// method is Joint Object Coding. Refer to ETSI TS 103 420.
//
// The encoder mixes the objects to 5 or 7 channels, the carriers. The stream also has the factors to calculate each object from
// the carriers. The factors change with the time and with the frequency, thus a filter bank divides the carriers into 64
// frequencies.
package joc

import (
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	// FrameSize is the number of samples in each channel of a frame.
	FrameSize = slotCount * bandCount
	// MaxObjects is the largest number of objects in a stream.
	MaxObjects = 16

	slotCount   = 24 // The number of blocks of the filter bank in a frame.
	maxCarriers = 7
	maxPoints   = 2
)

// These are the arrangements of the carriers for which the code in the stream is not only a number of channels.
const downmixRear = 1 // 7.1 channels with rear loudspeakers.

var (
	errFrame       = fmt.Errorf("incorrect data for the objects: %w", avutil.ErrInvalidData)
	errUnsupported = fmt.Errorf("data for the objects from a later version of the format: %w", avutil.ErrUnsupported)
)

// matrix has the factor for each carrier and for each frequency. The frequencies have the order of a [spectrum].
type matrix [maxCarriers][bandCount]float32

// Frame is the data to calculate the objects of one frame.
type Frame struct {
	Downmix  int // The code for the arrangement of the carriers, from 0 to 4.
	Sequence int // The number of the frame. The encoder counts from 1 to 1023, and 0 is the start of a different program.
	Objects  int // The number of objects.

	gain   float32 // The gain of all objects.
	states [MaxObjects]objectFrame
}

// objectFrame is the data of one object. If there are no points, the factors do not change.
type objectFrame struct {
	isSteep bool // The factors change suddenly. If not, they change slowly.
	count   int  // The number of points.
	points  [maxPoints]point
}

// point has the factors for one time in the frame.
type point struct {
	slot    int // The time of a sudden change. It is the number of blocks from the start of the frame, plus 1.
	factors matrix
}

// Carriers returns the channels that the decoder needs, in the correct order.
func (f *Frame) Carriers() []avutil.Channel { return carriers[f.Downmix] }

// carriers gives the channels for each arrangement. L, R, C, Ls and Rs are first.
var carriers = [5][]avutil.Channel{
	{0, 1, 2, 9, 10}, {0, 1, 2, 9, 10, 4, 5}, {0, 1, 2, 9, 10, 12, 14}, {0, 1, 2, 9, 10}, {0, 1, 2, 9, 10, 12, 14},
}

// Parse reads the data of a frame. The frame keeps its memory for the next call.
//
// Parameters:
//   - data: the payload.
func (f *Frame) Parse(data []byte) error {
	r := bitio.NewReader(data)
	f.Downmix, f.Objects = int(r.Bits(3)), int(r.Bits(6))+1
	if f.Downmix >= len(carriers) || r.Bits(3) != 0 {
		return errUnsupported
	}
	if f.Objects > MaxObjects {
		return errFrame
	}
	exponent, fraction := int(r.Bits(3))-4, float64(float64(r.Bits(5))/32)
	f.gain = float32(math.Ldexp(1+fraction, exponent))
	f.Sequence = int(r.Bits(10))

	var codings [MaxObjects]coding
	for i := range f.Objects {
		codings[i] = f.states[i].readHeader(&r)
	}
	for i := range f.Objects {
		o := &f.states[i]
		for p := range o.points[:o.count] {
			if err := codings[i].read(&r, len(f.Carriers()), &o.points[p].factors); err != nil {
				return err
			}
		}
	}
	if left := r.Left(); left < 0 || left >= 8 || r.Bits(left) != 0 {
		return errFrame
	}
	return nil
}

// coding tells how the stream codes the factors of an object.
type coding struct {
	widths   []uint8 // The number of frequencies in each band.
	isSparse bool    // Each band uses only one carrier.
	fine     int     // It is 1 if the quantizer has fine steps.
}

// readHeader reads the times of the points.
//
// Parameters:
//   - r: the payload.
func (o *objectFrame) readHeader(r *bitio.Reader) (c coding) {
	o.count = 0
	if !r.Flag() {
		return c
	}
	c.widths, c.isSparse, c.fine = bandWidths[r.Bits(3)], r.Flag(), int(r.Bit())
	o.isSteep, o.count = r.Flag(), int(r.Bit())+1
	if o.isSteep {
		for i := range o.points[:o.count] {
			o.points[i].slot = int(r.Bits(5)) + 1
		}
	}
	return c
}

// read reads the factors for one point.
//
// Parameters:
//   - r: the payload.
//   - count: the number of carriers.
//   - m: the result.
func (c *coding) read(r *bitio.Reader, count int, m *matrix) error {
	steps := 96 << c.fine
	// store writes a factor to all frequencies of a band. The first one has the number start.
	store := func(carrier, start, band, value int) {
		factor := float32(float64(value-steps/2) * 820 / float64(int(4096)<<c.fine))
		for i := range int(c.widths[band]) {
			m[carrier][spectrumIndex(start+i)] = factor
		}
	}
	if !c.isSparse {
		for carrier := range count {
			value, start := steps/2, 0
			for band, width := range c.widths {
				value = (value + fullTrees[c.fine].read(r)) % steps
				store(carrier, start, band, value)
				start += int(width)
			}
		}
		return nil
	}

	clear(m[:])
	initial := 50 << c.fine
	carrier := int(r.Bits(3))
	if carrier >= count {
		return errFrame
	}
	var selected [23]int
	selected[0] = carrier
	for band := 1; band < len(c.widths); band++ {
		selected[band] = (selected[band-1] + channelTrees[(count-5)/2].read(r)) % count
	}
	value, start := initial, 0
	for band, width := range c.widths {
		if band > 0 && selected[band] != selected[band-1] {
			value = initial
		}
		value = (value + sparseTrees[c.fine].read(r)) % steps
		store(selected[band], start, band, value)
		start += int(width)
	}
	return nil
}

// read reads one code.
//
// Parameters:
//   - r: the payload.
func (t tree) read(r *bitio.Reader) int {
	node := int16(0)
	for {
		if node = t[node][r.Bit()]; node < 0 {
			return int(-node - 1)
		}
	}
}

// Copyright 2025-2026 Rainbaby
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

// Ported to Go from truehd/src/structs/matrix.rs, truehd/src/process/decode.rs and truehd/src/utils/dither.rs in truehd 0.9.0.

package truehd

import (
	"github.com/avsuite-go/ffmpeg/avcodec/mlp"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	fraction      = 18 // The number of fractional bits of a factor.
	mostMatrices  = 16
	mostFraction  = 14
	noiseChannels = 2 // The matrices of a substream with the first syntax use two channels with noise.
	noiseSize     = 256
)

// block contains the samples of some channels. The first index is the channel.
type block [maxChannels][maxUnitSize]int32

// matrix calculates one channel from all channels. The factors can change from the start to the end of an access unit.
type matrix struct {
	output     int
	precision  int    // The number of fractional bits of a factor in the stream.
	shift      int    // The number of bits to add to the integer part of a factor.
	lowBits    int    // The number of low bits of each sample that are in the stream.
	noiseShift int    // The level of the noise. Zero is for no noise.
	coded      uint32 // One bit for each factor that is in the stream.

	stepBits      int // The number of bits of a step in the stream, minus 1. Zero is for no steps.
	stepPrecision int // The number of additional fractional bits of a step.

	factors  [maxChannels]int32
	steps    [maxChannels]int32 // The change of each factor in an access unit.
	hasSteps bool
}

// matrices is the list of matrices of a substream. The decoder applies them one after the other.
type matrices struct {
	list  [mostMatrices]matrix
	count int
}

// used returns the matrices in the list.
func (m *matrices) used() []matrix { return m.list[:m.count] }

// read reads the matrices of a substream that has the first or the second syntax. The result is false if they are incorrect.
//
// Parameters:
//   - r: the data of the substream.
//   - s: the syntax.
//   - channels: the number of channels.
func (m *matrices) read(r *bitio.Reader, s syntax, channels int) bool {
	inputs := channels
	if s == syntaxNoiseChannels {
		inputs += noiseChannels
	}
	m.count = int(r.Bits(4))
	for i := range m.used() {
		x := &m.list[i]
		*x = matrix{output: int(r.Bits(4)), precision: int(r.Bits(4)), lowBits: int(r.Bits(1))}
		if x.output >= channels || x.precision > mostFraction {
			return false
		}
		for ch := range inputs {
			if r.Flag() {
				x.factors[ch] = r.Signed(x.precision+2) << (fraction - x.precision)
			}
		}
		if s == syntaxNoiseTable {
			x.noiseShift = int(r.Bits(4))
		}
	}
	return true
}

// readObjects reads the matrices of a substream that has the syntax for objects. The result is false if they are incorrect.
//
// Parameters:
//   - r: the data of the substream.
//   - channels: the number of channels.
func (m *matrices) readObjects(r *bitio.Reader, _ syntax, channels int) bool {
	if r.Flag() {
		if r.Flag() && !m.readSetup(r, channels) {
			return false
		}
		for i := range m.used() {
			x := &m.list[i]
			for ch := range channels {
				x.factors[ch] = 0
				if x.coded>>ch&1 != 0 {
					x.factors[ch] = r.Signed(x.precision+2) << (fraction + x.shift - x.precision)
				}
			}
		}
	}
	if !r.Flag() { // The factors do not change in the access unit.
		for i := range m.used() {
			m.list[i].steps, m.list[i].hasSteps = [maxChannels]int32{}, false
		}
		return true
	}
	if r.Flag() {
		m.readSteps(r, channels)
	}
	return true
}

// readSetup reads the parameters of the matrices that do not change with the factors. The result is false if they are incorrect.
//
// Parameters:
//   - r: the data of the substream.
//   - channels: the number of channels.
func (m *matrices) readSetup(r *bitio.Reader, channels int) bool {
	m.count = int(r.Bits(4)) + 1
	for i := range m.used() {
		x := &m.list[i]
		x.output, x.precision, x.shift = int(r.Bits(4)), int(r.Bits(4)), int(r.Bits(3))-1
		x.lowBits, x.noiseShift, x.coded = int(r.Bits(2)), int(r.Bits(4)), r.Bits(channels)
		if x.output >= channels || x.precision > mostFraction {
			return false
		}
	}
	return true
}

// readSteps reads the changes of the factors.
//
// Parameters:
//   - r: the data of the substream.
//   - channels: the number of channels.
func (m *matrices) readSteps(r *bitio.Reader, channels int) {
	if r.Flag() {
		for i := range m.used() {
			x := &m.list[i]
			x.stepBits, x.stepPrecision = int(r.Bits(4)), int(r.Bits(2))
		}
	}
	for i := range m.used() {
		x := &m.list[i]
		x.steps, x.hasSteps = [maxChannels]int32{}, false
		if x.stepBits == 0 {
			continue
		}
		for ch := range channels {
			if x.coded>>ch&1 != 0 {
				x.steps[ch] = r.Signed(x.stepBits+1) << (fraction + x.shift - x.precision - x.stepPrecision)
				x.hasSteps = x.hasSteps || x.steps[ch] != 0
			}
		}
	}
}

// advance changes the factors to their values for the next access unit.
func (m *matrices) advance() {
	for i := range m.used() {
		if x := &m.list[i]; x.hasSteps {
			for ch, step := range x.steps {
				x.factors[ch] += step
			}
		}
	}
}

// span is a part of an access unit.
type span struct {
	start, end int // The first sample, and the position after the last one.
	size       int // The number of samples in the access unit.
}

// apply changes the samples of the output channel.
//
// Parameters:
//   - samples: the samples of all channels in the access unit.
//   - part: the samples to change.
//   - lowBits: the low bits of each sample in the access unit.
//   - noise: the noise for the access unit.
//   - order: the number of matrices from this one to the last one. It selects the values of the noise.
//   - mask: the bits of a sample that are not always zero. It has no effect if the stream has the low bits.
func (x *matrix) apply(samples *block, part span, lowBits *[maxUnitSize]uint8, noise []int8, order int, mask int32) {
	var memory [maxUnitSize]int64
	sums := memory[part.start:part.end]
	if x.hasSteps {
		addProducts(sums, samples, x.steps[:], part)
		// The first line calculates the change for a sample, and the second one for its position.
		reciprocal := int64(1<<16/part.size) << 2
		for i, v := range sums {
			sums[i] = v >> fraction * int64(part.start+i) * reciprocal
		}
	}
	addProducts(sums, samples, x.factors[:], part)
	if x.noiseShift > 0 {
		shift := x.noiseShift + fraction - 7
		index := order + part.start*(2*order+1)
		for i := range sums {
			sums[i] += int64(noise[index&(len(noise)-1)]) << shift
			index += 2*order + 1
		}
	}
	dst := samples[x.output][part.start:part.end]
	if x.lowBits == 0 {
		for i, v := range sums[:len(dst)] {
			dst[i] = int32(v>>fraction) & mask
		}
		return
	}
	for i, low := range lowBits[part.start:part.end][:len(dst)] {
		dst[i] = int32(sums[i]>>fraction) + int32(low)
	}
}

// addProducts adds the products of the channels and their factors.
//
// Parameters:
//   - sums: the function adds the products to these values.
//   - samples: the samples of all channels in the access unit.
//   - factors: the factor of each channel.
//   - part: the samples to use.
func addProducts(sums []int64, samples *block, factors []int32, part span) {
	for ch, factor := range factors {
		if factor == 0 {
			continue
		}
		for i, v := range samples[ch][part.start:part.end][:len(sums)] {
			sums[i] += int64(v) * int64(factor)
		}
	}
}

// noise makes the small random values that the encoder used.
type noise struct {
	seed  uint32
	shift int // The level for the first syntax.
	table [noiseSize]int8
}

// fillChannels makes the noise for two channels.
//
// Parameters:
//   - a: the samples of the first channel.
//   - b: the samples of the second channel.
func (n *noise) fillChannels(a, b []int32) {
	const mask = 1<<23 - 1
	for i := range a {
		high := n.seed >> 7
		a[i], b[i] = int32(int8(n.seed>>15))<<n.shift, int32(int8(high))<<n.shift
		n.seed = (high ^ high<<5 ^ n.seed<<16) & mask
	}
}

// fill makes the noise for an access unit.
//
// Parameters:
//   - table: the function writes the values here.
func (n *noise) fill(table []int8) {
	const mask = 1<<23 - 1
	values := mlp.NoiseTable()
	for i := range table {
		index := n.seed >> 15
		table[i] = values[index&0xFF]
		n.seed = (n.seed<<8 ^ index ^ index<<5) & mask
	}
}

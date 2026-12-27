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

package truehd

import (
	"encoding/binary"
	"math/rand/v2"

	"github.com/avsuite-go/ffmpeg/atmos/emdf"
	"github.com/avsuite-go/ffmpeg/avcodec/mlp"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the properties of the streams for the tests.
const (
	testUnitSize = 40 // The number of samples in an access unit for 48000 Hz.
	testInterval = 6  // The number of access units from one major header to the next one.
	testObjects  = 12 // The number of channels of the presentation with objects.
)

// testSubstreams has the channels of each substream. The outputs are for the presentation that ends with the substream.
var testSubstreams = [presentationCount]struct {
	syntax               syntax
	first, last, outputs int
}{{syntaxNoiseChannels, 0, 1, 2}, {syntaxNoiseTable, 2, 5, 6}, {syntaxNoiseTable, 6, 7, 8}, {syntaxObjects, 8, 11, testObjects}}

// streamWriter makes a stream with random parameters and random samples. It uses all parts of the syntax, but no encoder would
// make such a stream.
type streamWriter struct {
	bitio.Writer
	random   *rand.Rand
	unit     int // The number of access units before this one.
	matrices [presentationCount]testMatrices
	steps    [presentationCount][maxChannels]int
	channels [presentationCount][maxChannels]testChannel
	codes    [3][][2]int // The bits and the length of the code for each symbol.
}

// testChannel has the parameters of a channel that change the syntax of the samples.
type testChannel struct{ codebook, bits int }

// testMatrices has the parameters of the matrices that change the syntax of the samples and of the factors.
type testMatrices struct {
	count                        int
	lowBits, precision, stepBits [mostMatrices]int
	coded                        [mostMatrices]uint32
}

// newStreamWriter makes a generator.
//
// Parameters:
//   - seed: a number that selects the stream.
func newStreamWriter(seed uint64) *streamWriter {
	w := &streamWriter{random: rand.New(rand.NewPCG(seed, 0))}
	const longest = 9 // The number of bits of the longest code.
	for table := range w.codes {
		w.codes[table] = make([][2]int, 18)
		for bits := 1<<longest - 1; bits > 0; bits-- {
			r := bitio.NewReader([]byte{byte(bits >> 1), byte(bits << 7)})
			if symbol := r.VLC(mlp.ResidualCode(table + 1)); symbol >= 0 && int(symbol) < len(w.codes[table]) {
				w.codes[table][symbol] = [2]int{bits >> (longest - r.Position()), r.Position()}
			}
		}
	}
	return w
}

// number writes a random number and returns it.
//
// Parameters:
//   - size: the number of bits.
//   - low: the smallest value.
//   - high: the largest value.
func (w *streamWriter) number(size, low, high int) int {
	v := low + w.random.IntN(high-low+1)
	w.Bits(size, uint32(v)&(1<<size-1))
	return v
}

// chance writes a random flag and returns it.
//
// Parameters:
//   - n: the probability is 1/n.
func (w *streamWriter) chance(n int) bool {
	v := w.random.IntN(n) == 0
	w.Flag(v)
	return v
}

// makeUnit makes the next access unit.
func (w *streamWriter) makeUnit() []byte {
	isKey := w.unit%testInterval == 0
	var header, body []byte
	if isKey {
		header = makeHeader()
	}
	for i := range testSubstreams {
		w.Writer = bitio.NewWriter(nil)
		w.writeSubstream(i, isKey)
		body = append(body, w.Bytes()...)
		word := uint16(len(body) / 2)
		if !isKey {
			word |= 0x4000
		}
		header = binary.BigEndian.AppendUint16(header, word)
	}
	directory := header[len(header)-2*len(testSubstreams):]
	if isKey {
		body = append(body, w.makeMetadata()...)
	}

	unit := make([]byte, 4, 4+len(header)+len(body))
	binary.BigEndian.PutUint16(unit, uint16(4+len(header)+len(body))/2)
	binary.BigEndian.PutUint16(unit[2:], uint16(w.unit*testUnitSize))
	sum := byte(0xF0)
	for _, b := range append(append([]byte{}, unit...), directory...) {
		sum ^= b ^ b<<4
	}
	unit[0] |= sum & 0xF0
	w.unit++
	return append(append(unit, header...), body...)
}

// makeHeader makes a major header.
func makeHeader() []byte {
	w := bitio.NewWriter(nil)
	for _, f := range [][2]uint32{
		{32, syncWord}, {4, 0}, {8, 0}, {5, 0xF}, {2, 0}, {13, 0x4F}, {16, 0xB752}, {16, flagEvolution}, {16, 0},
		{16, 0x7FFF}, {4, presentationCount}, {2, 0}, {2, 3}, {8, 0xFC}, {32, 0}, {32, 1},
		{4, 1}, {5, 0}, {6, 0}, {5, testObjects - 1}, {1, 1}, {1, 1}, {10, 0}, {16, 0},
	} {
		w.Bits(int(f[0]), f[1])
	}
	data := w.Bytes()
	end := len(data) - 4
	sum := uint16(headerCheck.Update(0, data[:end])) ^ binary.BigEndian.Uint16(data[end:])
	binary.BigEndian.PutUint16(data[end+2:], sum)
	return data
}

// writeSubstream writes the blocks of a substream.
//
// Parameters:
//   - index: the index of the substream.
//   - isKey: the access unit has a major header.
func (w *streamWriter) writeSubstream(index int, isKey bool) {
	sizes := [][]int{{40}, {8, 32}, {16, 8, 16}, {24, 16}}[w.random.IntN(4)]
	for i, size := range sizes {
		w.Flag(true)
		isStart := isKey && i == 0
		if w.Flag(isStart); isStart {
			w.writeStart(index)
		}
		w.writeParameters(index, size, isStart)
		w.writeSamples(index, size)
		w.Flag(i == len(sizes)-1)
	}
	w.Bits(-w.Len()&15, 0)
}

// writeStart writes the header that sets all parameters to their first values.
//
// Parameters:
//   - index: the index of the substream.
func (w *streamWriter) writeStart(index int) {
	s := testSubstreams[index]
	w.matrices[index], w.steps[index] = testMatrices{}, [maxChannels]int{}
	for ch := range w.channels[index] {
		w.channels[index][ch] = testChannel{bits: mostCodedBits}
	}
	start := w.Len()
	w.Bits(14, uint32(s.syntax))
	w.Bits(16, uint32(uint16((w.unit+2)*testUnitSize)))
	w.Bits(4, uint32(s.first))
	w.Bits(4, uint32(s.last))
	w.Bits(4, uint32(s.outputs-1))
	w.number(4, 0, 4)
	w.number(23, 0, 1<<23-1)
	for _, f := range [][2]uint32{{4, 7}, {5, 24}, {5, 24}, {5, 24}, {1, 0}, {8, 0}, {16, 0}} {
		w.Bits(int(f[0]), f[1])
	}
	for _, position := range w.random.Perm(s.outputs) {
		w.Bits(6, uint32(position))
	}
	end := w.Len()
	written := w.Writer // Bytes adds zeros to the copy, not to the stream.
	r := bitio.NewReader(append([]byte{}, written.Bytes()...))
	r.Skip(start)
	w.Bits(8, bitSum(&r, end-start))
}

// writeParameters writes the parameters before a block.
//
// Parameters:
//   - index: the index of the substream.
//   - size: the number of samples in the block.
//   - isStart: all parameters have their first values.
func (w *streamWriter) writeParameters(index, size int, isStart bool) {
	s := testSubstreams[index]
	w.Flag(false) // The list of the parts does not change.
	w.Flag(true)
	w.Bits(9, uint32(size))
	if hasMatrices := isStart || w.random.IntN(3) == 0; hasMatrices {
		w.Flag(true)
		if s.syntax == syntaxObjects {
			w.writeObjectMatrices(index, isStart)
		} else {
			w.writeMatrices(index)
		}
	} else {
		w.Flag(false)
	}
	if w.chance(4) {
		for range s.outputs {
			w.number(4, -2, 2)
		}
	}
	if w.chance(4) {
		for ch := range s.last + 1 {
			w.steps[index][ch] = w.number(4, 0, 3)
		}
	}
	for ch := s.first; ch <= s.last; ch++ {
		w.Flag(true)
		if w.chance(2) {
			w.writeFilter(4, false)
		}
		if w.chance(3) {
			w.writeFilter(3, true)
		}
		if w.chance(3) {
			w.number(15, -100, 100)
		}
		c := &w.channels[index][ch]
		c.codebook = w.number(2, 0, 3)
		c.bits = w.number(5, 3, 14)
	}
}

// writeFilter writes a part of the prediction filter.
//
// Parameters:
//   - most: the largest order.
//   - canHaveHistory: the part can have the last values.
func (w *streamWriter) writeFilter(most int, canHaveHistory bool) {
	const shift, bits = 8, 6
	order := w.number(4, 0, most)
	if order == 0 {
		return
	}
	w.Bits(4, shift)
	w.Bits(5, bits)
	w.Bits(3, 0)
	for range order {
		w.number(bits, -1<<(bits-1), 1<<(bits-1)-1)
	}
	if w.Flag(canHaveHistory); canHaveHistory {
		w.Bits(4, 5)
		w.number(4, 0, 6)
		for range order {
			w.number(5, -16, 15)
		}
	}
}

// writeMatrices writes the matrices of a substream without objects.
//
// Parameters:
//   - index: the index of the substream.
func (w *streamWriter) writeMatrices(index int) {
	s, m := testSubstreams[index], &w.matrices[index]
	inputs := s.outputs
	if s.syntax == syntaxNoiseChannels {
		inputs += noiseChannels
	}
	m.count = w.number(4, 0, 6)
	for i := range m.count {
		w.number(4, 0, s.outputs-1)
		precision := w.number(4, 4, mostFraction)
		m.lowBits[i] = w.number(1, 0, 1)
		for range inputs {
			if w.chance(3) {
				w.number(precision+2, -1<<(precision-1), 1<<(precision-1))
			}
		}
		if s.syntax == syntaxNoiseTable {
			w.number(4, 0, 6)
		}
	}
}

// writeObjectMatrices writes the matrices of the substream with objects.
//
// Parameters:
//   - index: the index of the substream.
//   - isFirst: the stream must have all parameters.
func (w *streamWriter) writeObjectMatrices(index int, isFirst bool) {
	s, m := testSubstreams[index], &w.matrices[index]
	w.Flag(true)
	if w.Flag(isFirst); isFirst {
		m.count = w.number(4, 5, mostMatrices-1) + 1
		for i := range m.count {
			w.number(4, 0, s.outputs-1)
			m.precision[i] = w.number(4, 6, mostFraction)
			w.number(3, 0, 2)
			m.lowBits[i] = w.number(2, 0, 2)
			w.number(4, 0, 6)
			m.coded[i] = uint32(w.number(s.outputs, 0, 1<<s.outputs-1))
		}
	}
	// factors writes a random value for each coded factor of a matrix.
	factors := func(matrix, size, limit int) {
		for ch := range s.outputs {
			if m.coded[matrix]>>ch&1 != 0 {
				w.number(size, -limit, limit)
			}
		}
	}
	for i := range m.count {
		factors(i, m.precision[i]+2, 1<<(m.precision[i]-2))
	}
	hasSteps := isFirst || w.random.IntN(3) > 0
	if w.Flag(hasSteps); !hasSteps {
		return
	}
	w.Flag(true)
	if w.Flag(isFirst); isFirst {
		for i := range m.count {
			m.stepBits[i] = w.number(4, 0, 4)
			w.number(2, 0, 3)
		}
	}
	for i, bits := range m.stepBits[:m.count] {
		if bits > 0 {
			factors(i, bits+1, 1<<bits-1)
		}
	}
}

// writeSamples writes the residual of a block.
//
// Parameters:
//   - index: the index of the substream.
//   - size: the number of samples.
func (w *streamWriter) writeSamples(index, size int) {
	s, m := testSubstreams[index], &w.matrices[index]
	for range size {
		for _, n := range m.lowBits[:m.count] {
			if n > 0 {
				w.number(n, 0, 1<<n-1)
			}
		}
		for ch := s.first; ch <= s.last; ch++ {
			c := w.channels[index][ch]
			if c.codebook > 0 {
				codes := w.codes[c.codebook-1]
				code := codes[w.random.IntN(len(codes))]
				if code[1] > 0 {
					w.Bits(code[1], uint32(code[0]))
				} else {
					w.Bits(codes[7][1], uint32(codes[7][0]))
				}
			}
			if low := c.bits - w.steps[index][ch]; low > 0 {
				w.number(low, 0, 1<<low-1)
			}
		}
	}
}

// makeMetadata makes the additional data of an access unit. It has a random position for each object.
func (w *streamWriter) makeMetadata() []byte {
	w.Writer = bitio.NewWriter(nil)
	for _, f := range [][2]uint32{{2, 0}, {3, 0}, {5, emdf.ObjectMetadata}, {4, 0}, {1, 1}} { // The header, and the configuration.
		w.Bits(int(f[0]), f[1])
	}
	const (
		elementSize = 61              // The number of bytes of the element with the positions.
		payloadSize = elementSize + 4 // This includes the headers.
	)
	w.Bits(8, payloadSize)
	w.Flag(false)
	start := w.Len()
	for _, f := range [][2]uint32{
		{2, 0}, {5, testObjects - 1}, {1, 1}, {1, 1}, {1, 0}, {4, 1}, // The program, and the number of elements.
		{4, 1}, {4, (elementSize-1)>>4 - 1}, {1, 1}, {4, (elementSize - 1) & 15}, {1, 0}, {1, 0}, // The type and the size.
		{2, 0}, {3, 0}, {6, 2}, {2, 1}, {1, 1}, // One update, which is 64 samples later and has a ramp.
		{1, 0}, {2, 0}, {1, 1}, {1, 0}, // The channel for low frequencies.
	} {
		w.Bits(int(f[0]), f[1])
	}
	for range testObjects - 1 {
		w.Flag(false)
		w.Bits(2, 2)
		w.number(6, 0, 63) // The gain.
		w.Flag(true)
		w.number(6, 0, 62)
		w.number(6, 0, 62)
		w.Flag(true)
		w.number(4, 0, 15)
		w.Flag(false)
		w.number(4, 0, 15) // The loudspeakers that a renderer can use.
		w.Bits(2, 1)
		w.number(5, 0, 31) // The size.
		w.Bits(3, 0)
	}
	for w.Len()-start < payloadSize*8 {
		w.Flag(false)
	}
	w.Bits(5, 0) // The end of the list.
	w.Bits(4, 4) // The size of the protection.
	w.Bits(8, 0)
	w.Align()
	frame := w.Bytes()

	size := (2 + len(frame) + 1 + 1) / 2 // The last byte is a check.
	data := make([]byte, 4, 2+size*2)
	binary.BigEndian.PutUint16(data, uint16(size))
	data[0] |= (data[0]&15 ^ data[1]>>4 ^ data[1]&15 ^ 15) << 4
	binary.BigEndian.PutUint16(data[2:], uint16(len(frame)))
	data = append(data, frame...)[:2+size*2]
	sum := byte(0xA9)
	for _, b := range data[2:] {
		sum ^= b
	}
	data[len(data)-1] = sum
	return data
}

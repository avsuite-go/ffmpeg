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

// Ported to Go from truehd/src/structs/restart_header.rs, truehd/src/structs/block.rs, truehd/src/structs/channel.rs,
// truehd/src/structs/substream.rs and truehd/src/process/decode.rs in truehd 0.9.0.

package truehd

import (
	"fmt"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/mlp"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	maxChannels = 16
	maxUnitSize = 160 // The largest number of samples in an access unit.

	mostCodedBits = 24 // The largest number of low bits of a residual that also has a variable-length code.
)

var (
	errSubstream = fmt.Errorf("incorrect TrueHD substream: %w", avutil.ErrInvalidData)
	errLength    = fmt.Errorf("incorrect length of a TrueHD substream: %w", avutil.ErrInvalidData)
)

// syntax is the type of a substream. The number is the start of its first header.
type syntax uint32

// These are the values of [syntax].
const (
	syntaxNoiseChannels syntax = 0x31EA + iota // Two more channels have the noise. MLP streams also have this syntax.
	syntaxNoiseTable                           // The noise comes from a table.
	syntaxObjects                              // There are more matrices, and their factors can change in an access unit.
)

// These are the parts of the parameters that a block can change. Each one is a bit in the field present.
const (
	partPresence = 1 << (7 - iota)
	partBlockSize
	partMatrices
	partOutputShifts
	partSteps
	partForward
	partFeedback
	partOffset
)

// channel has the parameters to read and predict the samples of a channel.
type channel struct {
	filter   mlp.Predictor
	offset   int32 // The value to add to each residual.
	codebook int   // The table for the variable-length codes, or zero if there are only low bits.
	bits     int   // The number of bits after the code, which includes step.
	step     int   // The number of low bits that are always zero.
}

// mask returns the bits of a sample that are not always zero.
func (c *channel) mask() int32 { return -1 << c.step }

// base returns the value to add to a code and its low bits. It includes the center of the codes.
func (c *channel) base() int32 {
	const center = 7 // The symbol of the code for zero.
	low := c.bits - c.step
	shift, base := low-1, c.offset
	if c.codebook > 0 {
		shift = low + 2 - c.codebook
		base -= center << low
	}
	if shift >= 0 {
		base -= 1 << shift
	}
	return base
}

// substream is a part of the stream that has some of the channels. The parameters stay the same until the stream changes them.
type substream struct {
	isStarted  bool   // The decoder has the first parameters.
	outputTime uint16 // The time of the access unit in samples.

	syntax      syntax
	first, last int                // The channels in the substream.
	outputs     int                // The number of channels after the matrices.
	assignment  [maxChannels]uint8 // The position in the output for each channel.
	hasSizes    bool               // Each block has a size and a check.

	present   uint32
	blockSize int
	channels  [maxChannels]channel
	shifts    [maxChannels]int8 // The number of bits to shift each channel of the output to the left.
	matrices  matrices
	noise     noise

	// These values are for one access unit.
	position int // The number of samples.
	removed  int // The number of samples to remove from the end.
	lowBits  [mostMatrices][maxUnitSize]uint8
}

// unit is an access unit during the decoding.
type unit struct {
	size    int // The number of samples if the stream does not end.
	samples block
}

// decode reads all blocks of an access unit and applies the prediction filters.
//
// Parameters:
//   - u: the access unit. The function writes the samples of the channels in the substream.
//   - data: the data of the substream.
//   - isChecked: the data ends with two bytes to find errors.
//   - isLast: no other substream follows. The function applies the matrices.
//
// The result is false if the access unit has the same time as the one before it. The program must then ignore it.
func (s *substream) decode(u *unit, data []byte, isChecked, isLast bool) (isNew bool, err error) {
	r := bitio.NewReader(data)
	s.position = 0
	for isEnd := false; !isEnd; isEnd = r.Flag() {
		hasParameters := r.Flag()
		if hasParameters && r.Flag() {
			if isNew, err := s.start(&r); !isNew || err != nil {
				return false, err
			}
		} else if s.position == 0 {
			s.outputTime += uint16(u.size)
		}
		if !s.isStarted || hasParameters && !s.readParameters(&r, u.size) {
			return false, errSubstream
		}
		part := span{s.position, s.position + s.blockSize, u.size}
		if part.end > u.size {
			return false, fmt.Errorf("too many samples in a TrueHD access unit: %w", avutil.ErrInvalidData)
		}
		if err := s.readBlock(&r, &u.samples, part); err != nil {
			return false, err
		}
		if r.Left() <= 0 {
			return false, errLength
		}
		if isLast {
			s.applyMatrices(&u.samples, part)
		}
		s.position = part.end
	}
	r.Skip(-r.Position() & 15)
	return true, s.readEnd(&r, isChecked)
}

// start reads the header that sets all parameters to their first values.
//
// Parameters:
//   - r: the data of the substream.
//
// The result is false if the header starts an access unit that has the same time as the one before it.
func (s *substream) start(r *bitio.Reader) (isNew bool, err error) {
	start := *r
	next := substream{syntax: syntax(r.Bits(14)), outputTime: uint16(r.Bits(16)), position: s.position}
	if s.isStarted && s.position == 0 && s.outputTime == next.outputTime {
		return false, nil
	}
	next.first, next.last, next.outputs = int(r.Bits(4)), int(r.Bits(4)), int(r.Bits(4))+1
	most := maxChannels
	if next.syntax == syntaxNoiseChannels {
		most -= noiseChannels
	}
	if next.syntax < syntaxNoiseChannels || next.syntax > syntaxObjects || next.first > next.last+1 || next.outputs > most {
		return false, errSubstream
	}
	next.noise.shift, next.noise.seed = int(r.Bits(4)), r.Bits(23)
	r.Skip(4 + 5 + 5 + 5) // These are the largest values of parameters.
	next.hasSizes = r.Flag()
	r.Skip(8 + 16)    // A check of the last samples, and the control of the dynamic range.
	used := uint32(0) // One bit for each position.
	for ch := range next.outputs {
		position := r.Bits(6)
		next.assignment[ch] = uint8(position)
		used |= 1 << position
	}
	if sum := bitSum(&start, r.Position()-start.Position()); used != 1<<next.outputs-1 || r.Bits(8) != sum {
		return false, errSubstream
	}

	next.isStarted, next.present, next.blockSize = true, 0xFF, 8
	for i := range next.channels {
		next.channels[i].bits = mostCodedBits
	}
	*s = next
	return true, nil
}

// bitSum calculates the check of a header. The header does not start at a byte of the stream, thus the function reads single bits.
//
// Parameters:
//   - r: the header.
//   - count: the number of bits.
func bitSum(r *bitio.Reader, count int) (sum uint32) {
	const polynomial = 0x11D
	for range count {
		if sum = sum<<1 | r.Bit(); sum > 0xFF {
			sum ^= polynomial
		}
	}
	return sum
}

// readParameters reads the parameters that can change in each block. The result is false if they are incorrect.
//
// Parameters:
//   - r: the data of the substream.
//   - unitSize: the largest size of a block.
func (s *substream) readParameters(r *bitio.Reader, unitSize int) bool {
	// has tells if a part can be in the stream, and is there.
	has := func(part uint32) bool { return s.present&part != 0 && r.Flag() }
	if has(partPresence) {
		s.present = r.Bits(8)
	}
	if has(partBlockSize) {
		if s.blockSize = int(r.Bits(9)); s.blockSize < 8 || s.blockSize > unitSize {
			return false
		}
	}
	if has(partMatrices) {
		read := s.matrices.read
		if s.syntax == syntaxObjects {
			read = s.matrices.readObjects
		}
		if !read(r, s.syntax, s.outputs) {
			return false
		}
	}
	if has(partOutputShifts) {
		for i := range s.outputs {
			s.shifts[i] = int8(r.Signed(4))
		}
	}
	if has(partSteps) {
		for i := range s.last + 1 {
			s.channels[i].step = int(r.Bits(4))
		}
	}
	for i := s.first; i <= s.last; i++ {
		if r.Flag() && !s.readChannel(&s.channels[i], r) {
			return false
		}
	}
	return true
}

// readChannel reads the parameters of a channel. The result is false if they are incorrect.
//
// Parameters:
//   - c: the channel.
//   - r: the data of the substream.
func (s *substream) readChannel(c *channel, r *bitio.Reader) bool {
	if !c.filter.Read(r, s.present&partForward != 0, s.present&partFeedback != 0) {
		return false
	}
	if s.present&partOffset != 0 && r.Flag() {
		c.offset = r.Signed(15)
	}
	c.codebook, c.bits = int(r.Bits(2)), int(r.Bits(5))
	return s.syntax == syntaxObjects || c.codebook == 0 || c.bits <= mostCodedBits
}

// readBlock reads the residual of a block and applies the prediction filters.
//
// Parameters:
//   - r: the data of the substream.
//   - samples: the function writes the samples of the channels here.
//   - part: the position of the block in the access unit.
func (s *substream) readBlock(r *bitio.Reader, samples *block, part span) error {
	var bases [maxChannels]int32
	for ch := s.first; ch <= s.last; ch++ {
		c := &s.channels[ch]
		if c.step > c.bits {
			return errSubstream
		}
		bases[ch] = c.base()
	}
	size := 0
	if s.hasSizes {
		size = int(r.Bits(16))
	}
	start := r.Position()
	for i := part.start; i < part.end; i++ {
		for j := range s.matrices.used() {
			if n := s.matrices.list[j].lowBits; n > 0 {
				s.lowBits[j][i] = uint8(r.Bits(n))
			}
		}
		for ch := s.first; ch <= s.last; ch++ {
			c := &s.channels[ch]
			value := int32(0)
			if c.codebook > 0 {
				if value = r.VLC(mlp.ResidualCode(c.codebook)); value < 0 {
					return fmt.Errorf("incorrect code in a TrueHD substream: %w", avutil.ErrInvalidData)
				}
			}
			if low := c.bits - c.step; low > 0 {
				value = value<<low + int32(r.Bits(low))
			}
			samples[ch][i] = (value + bases[ch]) << c.step
		}
	}
	if s.hasSizes {
		if r.Position()-start != size {
			return errLength
		}
		r.Skip(8)
	}
	for ch := s.first; ch <= s.last; ch++ {
		c := &s.channels[ch]
		c.filter.Apply(samples[ch][part.start:part.end], c.mask())
	}
	return nil
}

// applyMatrices calculates the channels of the output from the channels of the substreams.
//
// Parameters:
//   - samples: the samples of all channels in the access unit.
//   - part: the position of the block in the access unit.
func (s *substream) applyMatrices(samples *block, part span) {
	table := s.noise.table[:1<<bits.Len(uint(part.size-1))]
	if s.syntax == syntaxNoiseChannels {
		s.noise.fillChannels(samples[s.outputs][part.start:part.end], samples[s.outputs+1][part.start:part.end])
	} else if part.start == 0 {
		s.noise.fill(table)
	}
	for i := range s.matrices.used() {
		x := &s.matrices.list[i]
		x.apply(samples, part, &s.lowBits[i], table, s.matrices.count-i, s.channels[x.output].mask())
	}
	if part.end == part.size {
		s.matrices.advance()
	}
	for ch, shift := range s.shifts[:s.outputs] {
		if shift == 0 {
			continue
		}
		left, right := max(shift, 0), max(-shift, 0)
		for i, v := range samples[ch][part.start:part.end] {
			samples[ch][part.start+i] = v >> right << left
		}
	}
}

// readEnd reads the data after the last block.
//
// Parameters:
//   - r: the data of the substream.
//   - isChecked: the data ends with two bytes to find errors.
func (s *substream) readEnd(r *bitio.Reader, isChecked bool) error {
	const (
		endMarker  = 0x348D3 // The stream ends or changes after the access unit.
		markerSize = 18
	)
	left := r.Left()
	if isChecked {
		left -= 16
	}
	if left < 0 {
		return errLength
	}
	s.removed = 0
	if left >= 32 && r.Peek(markerSize) == endMarker {
		r.Skip(markerSize)
		if r.Flag() {
			s.removed = min(int(r.Bits(13)), s.position)
		}
	}
	return nil
}

// write copies the samples to a frame. The samples have 24 bits, and the frame has 32 bits for each one.
//
// Parameters:
//   - dst: the data of the frame. It has the samples of all channels one after the other.
//   - samples: the samples after the matrices.
//   - order: the position in the stream for each channel of the frame.
func (s *substream) write(dst []int32, samples *block, order []int) {
	const depth = 8
	var sources [maxChannels]int // The channel for each position in the stream.
	for ch, position := range s.assignment[:s.outputs] {
		sources[position] = ch
	}
	for i, position := range order {
		dst := dst[i:]
		for j, v := range samples[sources[position]][:s.position-s.removed] {
			dst[j*len(order)] = v << depth
		}
	}
}

// MLP encoder
// Copyright (c) 2008 Ramiro Polla
// Copyright (c) 2016-2019 Jai Luthra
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

// Ported to Go from libavcodec/mlpenc.c in FFmpeg 9.1.

package mlp

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/crc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// partCheck is the check at the end of a substream.
var partCheck = crc.New(8, 0x63)

// unusedCode is the code for a sample size or a sample rate that is not in use.
const unusedCode = 0xF

// peakRateCode returns the code of the largest bit rate.
//
// Parameters:
//   - sampleRate: the sample rate.
func peakRateCode(sampleRate int) uint32 {
	const largest = 9600000
	return uint32((largest<<4 - 8) / sampleRate)
}

// sampleRateCode returns the code of a sample rate. Refer to [sampleRate].
//
// Parameters:
//   - rate: the sample rate.
//   - shift: the binary logarithm of the ratio to 44100 Hz or 48000 Hz.
func sampleRateCode(rate, shift int) uint32 {
	if rate%44100 == 0 {
		return uint32(8 + shift)
	}
	return uint32(shift)
}

// writeCommon writes the part of a major header that is the same for the two codecs.
//
// Parameters:
//   - w: the receiver.
//   - flags: the flags of the stream.
//   - rate: the sample rate.
//   - parts: the number of substreams.
func writeCommon(w *bitio.Writer, flags uint32, rate, parts int) {
	const signature = 0xB752
	w.Bits(16, signature)
	w.Bits(16, flags)
	w.Bits(16, 0)
	w.Flag(true) // The bit rate is not constant.
	w.Bits(15, peakRateCode(rate))
	w.Bits(4, uint32(parts))
	w.Bits(4, 0)
}

// finishHeader fills the last bytes of a major header with zeros and adds the check.
//
// Parameters:
//   - w: the writer that has the header.
func finishHeader(w *bitio.Writer) (header [headerSize]byte) {
	copy(header[:], w.Bytes())
	binary.BigEndian.PutUint16(header[headerSize-2:], headerSum(header[:]))
	return header
}

// mlpInformation has the channel occupancy and the summary for the first codes of mlpMasks.
var mlpInformation = [...][2]uint32{
	{0x01, 0x1f}, {0x03, 0x1b}, {0x07, 0x1f}, {0x0F, 0x19}, {0x07, 0x03}, {0x0F, 0x1f}, {0x1F, 0x01}, {0x07, 0x1a}, {0x0F, 0x1f},
	{0x1F, 0x18}, {0x0F, 0x02}, {0x1F, 0x1f}, {0x3F, 0x00},
}

// mlpHeader makes the major header of an MLP stream.
//
// Parameters:
//   - p: the format of the stream.
//   - rateShift: refer to [sampleRateCode].
//   - parts: the number of substreams.
func mlpHeader(p *avcodec.Parameters, rateShift, parts int) (header [headerSize]byte, err error) {
	const (
		flagDVD = 0x4000

		infoStereo  = 1 // There are not more than two channels.
		infoRate192 = 2
		infoAlways  = 4
	)
	arrangement := slices.Index(mlpMasks[:], p.Layout.Mask)
	if arrangement < 0 || arrangement >= len(mlpInformation) {
		return header, fmt.Errorf("an MLP stream cannot have the channel layout %v: %w", p.Layout, avutil.ErrUnsupported)
	}
	info, sizeCode := uint32(infoAlways), uint32(0)
	if p.Layout.Channels <= 2 {
		info |= infoStereo
	}
	if rateShift == 2 {
		info |= infoRate192
	}
	if p.BitsPerRawSample == 24 {
		sizeCode = 2
	}
	rate := uint32(rateShift*4 + 8 + 2) // A different code of the sample rate.
	if p.SampleRate%44100 == 0 {
		rate--
	}

	w := bitio.NewWriter(header[:0])
	w.Bits(32, syncWord|typeMLP)
	w.Bits(4, sizeCode)
	w.Bits(4, unusedCode)
	w.Bits(4, sampleRateCode(p.SampleRate, rateShift))
	w.Bits(4, unusedCode)
	w.Bits(11, 0)
	w.Bits(5, uint32(arrangement))
	writeCommon(&w, flagDVD, p.SampleRate, parts)
	w.Bits(8, info)
	w.Bits(5, rate)
	w.Bits(5, uint32(p.BitsPerRawSample))
	w.Bits(6, mlpInformation[arrangement][0])
	w.Bits(16, 0) // The layout of the loudspeakers and the protection from copies.
	w.Bits(16, 0x8080)
	w.Bits(11, 0)
	w.Bits(5, mlpInformation[arrangement][1])
	return finishHeader(&w), nil
}

// trueHDGroups is the opposite of [trueHDMask].
//
// Parameters:
//   - mask: the channel layout.
func trueHDGroups(mask uint64) (groups uint32) {
	for i := range channelGroups {
		if group := trueHDMask(1 << i); mask&group == group {
			groups |= 1 << i
		}
	}
	return groups
}

// trueHDHeader makes the major header of a TrueHD stream.
//
// Parameters:
//   - p: the format of the stream.
//   - rateShift: refer to [sampleRateCode].
//   - parts: the number of substreams.
func trueHDHeader(p *avcodec.Parameters, rateShift, parts int) [headerSize]byte {
	const (
		infoStereo   = 0x14 // The substreams for each number of channels, if there is one substream.
		infoSurround = 0x3C // The same for two substreams.
		modifierMono = 3
	)
	info, mode := uint32(infoSurround), uint32(0)
	switch p.Layout.Channels {
	case 1:
		info, mode = infoStereo, modifierMono
	case 2:
		info, mode = infoStereo, uint32(modifierMatrix)
	}
	groups := trueHDGroups(p.Layout.Mask)

	var header [headerSize]byte
	w := bitio.NewWriter(header[:0])
	w.Bits(32, syncWord|typeTrueHD)
	w.Bits(4, sampleRateCode(p.SampleRate, rateShift))
	w.Bits(4, 0)
	// The field for the groups has only 5 bits. As in FFmpeg, the higher bits change the modifiers before it. This occurs if there
	// is a back center channel. The next field has all groups, and the decoders use that one.
	w.Bits(9, mode<<7|mode<<5|groups)
	w.Bits(2, mode)
	w.Bits(13, groups)
	writeCommon(&w, 0, p.SampleRate, parts)
	w.Bits(8, info)
	return finishHeader(&w)
}

// writeUnit writes an access unit. A decoder can start at the first one of a group.
//
// Parameters:
//   - index: the index of the frame in the group.
//   - isLast: the stream ends after the access unit.
//   - emit: the receiver of the packet.
func (e *encoder) writeUnit(index int, isLast bool, emit func(*avcodec.Packet) error) error {
	const (
		startSize      = 4
		wordSize       = 2 // The size of the header of a substream.
		flagNoRestart  = 0x4000
		flagHasChecks  = 0x2000
		largestLength  = 0xFFF // In words of two bytes.
		endMarker      = 0xD234
		flagsForLength = 0xE000 // The marker for the number of absent samples.
	)
	e.data = append(e.data[:0], make([]byte, startSize)...)
	flags := uint16(flagHasChecks | flagNoRestart)
	if index == 0 {
		e.data = append(e.data, e.header[:]...)
		flags = flagHasChecks
	}
	words := len(e.data)
	e.data = append(e.data, make([]byte, wordSize*len(e.parts))...)
	first := len(e.data)
	for i := range e.parts {
		w := bitio.NewWriter(e.part)
		e.writePart(&w, &e.parts[i], index)
		w.Bits(-w.Len()&15, 0)
		if isLast && e.missing > 0 {
			w.Bits(16, endMarker)
			w.Bits(16, uint32(flagsForLength|e.missing))
		}
		e.part = w.Bytes()
		sum := byte(0xA9)
		for _, b := range e.part {
			sum ^= b
		}
		final := len(e.part) - 1
		check := byte(partCheck.Update(0x3C, e.part[:final])) ^ e.part[final]
		e.data = append(append(e.data, e.part...), sum, check)
		binary.BigEndian.PutUint16(e.data[words+wordSize*i:], flags|uint16((len(e.data)-first)/2&largestLength))
	}

	data := e.data
	binary.BigEndian.PutUint16(data, uint16(len(data)/2&largestLength))
	binary.BigEndian.PutUint16(data[2:], e.output-uint16(e.parameters.FrameSize)) // The time of the input.
	data[0] |= (parity(data[:startSize], data[words:first]) ^ 0xF) << 4
	e.output += uint16(e.parameters.FrameSize)

	var packet avcodec.Packet
	defer packet.Release()
	packet.Allocate(len(data))
	copy(packet.Data, data)
	e.times.Remove(&packet, e.parameters.FrameSize)
	packet.Key = index == 0
	if e.parameters.ID == avcodec.TrueHD {
		// The access unit contains the number of absent samples. FFmpeg also gives the number to the container, and then a decoder
		// removes the samples two times.
		packet.SkipEnd = 0
	}
	return emit(&packet)
}

// writePart writes the blocks of a substream for an access unit.
//
// Parameters:
//   - w: the receiver.
//   - p: the substream.
//   - index: the index of the frame in the group.
func (e *encoder) writePart(w *bitio.Writer, p *encoderPart, index int) {
	if index > 0 {
		changes := e.changes(p, index+1)
		if w.Flag(changes != 0); changes != 0 {
			w.Flag(false) // There is no restart header.
			e.writeParameters(w, p, index+1, changes)
		}
		e.writeBlock(w, p, index+1)
		w.Flag(true)
		return
	}
	w.Bits(2, 3) // There are parameters and a restart header.
	e.writeRestart(w, p)
	e.writeParameters(w, p, 0, e.changes(p, 0))
	e.writeBlock(w, p, 0)
	w.Bits(3, 2) // There is one more block, and it has parameters without a restart header.
	e.writeParameters(w, p, 1, e.changes(p, 1))
	e.writeBlock(w, p, 1)
	w.Flag(true)
}

// writeRestart writes the restart header of a substream.
//
// Parameters:
//   - w: the receiver, which only has two bits.
//   - p: the substream.
func (e *encoder) writeRestart(w *bitio.Writer, p *encoderPart) {
	const marker = 0x31EA
	mostShift, mostBits, mostLow, check := 0, 0, 0, uint32(0)
	for i := range e.channels[:p.last+1] {
		c := &e.channels[i]
		mostShift = max(mostShift, c.outputShift)
		mostBits = max(mostBits, signedBits(c.largest))
		check ^= c.check << i
		if i >= p.first {
			for block := range e.count + 1 {
				mostLow = max(mostLow, c.codings[block].low+c.step)
			}
		}
	}
	if e.count < e.interval {
		mostLow = max(mostLow, usualLow) // As in FFmpeg, the absent blocks have the usual number.
	}
	old := p.check
	p.check = check

	w.Bits(14, marker)
	w.Bits(16, uint32(e.output))
	w.Bits(4, uint32(p.first))
	w.Bits(4, uint32(p.last))
	w.Bits(4, uint32(p.last))
	w.Bits(4+23, 0) // The noise.
	w.Bits(4, uint32(mostShift))
	w.Bits(5, uint32(mostLow))
	w.Bits(5, uint32(mostBits))
	w.Bits(5, uint32(mostBits))
	w.Flag(false) // The blocks have no sizes.
	w.Bits(8, old^old>>8^old>>16^old>>24)
	w.Bits(16, 0)
	for i := range p.last + 1 {
		w.Bits(6, uint32(i))
	}
	size, copied := w.Len(), *w
	w.Bits(8, uint32(restartCheck(copied.Bytes(), size)))
}

// restartCheck returns the check of a restart header. The two bits before the header only have an effect on the start value.
//
// Parameters:
//   - data: the data of the substream.
//   - size: the number of bits.
func restartCheck(data []byte, size int) byte {
	const polynomial = 0x11D
	last := size/8 - 1
	sum := crc.EBU8.Update(uint32(data[0]&0xC0), data[:last]) ^ uint32(data[last])
	for i := range size & 7 {
		if sum <<= 1; sum&0x100 != 0 {
			sum ^= polynomial
		}
		sum ^= uint32(data[last+1]>>(7-i)) & 1
	}
	return byte(sum)
}

// usualLow is the number of low bits after a restart header.
const usualLow = 24

// changes returns the parts of the parameters that are different from those of the block before.
//
// Parameters:
//   - p: the substream.
//   - block: the index of the block.
func (e *encoder) changes(p *encoderPart, block int) (parts uint32) {
	if block <= 2 {
		parts |= partBlockSize
	}
	if block == 0 && e.matrix.count > 0 {
		parts |= partMatrices
	}
	for i := range e.channels[:p.last+1] {
		c := &e.channels[i]
		if block == 0 && c.outputShift != 0 {
			parts |= partOutputShifts
		}
		if block == 0 && c.step != 0 {
			parts |= partSteps
		}
		if i < p.first {
			continue
		}
		if block == 1 {
			parts |= partForward
		}
		now, before := &c.codings[block], coding{low: usualLow - c.step}
		if block > 0 {
			before = c.codings[block-1]
		}
		if now.offset != before.offset {
			parts |= partOffset
		}
		if now.codebook != before.codebook || now.low != before.low {
			parts |= partPresence
		}
	}
	return parts
}

// writeParameters writes the parameters of a block.
//
// Parameters:
//   - w: the receiver.
//   - p: the substream.
//   - block: the index of the block.
//   - changes: the parts to write. The value partPresence tells that the coding is different. There is no flag for it.
func (e *encoder) writeParameters(w *bitio.Writer, p *encoderPart, block int, changes uint32) {
	has := func(part uint32) bool {
		w.Flag(changes&part != 0)
		return changes&part != 0
	}
	w.Flag(false) // All parts can be in the stream.
	if has(partBlockSize) {
		start, end := e.block(block)
		w.Bits(9, uint32(end-start))
	}
	if has(partMatrices) {
		e.matrix.write(w)
	}
	if has(partOutputShifts) {
		for i := range e.channels[:p.last+1] {
			w.Bits(4, uint32(e.channels[i].outputShift))
		}
	}
	if has(partSteps) {
		for i := range e.channels[:p.last+1] {
			w.Bits(4, uint32(e.channels[i].step))
		}
	}
	for i := p.first; i <= p.last; i++ {
		c := &e.channels[i]
		w.Flag(true)
		if has(partForward) {
			c.filter.write(w)
		}
		has(partFeedback)
		coding := &c.codings[block]
		if has(partOffset) {
			w.Bits(15, uint32(coding.offset))
		}
		w.Bits(2, uint32(coding.codebook))
		w.Bits(5, uint32(coding.low+c.step))
	}
}

// write writes the matrix.
//
// Parameters:
//   - w: the receiver.
func (m *encoderMatrix) write(w *bitio.Writer) {
	w.Bits(4, 1) // The number of matrices.
	w.Bits(4, uint32(m.output))
	w.Bits(4, uint32(m.fraction))
	w.Flag(m.hasLowBits)
	for _, factor := range m.factors {
		w.Flag(factor != 0)
		if factor != 0 {
			w.Bits(m.fraction+2, uint32(factor>>(fractionBits-m.fraction)))
		}
	}
	w.Bits(noiseChannels, 0)
}

// write writes the filter.
//
// Parameters:
//   - w: the receiver.
func (f *encoderFilter) write(w *bitio.Writer) {
	w.Bits(4, uint32(len(f.factors)))
	w.Bits(4, uint32(f.shift))
	w.Bits(5, uint32(f.size))
	w.Bits(3, uint32(f.sizeShift))
	for _, factor := range f.factors {
		w.Bits(f.size, uint32(factor>>f.sizeShift))
	}
	w.Flag(false) // There are no values from the samples before.
}

// writeBlock writes the residual of a block.
//
// Parameters:
//   - w: the receiver.
//   - p: the substream.
//   - block: the index of the block.
func (e *encoder) writeBlock(w *bitio.Writer, p *encoderPart, block int) {
	type source struct {
		values []int32
		offset int32
		low    int
		codes  []bitio.Code // Nil if there are only low bits.
	}
	start, end := e.block(block)
	var all [maxChannels]source
	sources := all[:p.last+1-p.first]
	for i := range sources {
		c := &e.channels[p.first+i]
		now := &c.codings[block]
		// The decoder uses the same calculation for the offset.
		reader := channel{offset: now.offset, codebook: now.codebook, bits: now.low}
		reader.updateOffset()
		sources[i] = source{values: c.residual[start:end], offset: reader.fullOffset, low: now.low}
		if now.codebook > 0 {
			sources[i].codes = residualCodeLists[now.codebook-1]
		}
	}
	hasLowBits := e.matrix.count > 0 && e.matrix.hasLowBits
	for i := range end - start {
		if hasLowBits {
			w.Bits(1, uint32(e.matrix.lowBits[start+i]))
		}
		for j := range sources {
			s := &sources[j]
			v := s.values[i] - s.offset
			if s.codes != nil {
				code := &s.codes[v>>s.low]
				w.Bits(code.Length, code.Bits)
			}
			w.Bits(s.low, uint32(v))
		}
	}
}

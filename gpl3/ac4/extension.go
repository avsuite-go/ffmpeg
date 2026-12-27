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
	"math/bits"

	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	bandCount          = 64 // The number of subbands of the filter bank.
	mostEnvelopes      = 7
	mostNoiseEnvelopes = 2
	mostEnvelopeBands  = 22
	mostExtensionSlots = 16
	noPointer          = -1 // The envelope does not have a sudden start of a sound.
	largestQuantized   = 255
)

// The classes of the borders of the envelopes. A variable border is not at the start or the end of the frame. A class can
// have both variable borders.
const (
	bordersFixed = iota
	endVariable
	startVariable
)

// fixedBorders contains the borders of 1, 2 or 4 envelopes for each number of time slots.
var fixedBorders = map[int][3][]int{
	6:  {{0, 6}, {0, 3, 6}, {0, 2, 3, 4, 6}},
	8:  {{0, 8}, {0, 4, 8}, {0, 2, 4, 6, 8}},
	12: {{0, 12}, {0, 6, 12}, {0, 3, 6, 9, 12}},
	15: {{0, 15}, {0, 8, 15}, {0, 4, 8, 12, 15}},
	16: {{0, 16}, {0, 8, 16}, {0, 4, 8, 12, 16}},
}

// extension contains the data from which the tool makes the high frequencies of a channel for one frame.
type extension struct {
	*extensionBands
	config       extensionConfig
	isReset      bool  // The bands are different from those before.
	borders      []int // The time slots at which the envelopes start, and the end of the last one.
	noiseBorders []int
	resolutions  [mostEnvelopes]uint8 // The index in extensionBands.envelopes for each envelope.
	pointer      int                  // The envelope in which a sound starts, or noPointer.
	levels       [mostEnvelopes][mostEnvelopeBands]float32
	noise        [mostNoiseEnvelopes][mostNoiseBands]float32
	filters      [mostNoiseBands]uint8    // The strength of the filter that removes tones.
	hasTone      [mostEnvelopeBands]bool  // There is a tone in the middle of the band.
	hasLines     [mostEnvelopeBands]bool  // The channel has usual sound in this band.
	hasSound     [mostExtensionSlots]bool // The channel has only usual sound in this time slot.

	// The numbers in the stream.
	quantized      [mostEnvelopes][mostEnvelopeBands]int
	quantizedNoise [mostNoiseEnvelopes][mostNoiseBands]int
	isTime         [mostEnvelopes]bool // The numbers are differences from the last envelope.
	isNoiseTime    [mostNoiseEnvelopes]bool
	hasLargeSteps  bool
}

// extensionReader reads the data for the high frequencies of one channel. It keeps the data that the next frame needs.
type extensionReader struct {
	offset int // Refer to [newExtensionBands].
	bands  *extensionBands
	config extensionConfig
	end    int // The end of the last envelope, relative to the end of its frame.
	last   *extension
}

// start prepares the data for a frame.
//
// Parameters:
//   - c: the parameters.
//   - is48: refer to [newExtensionBands].
func (x *extensionReader) start(c *extensionConfig, is48 bool) (*extension, error) {
	e := &extension{config: *c, pointer: noPointer, hasLargeSteps: c.hasLargeSteps}
	if x.bands == nil || x.config != *c {
		old := x.config
		e.isReset = x.bands == nil || old.start != c.start || old.stop != c.stop || old.isFine != c.isFine
		var err error
		if x.bands, err = newExtensionBands(c, x.offset, is48); err != nil {
			return nil, err
		}
		x.config = *c
	}
	e.extensionBands = x.bands
	return e, nil
}

// readExtension reads the data for one channel or for a pair of channels.
//
// Parameters:
//   - r: the reader.
//   - c: the parameters.
//   - channels: the readers of the channels.
//   - f: the frame.
func readExtension(r *reader, c *extensionConfig, channels []*extensionReader, f *frameInfo) (result []*extension, err error) {
	if f.isIndependent {
		offset := r.number(3)
		for _, x := range channels {
			if x.offset != offset {
				x.offset, x.bands = offset, nil
			}
			x.last, x.end = nil, 0
		}
	}
	for _, x := range channels {
		if x.last == nil && !f.isIndependent {
			return nil, audiodec.ErrPacket
		}
		e, err := x.start(c, f.is48)
		if err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	first := result[0]
	if err := first.readBorders(r, channels[0], f); err != nil {
		return nil, err
	}
	isBalance := false
	if len(result) == 2 {
		second := result[1]
		if isBalance = r.Flag(); isBalance {
			second.borders, second.noiseBorders, second.resolutions = first.borders, first.noiseBorders, first.resolutions
			second.pointer, second.hasLargeSteps = first.pointer, first.hasLargeSteps
			channels[1].end = channels[0].end
		} else if err := second.readBorders(r, channels[1], f); err != nil {
			return nil, err
		}
	}
	for _, e := range result {
		for i := range len(e.borders) - 1 {
			e.isTime[i] = r.Flag()
		}
		for i := range len(e.noiseBorders) - 1 {
			e.isNoiseTime[i] = r.Flag()
		}
	}
	readDetails(r, result, isBalance, f.slots/f.slotSize)
	kind := func(i int) int { // The second channel has the balance between the two channels.
		if i == 1 && isBalance {
			return 1
		}
		return 0
	}
	for i, e := range result {
		steps := 0
		if e.hasLargeSteps {
			steps = 1
		}
		if !e.readLevels(r, channels[i].last, &envelopeCodes[kind(i)][steps], 1+kind(i)) {
			return nil, audiodec.ErrPacket
		}
	}
	for i, e := range result {
		if !e.readNoise(r, channels[i].last, &noiseCodes[kind(i)], 1+kind(i)) {
			return nil, audiodec.ErrPacket
		}
	}
	for i, e := range result {
		channels[i].last = e
	}
	if isBalance {
		dequantizePair(first, result[1])
	} else {
		for _, e := range result {
			e.dequantize()
		}
	}
	return result, nil
}

// readBorders reads the positions of the envelopes.
//
// Parameters:
//   - r: the reader.
//   - x: the reader of the channel.
//   - f: the frame.
func (e *extension) readBorders(r *reader, x *extensionReader, f *frameInfo) error {
	slots := f.slots / f.slotSize
	size := 1
	if slots > 8 {
		size = 2
	}
	class := r.Ones(3)
	hasStart, hasEnd := class&startVariable != 0, class&endVariable != 0
	if class == bordersFixed {
		code := r.number(e.config.countBits)
		if code >= 3 {
			return audiodec.ErrPacket
		}
		e.borders = fixedBorders[slots][code]
		e.noiseBorders = fixedBorders[slots][min(code, 1)]
		if code == 0 {
			e.hasLargeSteps = false
		}
		resolution := uint8(0)
		if e.config.resolution == 0 {
			resolution = uint8(r.Bit())
		} else {
			resolution = e.resolution(0, 0, slots)
		}
		for i := range 1 << code {
			e.resolutions[i] = resolution
		}
		x.end = 0
		return nil
	}
	start, end := 0, slots
	var left, right []int
	if hasStart {
		if start = x.end; f.isIndependent {
			start = r.number(2)
		}
		left = readDistances(r, size)
	}
	if hasEnd {
		end = slots + r.number(2)
		right = readDistances(r, size)
	}
	count := len(left) + len(right) + 1
	e.borders = make([]int, count+1)
	e.borders[0], e.borders[count] = start, end
	for i, n := range left {
		e.borders[i+1] = e.borders[i] + n
	}
	for i, n := range right {
		e.borders[count-i-1] = e.borders[count-i] - n
	}
	for i := range count {
		if e.borders[i] >= e.borders[i+1] {
			return audiodec.ErrPacket
		}
	}
	x.end = end - slots
	e.pointer = r.number(bits.Len(uint(count+1))) - 1
	for i := range count {
		if e.config.resolution == 0 {
			e.resolutions[i] = uint8(r.Bit())
		} else {
			e.resolutions[i] = e.resolution(i, e.pointer, slots)
		}
	}
	e.noiseBorders = []int{start, end}
	if count > 1 {
		middle := count - 1
		switch {
		case e.pointer < 0 && !hasEnd:
			middle = 1
		case e.pointer >= 0 && hasEnd:
			middle = max(1, min(middle, e.pointer))
		}
		e.noiseBorders = []int{start, e.borders[middle], end}
	}
	return nil
}

// readDistances reads the distances between the borders of the envelopes.
//
// Parameters:
//   - r: the reader.
//   - size: the number of bits of each number.
func readDistances(r *reader, size int) []int {
	result := make([]int, r.number(size))
	for i := range result {
		result[i] = 2*r.number(size) + 2
	}
	return result
}

// resolution returns the resolution of an envelope if the stream does not contain it.
//
// Parameters:
//   - i: the index of the envelope.
//   - pointer: the index of the envelope in which a sound starts.
//   - slots: the number of time slots in a frame.
func (e *extension) resolution(i, pointer, slots int) uint8 {
	switch e.config.resolution {
	case 1:
		return 0
	case 2: // Long envelopes have a high resolution: the length is more than slots/6+3.25.
		if i < pointer && slots > 8 || 12*(e.borders[i+1]-e.borders[i]) > 2*slots+39 {
			return 1
		}
		return 0
	}
	return 1
}

// readDetails reads the parameters for the parts of the sound that the envelopes do not describe.
//
// Parameters:
//   - r: the reader.
//   - channels: the data of one or two channels.
//   - isBalance: the two channels have the same filters.
//   - slots: the number of time slots.
func readDetails(r *reader, channels []*extension, isBalance bool, slots int) {
	bands := len(channels[0].envelopes[1]) - 1
	for i, e := range channels {
		if i == 1 && isBalance {
			e.filters = channels[0].filters
			break
		}
		for n := range len(e.extensionBands.noise) - 1 {
			e.filters[n] = uint8(r.Bits(2))
		}
	}
	readFlags := func(flags []bool) {
		for n := range flags {
			flags[n] = r.Flag()
		}
	}
	for _, e := range channels {
		if r.Flag() {
			readFlags(e.hasTone[:bands])
		}
	}
	if r.Flag() {
		for _, e := range channels {
			if len(channels) == 1 || r.Flag() {
				readFlags(e.hasLines[:bands])
			}
		}
	}
	if !r.Flag() {
		return
	}
	if len(channels) == 1 {
		readFlags(channels[0].hasSound[:slots])
		return
	}
	if r.Flag() { // The two channels have the same flags.
		readFlags(channels[0].hasSound[:slots])
		channels[1].hasSound = channels[0].hasSound
		return
	}
	has := [2]bool{r.Flag(), r.Flag()}
	for i, e := range channels {
		if has[i] {
			readFlags(e.hasSound[:slots])
		}
	}
}

// readLevels reads the levels of the bands in the envelopes. The result is false if a level is not correct.
//
// Parameters:
//   - r: the reader.
//   - last: the last frame, or nil.
//   - codes: the codebooks for the types of the differences.
//   - step: the factor for the differences.
func (e *extension) readLevels(r *reader, last *extension, codes *[3]codebook, step int) bool {
	for i := range len(e.borders) - 1 {
		borders := e.envelopes[e.resolutions[i]]
		levels := e.quantized[i][:len(borders)-1]
		if !e.isTime[i] {
			if !readFrequency(r, levels, codes, step) {
				return false
			}
			continue
		}
		var before *[mostEnvelopeBands]int
		resolution := uint8(0)
		if i > 0 {
			before, resolution = &e.quantized[i-1], e.resolutions[i-1]
		} else if last == nil {
			return false
		} else {
			n := len(last.borders) - 2
			before, resolution = &last.quantized[n], last.resolutions[n]
		}
		others := e.envelopes[resolution]
		for band := range levels {
			// If the resolution is different, use the band that contains the start of this band.
			n := band
			if resolution != e.resolutions[i] {
				for n = 0; n+2 < len(others) && others[n+1] <= borders[band]; n++ {
				}
			}
			levels[band] = before[n] + step*r.difference(codes[timeChange])
			if max(levels[band], -levels[band]) > largestQuantized {
				return false
			}
		}
	}
	return true
}

// readFrequency reads numbers that are differences between adjacent bands. The result is false if a number is not correct.
//
// Parameters:
//   - r: the reader.
//   - values: the function writes the numbers here.
//   - codes, step: refer to [extension.readLevels].
func readFrequency(r *reader, values []int, codes *[3]codebook, step int) bool {
	value := step * int(r.VLC(codes[firstValue].VLC))
	for band := range values {
		if band > 0 {
			value += step * r.difference(codes[frequencyChange])
		}
		if values[band] = value; max(value, -value) > largestQuantized {
			return false
		}
	}
	return true
}

// readNoise reads the levels of the noise.
//
// Parameters:
//   - r, last, codes, step: refer to [extension.readLevels].
func (e *extension) readNoise(r *reader, last *extension, codes *[3]codebook, step int) bool {
	bands := len(e.extensionBands.noise) - 1
	for i := range len(e.noiseBorders) - 1 {
		levels := e.quantizedNoise[i][:bands]
		if !e.isNoiseTime[i] {
			if !readFrequency(r, levels, codes, step) {
				return false
			}
			continue
		}
		var before *[mostNoiseBands]int
		if i > 0 {
			before = &e.quantizedNoise[i-1]
		} else if last == nil {
			return false
		} else {
			before = &last.quantizedNoise[len(last.noiseBorders)-2]
		}
		for band := range levels {
			levels[band] = before[band] + step*r.difference(codes[timeChange])
			if max(levels[band], -levels[band]) > largestQuantized {
				return false
			}
		}
	}
	return true
}

const (
	noiseOffset   = 6  // The quantized level of the noise for the same energy as the signal.
	balanceOffset = 12 // The quantized balance for equal channels.
)

// step returns the number of quantized levels for a factor of two.
func (e *extension) step() float32 {
	if e.hasLargeSteps {
		return 1
	}
	return 2
}

// dequantize calculates the levels of a channel.
func (e *extension) dequantize() {
	step := e.step()
	for i := range len(e.borders) - 1 {
		levels := e.quantized[i][:len(e.envelopes[e.resolutions[i]])-1]
		for band, q := range levels {
			e.levels[i][band] = bandCount * libm.Exp232(float32(q)/step)
		}
		if !e.isTime[i] && len(levels) > 1 && levels[0] == 0 && levels[1] < 0 {
			e.levels[i][0] = e.levels[i][1]
		}
	}
	for i := range len(e.noiseBorders) - 1 {
		for band := range len(e.extensionBands.noise) - 1 {
			e.noise[i][band] = libm.Exp232(float32(noiseOffset - e.quantizedNoise[i][band]))
		}
	}
}

// dequantizePair calculates the levels of two channels from their sum and their balance.
//
// Parameters:
//   - sum, balance: the channels.
func dequantizePair(sum, balance *extension) {
	split := func(total, ratio float32) (first, second float32) {
		return total / (1 + libm.Exp232(balanceOffset-ratio)), total / (1 + libm.Exp232(ratio-balanceOffset))
	}
	step := sum.step()
	for i := range len(sum.borders) - 1 {
		for band := range len(sum.envelopes[sum.resolutions[i]]) - 1 {
			total := bandCount * libm.Exp232(float32(sum.quantized[i][band])/step+1)
			sum.levels[i][band], balance.levels[i][band] = split(total, float32(balance.quantized[i][band])/step)
		}
	}
	for i := range len(sum.noiseBorders) - 1 {
		for band := range len(sum.extensionBands.noise) - 1 {
			total := libm.Exp232(float32(noiseOffset + 1 - sum.quantizedNoise[i][band]))
			sum.noise[i][band], balance.noise[i][band] = split(total, float32(balance.quantizedNoise[i][band]))
		}
	}
}

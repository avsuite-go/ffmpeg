// Audio Processing Technology codec for Bluetooth (aptX)
// Copyright (c) 2017 Aurelien Jacobs <aurel@gnuage.org>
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

// Ported to Go from libavcodec/aptxenc.c in FFmpeg 9.1.

package aptx

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
)

func init() {
	for _, v := range []*variant{&standard, &highDefinition} {
		avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
			Descriptor: avcodec.Descriptor{
				Name: v.name, LongName: v.longName + " (Audio Processing Technology for Bluetooth)",
				ID: avcodec.ID(v.name), Type: avcodec.Audio,
			},
			SampleFormats: []avutil.SampleFormat{avutil.SampleS32Planar},
			SampleRates:   []int{8000, 16000, 24000, 32000, 44100, 48000},
			Layouts:       []avutil.ChannelLayout{avutil.Stereo},
			New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
				e := &encoder{Base: audioenc.NewBase(avcodec.ID(v.name), frames, options), coder: newCoder(v)}
				if size := e.Stream.FrameSize; size <= 0 || size%4 != 0 { // Each code has 4 samples.
					e.Stream.FrameSize = 1024
				}
				return e, nil
			},
		})
	}
}

// encoder is the encoder for aptX and aptX HD.
type encoder struct {
	audioenc.Base
	coder
	filters [channelCount]analysis
}

// PadSamples implements [avcodec.Padder].
func (e *encoder) PadSamples() int { return bandCount }

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append writes a packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - f: the frame. The number of samples is a multiple of [bandCount].
func (e *encoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	var planes [channelCount][]int32
	for i := range planes {
		planes[i] = avutil.View[int32](f.Data[i])
	}
	for position := 0; position < f.Samples; position += bandCount {
		var choices [channelCount][bandCount]choice
		var noise [channelCount][bandCount]int32
		var first [channelCount]int32 // The bits with which the parities start.
		parity := e.nextParity()
		for i := range e.channels {
			c := &e.channels[i]
			samples := e.filters[i].run((*[bandCount]int32)(planes[i][position:]))
			noise[i], first[i] = c.nextNoise()
			parity ^= first[i]
			for j := range samples {
				choices[i][j] = c.bands[j].quantize(samples[j], noise[i][j])
				parity ^= choices[i][j].code & 1
			}
		}
		if parity != 0 {
			changeParity(&choices)
		}
		for i := range e.channels {
			word := e.channels[i].encode(&choices[i], &noise[i], first[i], &e.bits)
			for shift := 8 * (e.wordSize - 1); shift >= 0; shift -= 8 {
				dst = append(dst, byte(word>>shift))
			}
		}
	}
	return dst, nil
}

// choice contains the best code for a sample.
type choice struct {
	code  int32
	other int32 // The second best code. Its lowest bit is different.
	error int32 // The size of the difference between the two codes for this sample. If it is small, the second code is also good.
}

// changeParity replaces one code by the second best one. It selects the sample for which this changes the sound least.
//
// Parameters:
//   - choices: the codes of all channels.
func changeParity(choices *[channelCount][bandCount]choice) {
	order := [bandCount]int{1, 2, 0, 3}
	best := &choices[channelCount-1][order[0]]
	for i := channelCount - 1; i >= 0; i-- {
		for _, j := range order {
			if c := &choices[i][j]; c.error < best.error {
				best = c
			}
		}
	}
	best.code = best.other
}

// encode returns the data for a block of a channel, and decodes the block to predict the next one.
//
// Parameters:
//   - choices: the code for each band.
//   - noise: the noise for each band.
//   - parity: the bit with which the parity starts.
//   - bits: the number of bits for each band.
func (c *channel) encode(choices *[bandCount]choice, noise *[bandCount]int32, parity int32, bits *[bandCount]uint) (word uint32) {
	position := uint(0)
	for i := range choices {
		code := choices[i].code
		c.codes[i] = code
		c.bands[i].decode(code, noise[i])
		parity ^= code & 1
		if i == bandCount-1 {
			code = code&^1 | parity // Refer to [channel.decode].
		}
		word |= uint32(code) & (1<<bits[i] - 1) << position
		position += bits[i]
	}
	return word
}

// quantize finds the best code for a sample.
//
// Parameters:
//   - sample: the sample.
//   - noise: the noise for the sample. It makes the error of the code independent of the sample.
func (b *band) quantize(sample, noise int32) choice {
	difference := clip24(int64(sample) - int64(b.prediction))
	size, sign := min(max(difference, -difference), 1<<23-1), difference>>31

	index := int32(0)
	for i := int32(len(b.levels) >> 1); i > 0; i >>= 1 {
		if int64(b.step)*int64(b.levels[index+i]) <= int64(size>>4)<<24 {
			index += i
		}
	}
	shape := int64(clip24(round(int64(noise)*int64(noise)>>32, 7))) - 1<<23
	shape = round(int64(int32(shape))*int64(b.shapes[index]), 23)
	low, high := b.levels[index], b.levels[index+1]
	middle, width := clip24(int64((high+low)/2)+shape), int64((high-low)*(sign|1))
	limit := clip24(round(int64(noise)*width+int64(middle)<<32, 32)) // The code is too large if the sample is below this level.
	rest := int64(size)<<20 - int64(limit)*int64(b.step)

	c := choice{code: index, other: index - 1}
	if rest < 0 {
		c.code, c.other = c.other, c.code
	}
	c.code, c.other = c.code^sign, c.other^sign
	error := int32(round(rest, 23))
	c.error = max(error, -error)
	return c
}

// splitter makes two bands from a signal. The bands have half of the sample rate. It is the opposite of [joiner].
type splitter [2]signal

// split returns one sample of each band.
//
// Parameters:
//   - first, second: two samples of the signal.
//   - filters: the coefficients.
func (s *splitter) split(first, second int32, filters *pair) (low, high int32) {
	const shift = 23
	a, b := s[0].add(second, &filters[0], shift), s[1].add(first, &filters[1], shift)
	return clip24(int64(a) + int64(b)), clip24(int64(a) - int64(b))
}

// analysis makes four bands from a signal. It is the opposite of [synthesis].
type analysis struct {
	outer splitter
	inner [2]splitter
}

// run returns one sample for each band.
//
// Parameters:
//   - in: the samples, with 24 bits in the high part.
func (a *analysis) run(in *[bandCount]int32) (bands [bandCount]int32) {
	low0, high0 := a.outer.split(in[0]>>8, in[1]>>8, &outer)
	low1, high1 := a.outer.split(in[2]>>8, in[3]>>8, &outer)
	bands[0], bands[1] = a.inner[0].split(low0, low1, &inner)
	bands[2], bands[3] = a.inner[1].split(high0, high1, &inner)
	return bands
}

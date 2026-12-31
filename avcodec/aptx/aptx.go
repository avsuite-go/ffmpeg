// Audio Processing Technology codec for Bluetooth (aptX)
//
// Copyright (C) 2017  Aurelien Jacobs <aurel@gnuage.org>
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

// Ported to Go from libavcodec/aptxdec.c, libavcodec/aptx.c and libavcodec/aptx.h in FFmpeg 9.1.

// Package aptx contains the decoders and the encoders for aptX and aptX HD, two codecs of Bluetooth headsets.
package aptx

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

const (
	channelCount = 2
	bandCount    = 4 // The number of frequency bands. It is also the number of samples in a block.
)

func init() {
	for _, v := range []*variant{&standard, &highDefinition} {
		audiodec.Register(audiodec.Codec{
			Name: v.name, LongName: v.longName + " (Audio Processing Technology for Bluetooth)",
			New: func(stream *avcodec.Parameters, _ *avutil.Options) (avcodec.Decoder, error) {
				return newDecoder(stream, v)
			},
		})
	}
}

// variant contains the differences between the two codecs.
type variant struct {
	name, longName string
	wordSize       int // The number of bytes for a block of a channel.
	bits           [bandCount]uint
	bands          [bandCount]quantizer
}

var standard = variant{
	name: "aptx", longName: "aptX", wordSize: 2, bits: [bandCount]uint{7, 4, 2, 3},
	bands: [bandCount]quantizer{
		{levelsLow[:], dithersLow[:], shapesLow[:], changesLow[:], 0x11FF, 24},
		{levelsMiddleLow[:], dithersMiddleLow[:], shapesMiddleLow[:], changesMiddleLow[:], 0x14FF, 12},
		{levelsMiddleHigh[:], dithersMiddleHigh[:], shapesMiddleHigh[:], changesMiddleHigh[:], 0x16FF, 6},
		{levelsHigh[:], dithersHigh[:], shapesHigh[:], changesHigh[:], 0x15FF, 12},
	},
}

var highDefinition = variant{
	name: "aptx_hd", longName: "aptX HD", wordSize: 3, bits: [bandCount]uint{9, 6, 4, 5},
	bands: [bandCount]quantizer{
		{levelsHDLow[:], dithersHDLow[:], shapesHDLow[:], changesHDLow[:], 0x11FF, 24},
		{levelsHDMiddleLow[:], dithersHDMiddleLow[:], shapesHDMiddleLow[:], changesHDMiddleLow[:], 0x14FF, 12},
		{levelsHDMiddleHigh[:], dithersHDMiddleHigh[:], shapesHDMiddleHigh[:], changesHDMiddleHigh[:], 0x16FF, 6},
		{levelsHDHigh[:], dithersHDHigh[:], shapesHDHigh[:], changesHDHigh[:], 0x15FF, 12},
	},
}

// decoder is the decoder for aptX and aptX HD.
type decoder struct {
	audiodec.Base
	coder
	filters [channelCount]synthesis
}

// coder is the part that the decoder and the encoder have in common.
type coder struct {
	*variant
	position int // The position in a group of 8 blocks. The parity bit of the last one is different.
	channels [channelCount]channel
}

// newCoder returns the initial state.
//
// Parameters:
//   - v: the variant of the codec.
func newCoder(v *variant) coder {
	c := coder{variant: v}
	for i := range c.channels {
		for j := range c.channels[i].bands {
			c.channels[i].bands[j] = newBand(&v.bands[j])
		}
	}
	return c
}

// nextParity returns the parity that the next block must have.
func (c *coder) nextParity() int32 {
	isLast := c.position == 7
	c.position = (c.position + 1) & 7
	if isLast {
		return 1
	}
	return 0
}

// channel contains the state of a channel.
type channel struct {
	history int32 // The last codes, which give the noise for the next block.
	codes   [bandCount]int32
	bands   [bandCount]band
}

// newDecoder creates a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - v: the variant of the codec.
func newDecoder(stream *avcodec.Parameters, v *variant) (avcodec.Decoder, error) {
	d := &decoder{Base: audiodec.NewBase(stream, avutil.SampleS32Planar), coder: newCoder(v)}
	if d.Channels() != channelCount {
		return nil, audiodec.ErrChannels
	}
	return d, nil
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	return d.Run(packet, emit, d.packet)
}

// packet decodes a packet. It returns the number of bytes in the full blocks.
//
// Parameters:
//   - data: the packet.
func (d *decoder) packet(data []byte) (used int, err error) {
	blocks := len(data) / (channelCount * d.wordSize)
	if blocks == 0 {
		return 0, audiodec.ErrPacket
	}
	out := audiodec.Planes[int32](d.NewFrame(blocks * bandCount))
	for i := range blocks {
		parity := int32(0)
		for j := range d.channels {
			c := &d.channels[j]
			word := uint32(0)
			for _, b := range data[:d.wordSize] {
				word = word<<8 | uint32(b)
			}
			data = data[d.wordSize:]
			parity ^= c.decode(word, &d.bits)
			d.filters[j].run((*[bandCount]int32)(out[j][i*bandCount:]), &c.bands)
		}
		if parity != d.nextParity() {
			return 0, audiodec.ErrPacket // The packet is not synchronous.
		}
	}
	return blocks * channelCount * d.wordSize, nil
}

// decode decodes a block of a channel to one sample for each band. It returns the bit that shows if the packet is synchronous.
//
// Parameters:
//   - word: the data. The codes start with the lowest bits.
//   - bits: the number of bits for each band.
func (c *channel) decode(word uint32, bits *[bandCount]uint) int32 {
	noise, parity := c.nextNoise()
	for i, n := range bits {
		c.codes[i] = int32(word<<(32-n)) >> (32 - n)
		word >>= n
		parity ^= c.codes[i] & 1
	}
	// The lowest bit of the last code is not a part of the code. The packet has the parity of the block in its place.
	last := &c.codes[bandCount-1]
	*last, parity = *last&^1|parity, *last&1
	for i := range c.bands {
		c.bands[i].decode(c.codes[i], noise[i])
	}
	return parity
}

// nextNoise returns the noise for each band of the next block, which depends on the last codes. The second result is the bit with
// which the parity of the block starts.
func (c *channel) nextNoise() (noise [bandCount]int32, parity int32) {
	recent := c.codes[0]&3 | c.codes[1]&2<<1 | c.codes[2]&1<<3
	c.history = recent<<8 + c.history<<4
	product := 5184443 * int64(c.history>>7)
	random := int32(product*4 + product>>22)
	for i := range noise {
		noise[i] = random << (23 - 5*i)
	}
	return noise, random >> 25 & 1
}

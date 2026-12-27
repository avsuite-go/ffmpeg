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

// Package ac4 contains a decoder for Dolby AC-4. Its licence is version 3 of the GPL. It is thus not in the other modules, and a
// program must not contain it together with the package sox/dolby, which has only version 2 of the GPL.
package ac4

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

func init() {
	audiodec.Register(audiodec.Codec{
		Name: "ac4", LongName: "AC-4", New: newDecoder, ChannelsFromData: true, Options: []string{"presentation"},
	})
}

// rateInfo contains the parameters for a frame rate.
type rateInfo struct {
	length    int // The number of samples of a channel in a codec frame.
	delay     int // The number of samples between the transforms and the filter bank.
	held      int // The number of frames between the parameters and the sound to which they belong.
	num, den  int // The factor for the sample rate.
	twoTimes  int // The index of the frame rate that is two times larger, or 0.
	fourTimes int
}

// rates contains the parameters for each frame rate.
var rates = [14]rateInfo{
	{1920, 288, 1, 24000, 25025, 5, 0}, {1920, 288, 1, 24, 25, 6, 0}, {2048, 352, 1, 16, 15, 7, 10},
	{1536, 96, 1, 24000, 25025, 8, 11}, {1536, 96, 1, 24, 25, 9, 12}, {960, 960, 2, 24000, 25025, 0, 0}, {960, 960, 2, 24, 25, 0, 0},
	{1024, 1056, 2, 16, 15, 10, 0}, {768, 672, 2, 24000, 25025, 11, 0}, {768, 672, 2, 24, 25, 12, 0}, {512, 1312, 4, 16, 15, 0, 0},
	{384, 864, 4, 24000, 25025, 0, 0}, {384, 864, 4, 24, 25, 0, 0}, {2048, 352, 1, 1, 1, 0, 0},
}

// codecRate returns the index of the rate of the codec frames. A frame of the stream can have several of them, or only a part of one.
//
// Parameters:
//   - rate: the index of the frame rate of the stream.
//   - factor: the number of codec frames in a frame.
//   - fraction: the number of frames for a codec frame.
func codecRate(rate, factor, fraction int) (int, error) {
	if rate >= len(rates) {
		return 0, audiodec.ErrPacket
	}
	switch {
	case factor == 2:
		rate = rates[rate].twoTimes
	case factor == 4:
		rate = rates[rate].fourTimes
	case fraction > 1:
		for i := range rates {
			if fraction == 2 && rates[i].twoTimes == rate || fraction == 4 && rates[i].fourTimes == rate {
				return i, nil
			}
		}
		rate = 0
	default:
		return rate, nil
	}
	if rate == 0 {
		return 0, audiodec.ErrPacket
	}
	return rate, nil
}

// decoder decodes the frames of a stream.
type decoder struct {
	audiodec.Base
	index     int // The index of the presentation.
	group     group
	rate      int  // The index of the rate of the codec frames.
	isReady   bool // There was an independent frame.
	parser    *parser
	synthesis *synthesis
	fragments []byte
	count     int // The number of fragments.
}

// newDecoder makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the option "presentation" is the index of the presentation.
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	index := options.Int("presentation", 0, 0, mostPresentations-1)
	return &decoder{Base: audiodec.NewBase(stream, avutil.SampleFloatPlanar), index: index}, nil
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	return d.Run(packet, emit, audiodec.Whole(d.decode))
}

// Flush implements the function that a program calls after it changes the position in the stream.
func (d *decoder) Flush() { d.reset() }

// reset removes all data of the frames before the present one.
func (d *decoder) reset() {
	d.isReady, d.parser, d.synthesis, d.fragments, d.count = false, nil, nil, d.fragments[:0], 0
}

// decode decodes a packet.
//
// Parameters:
//   - data: the packet.
func (d *decoder) decode(data []byte) error {
	data = skipSync(data)
	c, err := readContents(data)
	if err != nil {
		return err
	}
	p, g, err := c.find(d.index)
	if err != nil {
		return err
	}
	rate, err := codecRate(c.rate, p.factor, p.fraction)
	if err != nil {
		return err
	}
	if p.version == 2 && g.mode >= mode70 && g.mode <= mode71Top {
		g.mode = modeStereo // Such a stream contains sound for headphones.
	}
	if err := d.configure(c, g, rate); err != nil {
		return err
	}
	if p.fraction > 1 {
		return d.addFragment(data, c, p, g)
	}

	planes := audiodec.Planes[float32](d.NewFrame(p.factor * rates[rate].length))
	for i := range p.factor {
		part, err := c.substream(data, g.substream+i)
		if err == nil {
			err = d.sound(part, planes, i, c.sequence, g.independent[i])
		}
		if err != nil {
			d.Discard()
			d.reset()
			return err
		}
	}
	return nil
}

// skipSync removes the header that a frame has in a file without a container.
//
// Parameters:
//   - data: the packet.
func skipSync(data []byte) []byte {
	const (
		syncWord  = 0xAC40
		largeSize = 0xFFFF
	)
	if len(data) < 7 || binary.BigEndian.Uint16(data)&^1 != syncWord {
		return data
	}
	if binary.BigEndian.Uint16(data[2:]) == largeSize {
		return data[7:]
	}
	return data[4:]
}

// configure prepares the decoder for the format of a frame.
//
// Parameters:
//   - c: the contents of the frame.
//   - g: the group.
//   - rate: the index of the rate of the codec frames.
func (d *decoder) configure(c *contents, g *group, rate int) error {
	hasChange := d.group.mode != g.mode || d.group.backs != g.backs || d.group.centre != g.centre || d.group.tops != g.tops ||
		d.group.onSides != g.onSides || d.rate != rate
	if d.group, d.rate = *g, rate; hasChange {
		d.reset()
	}
	if d.parser == nil {
		var err error
		if d.synthesis, err = newSynthesis(g); err != nil {
			return err
		}
		d.parser = &parser{}
	}
	base := 48000
	if !c.is48 {
		base = 44100
	}
	r := rates[c.rate]
	d.Stream.SampleRate = (base*r.num + r.den/2) / r.den
	d.Stream.Layout = avutil.LayoutFromMask(layoutOf(g))
	d.parser.info = newFrameInfo(rates[rate].length)
	d.parser.info.is48 = c.is48
	return nil
}

// addFragment adds a part of a codec frame. After the last part, it decodes the frame.
//
// Parameters:
//   - data: the packet.
//   - c, p, g: its contents.
func (d *decoder) addFragment(data []byte, c *contents, p *presentation, g *group) error {
	part, err := c.substream(data, g.substream)
	if err != nil {
		return err
	}
	if c.sequence%p.fraction == 0 {
		d.fragments, d.count = d.fragments[:0], 0
	} else if d.count == 0 {
		return nil // The first part is not in the stream.
	}
	d.fragments = append(d.fragments, part...)
	if d.count++; d.count < p.fraction {
		return nil
	}
	d.count = 0
	planes := audiodec.Planes[float32](d.NewFrame(rates[d.rate].length))
	if err := d.sound(d.fragments, planes, 0, c.sequence/p.fraction, g.independent[0]); err != nil {
		d.Discard()
		d.reset()
		return err
	}
	return nil
}

// sound decodes a codec frame.
//
// Parameters:
//   - data: the substream.
//   - planes: the function writes the samples here.
//   - index: the index of the codec frame in the planes.
//   - sequence: the number of the frame.
//   - isIndependent: the decoder can decode the frame without the one before it.
func (d *decoder) sound(data []byte, planes [][]float32, index, sequence int, isIndependent bool) error {
	r := newReader(data)
	size := r.number(15)
	if r.Flag() {
		size += r.variable(7) << 15
	}
	r.Align()
	start := r.Position() / 8
	if size > len(data)-start {
		return audiodec.ErrPacket
	}
	if !isIndependent && !d.isReady {
		return nil
	}
	r = newReader(data[start : start+size])
	d.parser.info.isIndependent, d.parser.info.sequence = isIndependent, sequence
	f, err := d.parser.parse(r, &d.group)
	if err != nil {
		return err
	}
	d.isReady = true
	length := rates[d.rate].length
	parts := make([][]float32, len(planes))
	for i, plane := range planes {
		parts[i] = plane[index*length:][:length]
	}
	d.synthesis.run(parts, d.parser, f, &rates[d.rate])
	return nil
}

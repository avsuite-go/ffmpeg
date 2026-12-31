// Cirrus Logic AccuPak (CLJR) encoder
// Copyright (c) 2003 Alex Beregszaszi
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

// Ported to Go from libavcodec/cljrenc.c in FFmpeg 9.1.

package capturecard

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	support := picture.Formats(avutil.PixelFormatYUV411P)
	support.Ranges = []avutil.ColorRange{avutil.RangeLimited}
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "cljr", LongName: "Cirrus Logic AccuPak", Options: []string{"dither_type", "strict"},
	}, support, openAccuPakCoder)
}

// These are the values of the option "dither_type". They tell how the encoder selects the numbers that it adds before it rounds.
const (
	ditherNone = iota
	ditherRandom
	ditherOrdered
)

// orderedDither has the numbers for two rows and two groups. The position of each number in the bits is as in [accuPakCoder.next].
var orderedDither = [2][2]uint32{{0x10400000, 0x104F0000}, {0xCB2A0000, 0xCB250000}}

// accuPakCoder makes AccuPak packets. A group of 4 pixels has 32 bits.
type accuPakCoder struct {
	dither int
	number uint32 // The number of the next frame.
}

// openAccuPakCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openAccuPakCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	c := &accuPakCoder{dither: options.Int("dither_type", ditherRandom, ditherNone, ditherOrdered)}
	e.New = func() picture.Coder { return c }
	if frames.Width%4 != 0 && options.Compliance() > avutil.ComplianceUnofficial {
		return e, picture.Unsupported("width that is not a multiple of 4. Some decoders cannot read it. To use it, give the option -strict unofficial")
	}
	return e, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *accuPakCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	random := c.number
	c.number++
	for y := range f.Height {
		luma, u, v := picture.Row(f, 0, y)[:f.Width], picture.Row(f, 1, y), picture.Row(f, 2, y)
		for i := range (f.Width + 3) / 4 {
			random = c.next(random, i, y)
			var group [4]uint8
			copy(group[:], luma[4*i:])
			word := uint32(0)
			for j := 3; j >= 0; j-- {
				word = word<<5 | 249*(uint32(group[j])+random>>(20+3*j)&7)>>11
			}
			word = word<<6 | 253*(uint32(u[i])+random>>18&3)>>10
			word = word<<6 | 253*(uint32(v[i])+random>>16&3)>>10
			out.Data = binary.BigEndian.AppendUint32(out.Data, word)
		}
	}
	return nil
}

// next returns the numbers to add to a group. There are three bits for each luma sample, with the last sample in the highest bits,
// and then two bits for each chroma sample. The lowest 16 bits have no effect on the group.
//
// Parameters:
//   - last: the numbers for the group before.
//   - x, y: the position of the group.
func (c *accuPakCoder) next(last uint32, x, y int) uint32 {
	switch c.dither {
	case ditherNone:
		return 0x492A0000
	case ditherOrdered:
		return orderedDither[y&1][x&1]
	}
	return last*1664525 + 1013904223
}

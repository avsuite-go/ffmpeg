// PDV video encoder
// Copyright (c) 2026 Priyanshu Thapliyal <priyanshuthapliyal2005@gmail.com>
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

// Ported to Go from libavcodec/pdvenc.c in FFmpeg 9.1.

package animation

import (
	"crypto/subtle"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "pdv", LongName: "PDV (PlayDate Video)", Experimental: true, Options: []string{"compression_level", "g", "strict"},
	}, picture.Formats(avutil.PixelFormatMONOBLACK), openPlaydateCoder)
}

// playdateCoder makes the packets for the game console Playdate. A packet has the pixels, or the pixels that change.
type playdateCoder struct {
	packer            *deflate.Packer
	keyDistance       int
	sinceKey          int // The number of packets since the last independent packet.
	previous, current []byte
}

// openPlaydateCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openPlaydateCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	e.Parameters.BitsPerCodedSample = 1
	_, level := deflate.ReadLevel(options)
	c := &playdateCoder{keyDistance: options.Int("g", 12, math.MinInt32, math.MaxInt32)}
	c.packer = deflate.NewPacker(level, deflate.Bound((frames.Width+7)/8*frames.Height))
	e.New = func() picture.Coder { return c }
	return e, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *playdateCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	size := (f.Width + 7) / 8
	c.current = picture.AppendRows(c.current[:0], f, size, size, false)
	data := c.current
	c.sinceKey++
	if out.Dependent = c.previous != nil && c.sinceKey < c.keyDistance; out.Dependent {
		subtle.XORBytes(c.previous, c.previous, c.current)
		data = c.previous
	} else {
		c.sinceKey = 0
	}
	out.Data = c.packer.Append(out.Data, data)
	c.previous, c.current = c.current, c.previous
	return nil
}

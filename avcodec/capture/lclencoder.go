// LCL (LossLess Codec Library) encoder
// Copyright (c) 2002-2004 Roberto Togni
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

// Ported to Go from libavcodec/lclenc.c in FFmpeg 9.1.

package capture

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "zlib", LongName: "LCL (LossLess Codec Library) ZLIB", Options: []string{"compression_level", "threads"},
	}, picture.Formats(avutil.PixelFormatBGR24), openLCLCoder)
}

// lclCoder makes the packets of the codec "zlib". A packet has all rows, with the lowest one first.
type lclCoder struct{ packer *deflate.Packer }

// openLCLCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openLCLCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: picture.ReadThreads(options)}
	stored, level := deflate.ReadLevel(options)
	const isRGB, isZlib = 2, 3
	e.Parameters.BitsPerCodedSample = 24
	e.Parameters.Extradata = []byte{4, 0, 0, 0, isRGB, byte(stored), 0, isZlib}
	room := deflate.Bound(frames.Width * frames.Height * 3)
	e.New = func() picture.Coder { return lclCoder{deflate.NewPacker(level, room)} }
	return e, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c lclCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	c.packer.Out = out.Data
	for y := range f.Height {
		c.packer.Write(picture.Row(f, 0, f.Height-1-y)[:3*f.Width])
	}
	c.packer.Finish()
	out.Data = c.packer.Out
	return nil
}

// Playdate video decoder
// Copyright (c) 2023 Paul B Mahol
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

// Ported to Go from libavcodec/pdvdec.c in FFmpeg 9.1.

package animation

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/inflate"
)

// playdate decodes the video of the game console Playdate. A pixel has one bit.
type playdate struct {
	picture.Base
	stream inflate.Decoder
	last   []byte // The rows of the last picture.
}

func init() {
	picture.Register(avcodec.Descriptor{Name: "pdv", LongName: "PDV (PlayDate Video)"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &playdate{Base: picture.NewBase(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatMONOBLACK
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *playdate) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const bestRatio = 1032 // The largest ratio that Deflate can give.
	data, size, height := packet.Data, (d.Stream.Width+7)/8, d.Stream.Height
	if len(data)*bestRatio < size*height {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	d.stream.Reset(inflate.Zlib)
	for y := range height {
		row := picture.Row(f, 0, y)[:size]
		_, n, err := d.stream.Continue(row, data)
		if err != nil {
			f.Release()
			return nil, picture.Invalid("compressed data")
		}
		if data = data[n:]; !packet.Key && len(d.last) != 0 {
			for x, v := range d.last[y*size:][:size] {
				row[x] ^= v
			}
		}
	}
	d.last = d.last[:0]
	for y := range height {
		d.last = append(d.last, picture.Row(f, 0, y)[:size]...)
	}
	if f.Key, f.Picture = packet.Key, avutil.PictureP; packet.Key {
		f.Picture = avutil.PictureI
	}
	return f, nil
}

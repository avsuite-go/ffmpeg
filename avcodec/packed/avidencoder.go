// Encoder for Avid Meridien video
// Copyright (c) 2012 Carl Eugen Hoyos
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

// Ported to Go from libavcodec/avuienc.c in FFmpeg 9.1.

package packed

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "avui", LongName: "Avid Meridien Uncompressed", Options: []string{"strict"}, Experimental: true},
		avcodec.VideoSupport{PixelFormats: []avutil.PixelFormat{avutil.PixelFormatUYVY422}, Ranges: []avutil.ColorRange{avutil.RangeLimited}}, openAVUI)
}

// openAVUI makes a writer for Avid Meridien pictures. Refer to [picture.OpenWriter].
func openAVUI(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
	const ntsc, pal = 486, 576 // The number of rows in a picture for American and for European television.
	if stream.Width != 720 || stream.Height != ntsc && stream.Height != pal {
		return nil, picture.Unsupported("size of the picture, which must be 720x486 or 720x576")
	}
	w := avuiWriter{fields: 1, skip: 16}
	if stream.Height == ntsc {
		w.skip = 10
	}
	if stream.FieldOrder > avcodec.FieldProgressive {
		w.fields = 2
		w.isBottomFirst = stream.Height == ntsc
	}
	stream.Extradata = avuiAtoms(stream.Width, stream.Height, w.fields)
	return w.write, nil
}

// avuiAtoms returns the extradata. It has the form of the atoms in a QuickTime file.
//
// Parameters:
//   - width, height: the size of the picture.
//   - fields: 1 for complete pictures, or 2 for interlaced pictures.
func avuiAtoms(width, height, fields int) []byte {
	const size = 144
	data := append(make([]byte, 0, size), "\x00\x00\x00\x18APRGAPRG0001"...)
	data = binary.BigEndian.AppendUint32(data, uint32(fields))
	data = append(data, "\x00\x00\x00\x00\x00\x00\x00\x78ARESARES0001\x00\x00\x00\x98"...)
	data = binary.BigEndian.AppendUint32(data, uint32(width))
	data = binary.BigEndian.AppendUint32(data, uint32(height))
	data = append(data, "\x00\x00\x00\x01\x00\x00\x00\x20\x00\x00\x00\x02"...)
	return data[:size]
}

// avuiWriter writes Avid Meridien pictures.
type avuiWriter struct {
	fields        int
	isBottomFirst bool
	skip          int // The number of empty rows before the picture. Each field has its part of them.
}

// write writes a packet. Refer to [picture.Writer].
func (w avuiWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	const separator = 4 // The number of bytes after each field.
	size := 2 * f.Width
	for field := range w.fields {
		out = append(out, make([]byte, size*w.skip/w.fields+separator*field)...)
		if w.isBottomFirst {
			field = 1 - field
		}
		for y := field; y < f.Height; y += w.fields {
			out = append(out, picture.Row(f, 0, y)[:size]...)
		}
	}
	if w.fields > 1 {
		out = append(out, make([]byte, separator)...)
	}
	return out, nil
}

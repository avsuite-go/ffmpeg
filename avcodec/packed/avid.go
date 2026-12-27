// Raw video with fields: the Avid formats and FRWU
// Copyright (c) 2012 Carl Eugen Hoyos
// Copyright (c) 2012 Michael Niedermayer
// Copyright (c) 2009 Reimar Döffinger <Reimar.Doeffinger@gmx.de>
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

// Ported to Go from libavcodec/avuidec.c and libavcodec/avrndec.c and libavcodec/frwu.c in FFmpeg 9.1.

package packed

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "avrn", LongName: "Avid AVI Codec"}, openAVRn)
	picture.Register(avcodec.Descriptor{Name: "frwu", LongName: "Forward Uncompressed", Options: []string{"change_field_order"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			if stream.Width%2 != 0 {
				return nil, picture.Invalid("odd number of columns")
			}
			d := &frwuReader{Base: picture.NewBase(stream), swap: options.Bool("change_field_order", false)}
			d.Stream.PixelFormat = avutil.PixelFormatUYVY422
			return d, options.Err()
		})
}

// isAVUIInterlaced reads the extradata, which has the form of the atoms in a QuickTime file.
//
// Parameters:
//   - data: the extradata.
func isAVUIInterlaced(data []byte) bool {
	for len(data) >= 24 {
		if string(data[4:16]) == "APRGAPRG0001" {
			return data[19] != 1
		}
		size := int(binary.BigEndian.Uint32(data))
		if size == 0 || size > len(data) {
			break
		}
		data = data[size:]
	}
	return true
}

// readAVUI reads an Avid Meridien picture. It can have a second image with the transparency. Refer to [picture.Function].
func readAVUI(b *picture.Base, data []byte) (*avutil.Frame, error) {
	const ntsc = 486 // The number of rows in a picture for American television. It starts with the bottom field.
	width, height, fields := b.Stream.Width, b.Stream.Height, 1
	if isAVUIInterlaced(b.Stream.Extradata) {
		fields = 2
	}
	skip := 16 // The number of rows before the picture.
	if height == ntsc {
		skip = 10
	}
	size := 2 * width * (height + skip)
	if fields == 2 {
		size += 4
	}
	f, err := newFrame(b, data, size)
	if err != nil {
		return nil, err
	}
	hasAlpha := b.Stream.BitsPerCodedSample == 32 && len(data) >= size*2+4
	at := 0
	for field := range fields {
		at += 2 * width * skip / fields
		first := field
		if fields == 2 && height == ntsc {
			first = 1 - field
		}
		for i := range height / fields {
			y := first + i*fields
			luma, alpha := picture.Row(f, 0, y), picture.Row(f, 3, y)
			u, v := picture.Row(f, 1, y), picture.Row(f, 2, y)
			for x := range width / 2 {
				group := data[at+4*x : at+4*x+4]
				u[x], luma[2*x], v[x], luma[2*x+1] = group[0], group[1], group[2], group[3]
				alpha[2*x], alpha[2*x+1] = 0xFF, 0xFF
				if hasAlpha {
					group = data[size+5+at+4*x:]
					alpha[2*x], alpha[2*x+1] = 0xFF-group[0], 0xFF-group[2]
				}
			}
			at += width / 2 * 4
		}
		at += 4
	}
	return f, nil
}

// avrnReader decodes AVRn. The packet can have more rows than the picture.
type avrnReader struct {
	picture.Base
	isInterlaced  bool
	isBottomFirst bool
}

// openAVRn makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
func openAVRn(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
	if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
		return nil, err
	}
	d := &avrnReader{Base: picture.NewBase(stream)}
	d.Stream.PixelFormat = avutil.PixelFormatUYVY422
	if data := stream.Extradata; len(data) >= 9 && int(data[4])+28 < len(data) {
		data = data[int(data[4])+4:]
		d.isInterlaced = string(data[:4]) == "1:1("
		d.isBottomFirst = data[24] == 1
	}
	return d, nil
}

// ReadPicture implements [picture.Reader].
func (d *avrnReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	data, size, height := packet.Data, 2*d.Stream.Width, d.Stream.Height
	f, err := newFrame(&d.Base, data, size*height)
	if err != nil {
		return nil, err
	}
	rows := len(data) / size
	if !d.isInterlaced {
		for y := range height {
			copy(picture.Row(f, 0, y)[:size], data[(rows-height+y)*size:])
		}
		return f, nil
	}
	first := 0 // The row in the frame for the first field in the packet.
	if d.isBottomFirst {
		first = 1
	}
	start := (rows - height) * size / 2
	for i := range height / 2 {
		at := start + i*size
		copy(picture.Row(f, 0, 2*i+first)[:size], data[at:])
		copy(picture.Row(f, 0, 2*i+1-first)[:size], data[min(at+size/2*rows+4, len(data)):])
	}
	return f, nil
}

// frwuReader decodes FRWU. A packet has two fields, and each field has a header.
type frwuReader struct {
	picture.Base
	swap bool // Exchange the two fields.
}

// ReadPicture implements [picture.Reader].
func (d *frwuReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r, size, height := bitio.NewBytes(packet.Data), 2*d.Stream.Width, d.Stream.Height
	if r.Left() < size*height+4+2*8 || string(r.Next(4)) != "FRW1" {
		return nil, picture.Invalid("header")
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	for field := range 2 {
		rows := (height + 1 - field) / 2
		isComplete := r.Left() >= 8
		r.Skip(4)
		left := int(int32(r.Little32()))
		if !isComplete || left < rows*size || r.Left() < left {
			f.Release()
			return nil, picture.Invalid("size of a field")
		}
		for i := range rows {
			y := 2*i + field
			if d.swap {
				// The first field moves down by one row, and the second field moves up. The first row then gets the last row.
				if y = 2*i + 1; field == 1 {
					y = (2*i + 2) % (2 * rows)
				}
			}
			if row := r.Next(size); y < height {
				copy(picture.Row(f, 0, y), row)
			}
		}
		r.Skip(left - rows*size)
	}
	return f, nil
}

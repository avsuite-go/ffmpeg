// Deluxe Paint Animation decoder
// Copyright (c) 2009 Peter Ross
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

// Ported to Go from libavcodec/anm.c in FFmpeg 9.1.

package animation

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// anm decodes the animations of Deluxe Paint. A packet has commands that copy, repeat or keep pixels.
type anm struct {
	picture.Kept
	palette [256]uint32
}

func init() {
	picture.Register(avcodec.Descriptor{Name: "anm", LongName: "Deluxe Paint Animation"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			const cycles, colors = 16 * 8, 4 * 256 // The sizes of the two parts of the header.
			if len(stream.Extradata) < cycles+colors {
				return nil, picture.Invalid("size of the header")
			}
			d := &anm{Kept: picture.NewKept(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatPAL8
			r := bitio.NewBytes(stream.Extradata[cycles:])
			for i := range d.palette {
				d.palette[i] = r.Little32() | picture.Opaque
			}
			return d, nil
		})
}

// anmPainter writes pixels from the left to the right and from the top to the bottom.
type anmPainter struct {
	*avutil.Frame
	x, y int
}

// next gives the parts of the next pixels in each row to a function. It returns false at the end of the picture, or if the function
// returns false.
//
// Parameters:
//   - count: the number of pixels.
//   - write: writes the pixels of one row.
func (p *anmPainter) next(count int, write func(dst []byte) bool) bool {
	for count > 0 {
		dst := picture.Row(p.Frame, 0, p.y)[p.x:p.Width]
		if len(dst) > count {
			dst = dst[:count]
		}
		if !write(dst) {
			return false
		}
		count -= len(dst)
		if p.x += len(dst); p.x == p.Width {
			p.x, p.y = 0, p.y+1
		}
		if p.y >= p.Height {
			return false
		}
	}
	return true
}

// ReadPicture implements [picture.Reader].
func (d *anm) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const header = 4
	r := bitio.NewBytes(packet.Data)
	if r.Left() < 7 {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	if r.Byte() != 0x42 || r.Byte() != 0 {
		return nil, picture.Unsupported("type of record")
	}
	r.Seek(header)
	keep := func([]byte) bool { return true }
	copyPixels := func(dst []byte) bool { return r.Left() >= len(dst) && r.Read(dst) == len(dst) }
	fill := func(color byte) func(dst []byte) bool {
		return func(dst []byte) bool {
			for i := range dst {
				dst[i] = color
			}
			return true
		}
	}
	p := anmPainter{Frame: f}
	for isActive := true; isActive && r.Left() > 0; {
		code := r.Byte()
		count := int(code & 0x7F)
		switch {
		case count > 0 && code&0x80 == 0:
			isActive = p.next(count, copyPixels)
		case count > 0:
			isActive = p.next(count, keep)
		case code == 0:
			count = int(r.Byte())
			isActive = p.next(count, fill(r.Byte()))
		default:
			// A long command has a type in its two high bits.
			long := r.Little16()
			count, kind := int(long&0x3FFF), long>>14
			switch {
			case long == 0:
				isActive = false
			case count == 0 && kind == 2:
				return nil, picture.Unsupported("command")
			case count == 0:
			case kind < 2:
				isActive = p.next(count+int(kind)<<14, keep)
			case kind == 2:
				isActive = p.next(count, copyPixels)
			default:
				isActive = p.next(count, fill(r.Byte()))
			}
		}
	}
	copy(picture.Palette(f), d.palette[:])
	return d.Show()
}

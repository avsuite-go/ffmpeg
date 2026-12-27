// Brute Force & Ignorance decoder
// Copyright (c) 2008 Sisir Koppaka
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

// Ported to Go from libavcodec/bfi.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// bfi decodes the videos of the game "Flash Traffic". The commands copy, repeat or keep pixels.
type bfi struct {
	screen
	isStarted bool
}

func init() {
	register("bfi", "bfi", "Brute Force & Ignorance", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		return &bfi{screen: newScreen(stream)}, nil
	})
}

// readPalette reads the colors in the header of the stream.
func (d *bfi) readPalette() error {
	data := d.Stream.Extradata
	if len(data) > 3*len(d.palette) {
		return picture.Invalid("size of the palette")
	}
	for i := range len(data) / 3 {
		color := uint32(picture.Opaque)
		for j, v := range data[3*i:][:3] {
			color += (uint32(v)<<2 | uint32(v)>>4) << (16 - 8*j)
		}
		d.palette[i] = color
	}
	return nil
}

// ReadPicture implements [picture.Reader].
func (d *bfi) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		plain   = 0 // New pixels.
		earlier = 1 // Pixels from an earlier position in the picture.
		keep    = 2 // Pixels that do not change.
		pairs   = 3 // Two colors that repeat.
	)
	isFirst := !d.isStarted
	if isFirst {
		if err := d.readPalette(); err != nil {
			return nil, err
		}
	}
	r := bitio.NewBytes(packet.Data)
	r.Skip(4) // The size after the decompression.
loop:
	for at := 0; at != len(d.pixels); {
		command := r.Byte()
		kind, count, offset := command>>6, int(command&0x3F), 0
		if r.Left() == 0 {
			return nil, picture.Invalid("size of the packet")
		}
		switch {
		case count != 0 && kind == earlier:
			offset = int(r.Byte())
		case count == 0 && kind == earlier:
			count = int(r.Byte())
			offset = int(r.Little16())
		case count == 0:
			count = int(r.Little16())
		}
		size := count << [4]uint{0, 2, 0, 1}[kind]
		if count == 0 && kind == keep && command&0x3F == 0 || at+size > len(d.pixels) {
			break loop
		}
		switch kind {
		case plain:
			if size >= r.Left() {
				return nil, picture.Invalid("size of the packet")
			}
			r.Read(d.pixels[at : at+size])
		case earlier:
			if offset > at {
				continue
			}
			repeat(d.pixels, at, offset, size)
		case pairs:
			first, second := r.Byte(), r.Byte()
			for i := at; i < at+size; i += 2 {
				d.pixels[i], d.pixels[i+1] = first, second
			}
		}
		at += size
	}
	d.isStarted = true
	return d.showAs(isFirst)
}

// Bethesda VID decoder
// Copyright (C) 2007 Nicholas Tung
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

// Ported to Go from libavcodec/bethsoftvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// bethesda decodes the videos of games from Bethesda Softworks.
type bethesda struct{ screen }

func init() {
	register("bethsoftvid", "bethsoftvid", "Bethesda VID video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		return &bethesda{newScreen(stream)}, nil
	})
}

// readPalette reads a palette with 6 bits for each component.
//
// Parameters:
//   - r: the data.
func (d *bethesda) readPalette(r *bitio.Bytes) error {
	if r.Left() < 3*len(d.palette) {
		return picture.Invalid("size of the palette")
	}
	for i := range d.palette {
		d.palette[i] = sixBits(r.Big24())
	}
	return nil
}

// ReadPicture implements [picture.Reader].
func (d *bethesda) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		changes  = 1 // The pixels that change.
		colors   = 2 // A palette.
		complete = 3 // All pixels.
		lower    = 4 // The pixels that change, from a row that is not the first one.
	)
	r := bitio.NewBytes(packet.Data)
	kind := r.Byte()
	if kind < changes || kind > lower {
		return nil, picture.Invalid("type of block")
	}
	if packet.SideData.Has(avcodec.SidePalette) {
		side := bitio.NewBytes(packet.SideData.Get(avcodec.SidePalette))
		if err := d.readPalette(&side); err != nil {
			return nil, err
		}
	}
	at, width := 0, d.Stream.Width
	switch kind {
	case colors:
		return nil, d.readPalette(&r)
	case lower:
		y := int(r.Little16())
		if y >= d.Stream.Height {
			return nil, picture.Invalid("number of the first row")
		}
		at = y * width
	}
	left := width // The number of pixels up to the end of the row.
	for code := r.Byte(); code != 0; code = r.Byte() {
		// A run of equal pixels has its color once for all rows, but only the last row removes it from the data.
		count, isRun := int(code&0x7F), code >= 0x80
		for count > left {
			if dst := d.pixels[at : at+left]; !isRun {
				r.Read(dst)
			} else if kind == complete {
				fill(dst, r.PeekByte())
			}
			count -= left
			if at += left; at == len(d.pixels) {
				return d.show()
			}
			left = width
		}
		if dst := d.pixels[at : at+count]; !isRun {
			r.Read(dst)
		} else if kind == complete {
			fill(dst, r.Byte())
		}
		left -= count
		at += count
	}
	return d.show()
}

// Delphine Software CIN decoder
// Copyright (c) 2006 Gregory Montoir (cyx@users.sourceforge.net)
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

// Ported to Go from libavcodec/dsicinvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// delphine decodes the videos of games from Delphine Software. A packet has a complete picture or the differences from the last
// picture. The first row is at the bottom.
type delphine struct {
	screen
	last  []byte // The pixels of the last picture.
	codes []byte // The data between the two steps of the decompression.
}

func init() {
	register("dsicinvideo", "dsicinvideo", "Delphine Software International CIN video", 0, 0,
		func(stream *avcodec.Parameters) (picture.Reader, error) {
			d := &delphine{screen: newScreen(stream)}
			d.last, d.codes = make([]byte, len(d.pixels)), make([]byte, len(d.pixels))
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *delphine) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const headerSize = 4
	r := bitio.NewBytes(packet.Data)
	isIndexed, count, kind := r.Byte() != 0, int(r.Little16()), r.Byte()
	colorSize := 3
	if isIndexed {
		colorSize = 4
	}
	if len(packet.Data) < headerSize || r.Left() < count*colorSize || !isIndexed && count > len(d.palette) {
		return nil, picture.Invalid("size of the palette")
	}
	for i := range count {
		if isIndexed {
			i = int(r.Byte())
		}
		d.palette[i] = r.Little24() | picture.Opaque
	}
	if !d.readPixels(kind, r.Rest()) {
		return nil, picture.Invalid("data of the picture")
	}
	f, err := d.show()
	if err != nil {
		return nil, err
	}
	for y := range f.Height {
		copy(picture.Row(f, 0, f.Height-1-y)[:f.Width], d.row(y))
	}
	d.pixels, d.last = d.last, d.pixels
	return f, nil
}

// readPixels decompresses the pixels. It returns false if the data is not correct.
//
// Parameters:
//   - kind: the type of compression. The function does nothing for an unknown type.
//   - data: the compressed data.
func (d *delphine) readPixels(kind byte, data []byte) bool {
	const (
		runs            = 9
		runsChange      = 34 // The word "Change" shows that the result is the difference from the last picture.
		codedRuns       = 35
		codedRunsChange = 36
		coded           = 37
		copies          = 38
		copiesChange    = 39
	)
	isCorrect := true
	switch kind {
	case runs, runsChange:
		isCorrect = readCINRuns(d.pixels, data)
	case codedRuns, codedRunsChange:
		isCorrect = readCINRuns(d.pixels, d.codes[:readCINCodes(d.codes, data)])
	case coded:
		// The usual limit of FFmpeg for damaged pictures is 95 percent.
		size := len(d.pixels)
		return readCINCodes(d.pixels, data) >= size-95*size/100
	case copies, copiesChange:
		isCorrect = readCINCopies(d.pixels, data)
	}
	if isCorrect && (kind == runsChange || kind == codedRunsChange || kind == copiesChange) {
		for i, v := range d.last {
			d.pixels[i] += v
		}
	}
	return isCorrect
}

// readCINCodes decompresses bytes that have a code of 4 bits for each of the 15 usual values. It returns the number of bytes.
//
// Parameters:
//   - dst: the bytes.
//   - src: the usual values and the codes. After the code 15 there are 8 bits with the value.
func readCINCodes(dst, src []byte) int {
	const other = 15
	r := bitio.NewBytes(src)
	var values [other]byte
	r.Read(values[:])
	for at := 0; ; {
		if r.Left() == 0 {
			return at
		}
		code := r.Byte()
		if code>>4 == other {
			next := r.Byte()
			dst[at] = code<<4 | next>>4
			code = next
		} else {
			dst[at] = values[code>>4]
		}
		if at++; at == len(dst) {
			return at
		}
		if code &= 15; code == other {
			dst[at] = r.Byte()
		} else {
			dst[at] = values[code]
		}
		if at++; at == len(dst) {
			return at
		}
	}
}

// isCINComplete tells if a picture has a sufficient number of pixels.
//
// Parameters:
//   - size: the size of the picture.
//   - at: the number of the pixels that the data has.
func isCINComplete(size, at int) bool { return size-at <= size-size/10 }

// readCINCopies decompresses pixels, or copies of earlier pixels. It returns false if the data is not correct.
//
// Parameters:
//   - dst: the pixels.
//   - src: the data.
func readCINCopies(dst, src []byte) bool {
	r, at := bitio.NewBytes(src), 0
	for r.Left() > 0 && at < len(dst) {
		flags := r.Byte()
		for i := 0; i < 8 && r.Left() > 0 && at < len(dst); i++ {
			if flags>>i&1 != 0 {
				dst[at] = r.Byte()
				at++
				continue
			}
			var command [2]byte
			r.Read(command[:])
			v := int(binary.LittleEndian.Uint16(command[:]))
			offset, count := v>>4+1, v&15+2
			if at < offset {
				return false
			}
			count = min(count, len(dst)-at)
			repeat(dst, at, offset, count)
			at += count
		}
	}
	return isCINComplete(len(dst), at)
}

// readCINRuns decompresses pixels, or runs of equal pixels. It returns false if the data is not correct.
//
// Parameters:
//   - dst: the pixels.
//   - src: the data.
func readCINRuns(dst, src []byte) bool {
	r, at := bitio.NewBytes(src), 0
	for r.Left() > 1 && at < len(dst) {
		code := int(r.Byte())
		if code >= 0x80 {
			count := code - 0x7F
			fill(dst[at:min(at+count, len(dst))], r.Byte())
			at += count
			continue
		}
		if code+1 > r.Left() {
			return false
		}
		copy(dst[at:], r.Next(code+1))
		at += code + 1
	}
	return isCINComplete(len(dst), at)
}

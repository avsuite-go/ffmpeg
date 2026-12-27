// Sierra VMD video decoder
// Copyright (c) 2004 The FFmpeg Project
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

// Ported to Go from libavcodec/vmdvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// sierra decodes the videos of games from Sierra. A packet changes a rectangle of the last picture.
type sierra struct {
	screen
	last          []byte // The pixels of the last picture, or nil.
	limit         int    // The largest size of the data after the decompression.
	data          []byte // The data after the decompression.
	leftX, startY int    // The position of the first pixel on the display.
}

func init() {
	register("vmdvideo", "vmdvideo", "Sierra VMD video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		const (
			headerSize      = 0x330
			palettePosition = 28
			sizePosition    = 800
		)
		header := stream.Extradata
		if len(header) != headerSize {
			return nil, picture.Invalid("size of the header")
		}
		d := &sierra{screen: newScreen(stream), limit: int(binary.LittleEndian.Uint32(header[sizePosition:]))}
		r := bitio.NewBytes(header[palettePosition:])
		d.readPalette(&r)
		return d, nil
	})
}

// readPalette reads all colors.
//
// Parameters:
//   - r: the data.
func (d *sierra) readPalette(r *bitio.Bytes) {
	for i := range d.palette {
		d.palette[i] = sixBits(r.Big24() & 0x3F3F3F)
	}
}

// ReadPicture implements [picture.Reader].
func (d *sierra) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const headerSize = 16
	if len(packet.Data) < headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	clear(d.pixels)
	if err := d.readRectangle(packet.Data[:headerSize], bitio.NewBytes(packet.Data[headerSize:])); err != nil {
		return nil, err
	}
	f, err := d.show()
	if err != nil {
		return nil, err
	}
	if d.last == nil {
		d.last = make([]byte, len(d.pixels))
	}
	d.pixels, d.last = d.last, d.pixels
	return f, nil
}

// readRectangle reads the rectangle that changes.
//
// Parameters:
//   - header: the header, with the position.
//   - r: the data after the header.
func (d *sierra) readRectangle(header []byte, r bitio.Bytes) error {
	const (
		hasPalette = 0x02 // This is in the last byte of the header.
		isPacked   = 0x80
		copies     = 1 // Pixels, or copies from the last picture.
		plain      = 2
		runs       = 3 // The same as copies, but there are also runs of equal pixels.
	)
	field := func(at int) int { return int(binary.LittleEndian.Uint16(header[at:])) }
	x, y := field(6), field(8)
	width, height := field(10)-x+1, field(12)-y+1
	isComplete := width == d.Stream.Width && height == d.Stream.Height
	if isComplete && (x != 0 || y != 0) {
		d.leftX, d.startY = x, y
	}
	x -= d.leftX
	y -= d.startY
	if x < 0 || width < 0 || x >= d.Stream.Width || x+width > d.Stream.Width ||
		y < 0 || height < 0 || y >= d.Stream.Height || y+height > d.Stream.Height {
		return picture.Invalid("position of the rectangle")
	}
	if x != 0 || y != 0 || !isComplete {
		copy(d.pixels, d.last)
	}
	if header[15]&hasPalette != 0 {
		if r.Skip(2); r.Left() < 3*len(d.palette) {
			return picture.Invalid("size of the palette")
		}
		d.readPalette(&r)
	}
	if r.Left() == 0 {
		return picture.Invalid("size of the packet")
	}
	method := r.Byte()
	if method&isPacked != 0 {
		var isCorrect bool
		if d.data, isCorrect = unpackVMD(d.data[:0], r, d.limit); !isCorrect {
			return picture.Invalid("compressed data")
		}
		r = bitio.NewBytes(d.data)
	}
	method &^= isPacked
	for i := range height {
		at := (y+i)*d.Stream.Width + x
		dst, isCorrect := d.pixels[at:][:width], true
		var last []byte
		if d.last != nil {
			last = d.last[at:][:width]
		}
		switch method {
		case plain:
			isCorrect = r.Read(dst) == width
		case copies, runs:
			isCorrect = readVMDRow(&r, dst, last, method == runs)
		}
		if !isCorrect {
			return picture.Invalid("data of the picture")
		}
	}
	if method != copies && method != plain && method != runs {
		return picture.Unsupported("method of compression")
	}
	return nil
}

// readVMDRow reads the pixels of a row. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - dst: the pixels.
//   - last: the same row of the last picture, or nil.
//   - hasRuns: the data can have runs of equal pixels.
func readVMDRow(r *bitio.Bytes, dst, last []byte, hasRuns bool) bool {
	const runs = 0xFF
	for at := 0; ; {
		code := r.Byte()
		count := int(code&0x7F) + 1
		switch {
		case code < 0x80:
			if at+count > len(dst) || last == nil {
				return false
			}
			copy(dst[at:], last[at:][:count])
		case hasRuns && r.PeekByte() == runs:
			r.Skip(1)
			readVMDRuns(r, dst[at:], count)
		default:
			if at+count > len(dst) || r.Left() < count {
				return false
			}
			r.Read(dst[at:][:count])
		}
		if at += count; at >= len(dst) {
			return at == len(dst)
		}
	}
}

// readVMDRuns reads pairs of pixels, or runs of equal pairs. It stops at the first command that is not correct.
//
// Parameters:
//   - r: the data.
//   - dst: the pixels up to the end of the row.
//   - count: the number of pixels to read. If the number is odd, there is one pixel before the pairs.
func readVMDRuns(r *bitio.Bytes, dst []byte, count int) {
	at := 0
	if count&1 != 0 {
		if r.Left() == 0 || len(dst) == 0 {
			return
		}
		dst[0], at = r.Byte(), 1
	}
	for isFirst := true; (isFirst || at < count) && r.Left() > 0; isFirst = false {
		code := r.Byte()
		size := int(code&0x7F) * 2
		if len(dst)-at < size {
			return
		}
		if part := dst[at:][:size]; code >= 0x80 {
			if r.Left() < size {
				return
			}
			r.Read(part)
		} else {
			if r.Left() < 2 {
				return
			}
			picture.Repeat(part, r.Next(2))
		}
		at += size
	}
}

// unpackVMD decompresses the data of a packet. It returns the data, and false if the compressed data is not correct.
//
// Parameters:
//   - dst: the memory for the result. Its size is 0.
//   - r: the compressed data.
//   - limit: the largest size of the result.
func unpackVMD(dst []byte, r bitio.Bytes, limit int) ([]byte, bool) {
	const (
		longTag    = 0x56781234 // There are long copies.
		windowSize = 0x1000
		space      = 0x20 // The value of the bytes before the start of the data.
	)
	left := r.Little32()
	if r.Left() < 4 || limit == 0 {
		return dst, false
	}
	start, longCount := 0xFEE, 0
	if tag := r; tag.Little32() == longTag {
		r.Skip(4)
		start, longCount = 0x111, 18
	}
	put := func() bool {
		if len(dst) >= limit || r.Left() == 0 {
			return false
		}
		dst = append(dst, r.Byte())
		left--
		return true
	}
	for left > 0 && r.Left() > 0 {
		flags := r.Byte()
		if flags == 0xFF && left > 8 && (r.Left() < 8 || limit-len(dst) < 8) {
			return dst, false
		}
		for i := 0; i < 8 && left != 0; i++ {
			if flags>>i&1 != 0 {
				if !put() {
					return dst, false
				}
				continue
			}
			low, high := int(r.Byte()), int(r.Byte())
			count := high&15 + 3
			if count == longCount {
				count += int(r.Byte())
			}
			if limit-len(dst) < count {
				return dst, false
			}
			// The position is absolute in a window that has the last 4096 bytes.
			offset := (start + len(dst) - (high>>4<<8 | low)) & (windowSize - 1)
			if offset == 0 {
				offset = windowSize
			}
			for range count {
				if at := len(dst) - offset; at >= 0 {
					dst = append(dst, dst[at])
				} else {
					dst = append(dst, space)
				}
			}
			left -= uint32(count) // As in the C version, a long copy at the end makes this number very large.
		}
	}
	return dst, true
}

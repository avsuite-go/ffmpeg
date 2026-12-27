// PIC pictures (Pictor and PC Paint)
// Copyright (c) 2010 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/pictordec.c in FFmpeg 9.1.

package still

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/cga"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// pictorModes gives the numbers of the colors in the graphics modes with 4 colors.
var pictorModes = [6][4]uint8{
	{0, 3, 5, 7}, {0, 2, 4, 6}, {0, 3, 4, 7}, // Weak colors.
	{0, 11, 13, 15}, {0, 10, 12, 14}, {0, 11, 12, 15}, // Strong colors.
}

// pictorReader reads one PIC file. The file starts with the lowest row.
type pictorReader struct {
	bitio.Bytes
	frame     *avutil.Frame
	width     int
	planes    int // The number of bit planes. Each plane adds bits to the pixels of the complete picture.
	planeBits int // The number of bits of a pixel in a plane.

	x, y, plane int // The position of the next pixel.
}

// readPictor is the function for a PIC file. Refer to [picture.Function].
func readPictor(b *picture.Base, data []byte) (*avutil.Frame, error) {
	p := pictorReader{Bytes: bitio.NewBytes(data)}
	if p.Left() < 11 || p.Little16() != 0x1234 {
		return nil, picture.Invalid("signature")
	}
	width, height := int(p.Little16()), int(p.Little16())
	p.Skip(4) // The position.
	bits := int(p.Byte())
	p.width, p.planeBits, p.planes = width, bits&15, bits>>4+1
	bits = p.planeBits * p.planes
	if p.planeBits > 8 || bits < 1 || bits > 32 {
		return nil, picture.Unsupported("number of bits")
	}
	kind, size := -1, 0 // The type and the size of the palette.
	if p.PeekByte() == 0xFF || bits == 1 || bits == 4 || bits == 8 {
		p.Skip(2)
		kind, size = int(p.Little16()), int(p.Little16())
		if p.Left() < size {
			return nil, picture.Invalid("size of the palette")
		}
	}
	b.Stream.PixelFormat = avutil.PixelFormatPAL8
	if err := avutil.CheckImageSize(width, height); err != nil {
		return nil, err
	}
	// A run has 5 bytes and a maximum of 65535 pixels.
	if p.Left() < width*height/math.MaxUint16*5 {
		return nil, picture.Invalid("size of the image")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	var err error
	if p.frame, err = b.NewFrame(); err != nil {
		return nil, err
	}
	palette := bitio.NewBytes(p.Next(size))
	readPictorPalette(&palette, kind, bits, picture.Palette(p.frame))

	p.y = height - 1
	if p.Little16() == 0 {
		for ; p.y >= 0 && p.Left() > 0; p.y-- {
			p.Read(picture.Row(p.frame, 0, p.y)[:width])
		}
	} else if !p.readRuns() {
		p.frame.Release()
		return nil, picture.Invalid("number of bit planes")
	}
	return p.frame, nil
}

// readPictorPalette reads the palette.
//
// Parameters:
//   - r: the contents of the palette.
//   - kind: the type of the palette.
//   - bits: the number of bits in a pixel, which selects the default palette.
//   - palette: the destination. All its colors are zero.
func readPictorPalette(r *bitio.Bytes, kind, bits int, palette []uint32) {
	mode := byte(math.MaxUint8)
	switch {
	case kind == 1 && r.Left() > 1 && r.PeekByte() < byte(len(pictorModes)):
		mode = r.Byte()
	case kind == 2:
		for i := range min(r.Left(), 16) {
			palette[i] = cga.Palette[min(r.Byte(), 15)]
		}
		return
	case kind == 3:
		for i := range min(r.Left(), 16) {
			palette[i] = cga.EGA(min(int(r.Byte()), 63))
		}
		return
	case kind == 4 || kind == 5:
		for i := range min(r.Left()/3, len(palette)) {
			color := r.Big24() << 2 // A component has 6 bits.
			palette[i] = color | picture.Opaque | color>>6&0x30303
		}
		return
	case bits == 1:
		palette[0], palette[1] = picture.Opaque, math.MaxUint32
		return
	case bits == 2:
		mode = 0
	default:
		copy(palette, cga.Palette[:])
		return
	}
	for i, color := range pictorModes[mode] {
		palette[i] = cga.Palette[color]
	}
}

// readRuns reads a compressed image. The result is false if more than one bit plane is missing.
func (p *pictorReader) readRuns() bool {
	var value byte
	for p.Left() >= 6 {
		// Each block has its size, its size after the decompression, and the byte that starts a run.
		left := p.Left()
		end := left - min(left, int(p.Little16()))
		p.Skip(2)
		marker := p.Byte()
		for p.plane < p.planes && p.Left() > end {
			run := 1
			if value = p.Byte(); value == marker {
				if run = int(p.Byte()); run == 0 {
					run = int(p.Little16())
				}
				value = p.Byte()
			}
			if p.fill(value, run); p.y < 0 {
				return true
			}
		}
	}
	if p.planes-p.plane > 1 {
		return false
	}
	if p.plane < p.planes && p.x < p.width {
		// The last value fills the remaining part of the picture.
		p.fill(value, ((p.y+1)*p.width-p.x)/(8/p.planeBits))
	}
	return true
}

// fill writes a byte repeatedly.
//
// Parameters:
//   - value: the byte. Its high bits are the first pixel.
//   - run: the number of repetitions.
func (p *pictorReader) fill(value byte, run int) {
	if p.planeBits == 8 {
		p.fillBytes(value, run)
		return
	}
	// As in FFmpeg, the remaining low bits of a byte have no effect if a pixel has 3, 5, 6 or 7 bits.
	shift, mask := p.plane*p.planeBits, 1<<p.planeBits-1
	row := picture.Row(p.frame, 0, p.y)
	perByte := 8 / p.planeBits
	complete := p.width / perByte * perByte // The number of pixels in the complete bytes of a row.
	pixel := func(j int) byte { return byte(int(value) >> j & mask << shift) }
	for ; run > 0; run-- {
		for j := 8 - p.planeBits; j >= 0; j -= p.planeBits {
			row[p.x] |= pixel(j)
			for p.x++; p.x == p.width; {
				p.x = 0
				if p.y--; p.y < 0 {
					p.y = p.frame.Height - 1
					if p.plane++; p.plane >= p.planes {
						return
					}
					shift += p.planeBits
				}
				row = picture.Row(p.frame, 0, p.y)
				if p.planes == 1 && run*perByte >= p.width && perByte < complete {
					// The run contains the complete row.
					for ; p.x < perByte; p.x++ {
						if j < p.planeBits {
							j = 8
						}
						j -= p.planeBits
						row[p.x] |= pixel(j)
					}
					picture.Repeat(row[p.x:p.width], row[:perByte])
					run -= p.width / perByte
					p.x = complete
				}
			}
		}
	}
}

// fillBytes writes a run of pixels with 8 bits. The row is negative after the last pixel.
//
// Parameters:
//   - value: the pixel.
//   - run: the number of pixels.
func (p *pictorReader) fillBytes(value byte, run int) {
	for run > 0 {
		row := picture.Row(p.frame, 0, p.y)[p.x:p.width]
		if run < len(row) {
			picture.Repeat(row[:run], []byte{value})
			p.x += run
			return
		}
		picture.Repeat(row, []byte{value})
		run -= len(row)
		p.x = 0
		if p.y--; p.y < 0 {
			return
		}
	}
}

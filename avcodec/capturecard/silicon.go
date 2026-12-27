// Video codecs of Silicon Graphics workstations
// Copyright (c) 2012 Peter Ross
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

// Ported to Go from libavcodec/sgirledec.c and libavcodec/mvcdec.c in FFmpeg 9.1.

package capturecard

import (
	"bytes"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	register("sgirle", "Silicon Graphics RLE 8-bit video", avutil.PixelFormatBGR8, 1, 1, readRunLength)
	registerCompressor("mvc1", "Silicon Graphics Motion Video Compressor 1", avutil.PixelFormatRGB555LE, 3, readCompressor1)
	registerCompressor("mvc2", "Silicon Graphics Motion Video Compressor 2", avutil.PixelFormatBGRA, 0, readCompressor2)
}

// registerCompressor adds a Motion Video Compressor decoder. Such a picture has blocks with 4x4 pixels.
//
// Parameters:
//   - name: the name.
//   - longName: the description.
//   - format: the pixel format.
//   - extra: the number of pixels to add to the size before the decoder makes it a multiple of 4.
//   - read: the function that decodes a packet.
func registerCompressor(name, longName string, format avutil.PixelFormat, extra int, read picture.Function) {
	picture.Register(avcodec.Descriptor{Name: name, LongName: longName},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			r := &reader{Base: picture.NewBase(stream), read: read}
			r.Stream.PixelFormat = format
			return r, r.SetSize((stream.Width+extra)&^3, (stream.Height+extra)&^3)
		})
}

// paint is a position in a picture that a decoder fills from the left to the right and from the top to the bottom.
type paint struct {
	frame *avutil.Frame
	x, y  int
}

// row returns the part of the current row that is not complete.
func (p *paint) row() []uint8 { return picture.Row(p.frame, 0, p.y)[p.x:p.frame.Width] }

// move goes to the right. It returns false at the end of the picture.
//
// Parameters:
//   - count: the number of pixels. It is not larger than the number of pixels in the row.
func (p *paint) move(count int) bool {
	if p.x += count; p.x >= p.frame.Width {
		p.x, p.y = 0, p.y+1
	}
	return p.y < p.frame.Height
}

// readRunLength reads repeated pixels and single pixels. Refer to [picture.Function].
func readRunLength(b *picture.Base, data []byte) (*avutil.Frame, error) {
	if len(data)*96 < b.Stream.Width*b.Stream.Height {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	// The source has red, blue and green bits. The frame has blue, green and red bits.
	convert := func(v uint8) uint8 { return v<<3&0xF8 | v>>5 }
	p := paint{frame: f}
	for len(data) >= 2 {
		count := int(data[0])
		switch data = data[1:]; {
		case count > 0 && count < 0xC0:
			for color := convert(data[0]); count > 0; {
				row := p.row()
				row = row[:min(count, len(row))]
				for i := range row {
					row[i] = color
				}
				if count -= len(row); !p.move(len(row)) {
					return f, nil
				}
			}
			data = data[1:]
		case count > 0xC0:
			for count -= 0xC0; count > 0 && len(data) > 0; {
				row := p.row()
				row = row[:min(count, len(row), len(data))]
				for i := range row {
					row[i] = convert(data[i])
				}
				if !p.move(len(row)) {
					return f, nil
				}
				count, data = count-len(row), data[len(row):]
			}
		default:
			f.Release()
			return nil, picture.Unsupported("code")
		}
	}
	return f, nil
}

// readCompressor1 reads blocks with 2 or 8 colors. Refer to [picture.Function].
func readCompressor1(b *picture.Base, data []byte) (*avutil.Frame, error) {
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	r := bitio.NewBytes(data)
	for y := 0; y < f.Height; y += 4 {
		for x := 0; x < f.Width; x += 4 {
			if r.Left() < 6 {
				return f, nil
			}
			mask := r.Big16()
			var colors [8]uint16
			colors[0], colors[1] = uint16(r.Big16()), uint16(r.Big16())
			if colors[0]&0x8000 == 0 {
				copy(colors[2:], colors[:2])
				copy(colors[4:], colors[:4])
			} else {
				if r.Left() < 12 {
					f.Release()
					return nil, picture.Invalid("size of the packet")
				}
				for i := range colors[2:] {
					colors[2+i] = uint16(r.Big16())
				}
			}
			for i := range colors {
				colors[i] &= 0x7FFF
			}
			// In this format, a set bit selects the first color of a pair.
			drawBlock(f, x, y, 1, ^uint32(mask), &colors)
		}
	}
	return f, nil
}

// drawBlock writes a block with 4x4 pixels. Each quarter of the block has two colors.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position.
//   - step: the distance between two rows, which is 1 or -1.
//   - mask: a bit for each pixel. It selects the second color of the pair.
//   - colors: the pairs of colors.
func drawBlock[T uint16 | uint32](f *avutil.Frame, x, y, step int, mask uint32, colors *[8]T) {
	for i := range 4 {
		row := avutil.View[T](picture.Row(f, 0, y+i*step))[x : x+4]
		for j := range row {
			row[j] = colors[(uint32(i&2*2+j&2)+mask&1)&7]
			mask >>= 1
		}
	}
}

// readCompressor2 reads blocks with 1, 2 or 8 colors. The colors are in a palette. Refer to [picture.Function].
func readCompressor2(b *picture.Base, data []byte) (*avutil.Frame, error) {
	const opaque = 0xFF << 24
	r := bitio.NewBytes(data)
	if r.Left() < 6 {
		return nil, picture.Invalid("size of the packet")
	}
	r.Skip(4) // The size of the picture.
	if r.Byte() != 0 {
		return nil, picture.Unsupported("bitmap")
	}
	count := int(r.Byte())
	if r.Left() < 3*count {
		return nil, picture.Invalid("size of the packet")
	}
	var palette [128]uint32
	for i := range count {
		if color := r.Big24(); i < len(palette) {
			palette[i] = opaque | uint32(color)
		}
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	first, step := 0, 1 // The first row and the direction.
	if bytes.HasSuffix(b.Stream.Extradata, []byte("BottomUp\x00")) {
		first, step = f.Height-1, -1
	}
	for y := 0; y < f.Height; y += 4 {
		for x := 0; x < f.Width && r.Left() > 0; x += 4 {
			colors, mask, ok := readColors(&r, &palette)
			if !ok {
				f.Release()
				return nil, picture.Invalid("size of the packet")
			}
			drawBlock(f, x, first+y*step, step, mask, &colors)
		}
	}
	return f, nil
}

// readColors reads the colors of a block. It returns false if the packet is not complete.
//
// Parameters:
//   - r: the packet.
//   - palette: the colors.
func readColors(r *bitio.Bytes, palette *[128]uint32) (colors [8]uint32, mask uint32, ok bool) {
	const opaque = 0xFF << 24
	first := uint32(r.Byte())
	isDirect, isGray := first&0x80 != 0, first&0x40 != 0
	switch value := first&0x3F<<2 | first&0x3F>>4; {
	case isDirect && isGray:
		fill(&colors, opaque|value*0x010101)
		return colors, 0, true
	case isDirect:
		ok = r.Left() >= 2
		fill(&colors, opaque|uint32(r.Little16())<<8|value)
		return colors, 0, ok
	}
	if r.Left() < 1 {
		return colors, 0, false
	}
	second := uint32(r.Byte())
	colors[0], colors[1] = palette[first&127], palette[second&127]
	switch {
	case second&0x80 == 0:
		ok = r.Left() >= 8
		for i := range colors[2:] {
			colors[2+i] = palette[r.Byte()&127]
		}
	case first&127 == second&127:
		fill(&colors, colors[0])
		return colors, 0, true
	default:
		ok = r.Left() >= 2
		copy(colors[2:], colors[:2])
		copy(colors[4:], colors[:4])
	}
	return colors, uint32(r.Little16()), ok
}

// fill sets all colors to the same value.
//
// Parameters:
//   - colors: the colors.
//   - color: the value.
func fill(colors *[8]uint32, color uint32) {
	for i := range colors {
		colors[i] = color
	}
}

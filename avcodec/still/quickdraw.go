// PICT pictures (Apple QuickDraw)
// Copyright (c) 2004 Konstantin Shishkov
// Copyright (c) 2015 Vittorio Giovara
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

// Ported to Go from libavcodec/qdrw.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the operations of a PICT file that have an effect. The decoder shows the first bitmap of the file.
const (
	pictClip         = 0x0001
	pictPacked       = 0x0098 // A bitmap with a palette.
	pictPackedRegion = 0x0099 // A bitmap with a palette and a mask.
	pictDirect       = 0x009A // A bitmap without a palette.
	pictDirectRegion = 0x009B // A bitmap without a palette, with a mask.
	pictComment      = 0x00A1
)

const (
	pictFileHeader  = 512 // The size of the header that is only in files.
	pictLeastHeader = 40
)

// pictVersion returns the version in the header of a picture, or zero.
//
// Parameters:
//   - data: the picture.
func pictVersion(data []byte) int {
	if len(data) < pictLeastHeader {
		return 0
	}
	number := func(at int) uint16 { return binary.BigEndian.Uint16(data[at:]) }
	switch {
	case number(6) == 0 || number(8) == 0:
		return 0
	case number(10) == 0x1101:
		return 1
	case number(10) == 0x0011 && number(12) == 0x02FF:
		return 2
	}
	return 0
}

// readPICT reads a QuickDraw picture. Refer to [picture.Function].
func readPICT(b *picture.Base, data []byte) (*avutil.Frame, error) {
	if len(data) >= pictFileHeader+pictLeastHeader && pictVersion(data[pictFileHeader:]) != 0 {
		data = data[pictFileHeader:]
	}
	if len(data) < pictLeastHeader {
		return nil, picture.Invalid("size of the file")
	}
	r := bitio.NewBytes(data)
	r.Skip(6)
	height, width := int(r.Big16()), int(r.Big16())
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	if pictVersion(data) != 2 {
		return nil, picture.Unsupported("version of the picture")
	}
	r.Skip(30)
	for r.Left() >= 4 {
		switch operation := r.Big16(); operation {
		case pictClip:
			r.Skip(10)
		case pictComment:
			r.Skip(2)
			r.Skip(int(r.Big16()))
		case pictPacked, pictPackedRegion:
			return readPICTPacked(b, &r, operation == pictPackedRegion)
		case pictDirect, pictDirectRegion:
			return readPICTDirect(b, &r, operation == pictDirectRegion)
		}
	}
	return nil, picture.Invalid("picture without a bitmap")
}

// pictMaskSize is the size of the description of a mask. As in FFmpeg, the mask has no effect.
const pictMaskSize = 10

// readPICTPacked reads a bitmap with a palette.
//
// Parameters:
//   - b: the decoder.
//   - r: the picture after the number of the operation.
//   - hasMask: there is a mask.
func readPICTPacked(b *picture.Base, r *bitio.Bytes, hasMask bool) (*avutil.Frame, error) {
	isDevice := r.Big16()&0x8000 != 0 // The palette does not have the numbers of the colors.
	r.Skip(28)
	components, depth := r.Big16(), r.Big16()
	switch {
	case components == 1 && (depth == 8 || depth == 4 || depth == 2):
		b.Stream.PixelFormat = avutil.PixelFormatPAL8
	case components == 3 && depth == 5:
		b.Stream.PixelFormat = avutil.PixelFormatRGB555LE
	default:
		return nil, picture.Invalid("pixel format")
	}
	r.Skip(18)
	colors := int(r.Big16()) + 1
	if colors > 256 || r.Left() < colors*8 {
		return nil, picture.Invalid("size of the palette")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	for i := range colors {
		color := r.Next(8)
		index := int(binary.BigEndian.Uint16(color))
		if index > 255 && !isDevice {
			continue
		}
		if f.PixelFormat != avutil.PixelFormatPAL8 {
			f.Release()
			return nil, picture.Invalid("palette")
		}
		if isDevice {
			index = i
		}
		// Each component has 16 bits.
		picture.Palette(f)[index] = picture.Opaque | uint32(color[2])<<16 | uint32(color[4])<<8 | uint32(color[6])
	}
	r.Skip(18)
	if hasMask {
		r.Skip(pictMaskSize)
	}
	rows := pictRows{Bytes: r, unit: 1, write: writeSamples(1)}
	switch {
	case depth == 5:
		rows.unit, rows.write = 2, writePICTWords
	case depth < 8:
		rows.write = writePICTBits(int(depth))
		rows.isShort = depth == 2 && f.Width/4 <= 200
	}
	return rows.read(f)
}

// readPICTDirect reads a bitmap without a palette.
//
// Parameters:
//   - b: the decoder.
//   - r: the picture after the number of the operation.
//   - hasMask: there is a mask.
func readPICTDirect(b *picture.Base, r *bitio.Bytes, hasMask bool) (*avutil.Frame, error) {
	r.Skip(4)
	if r.Big16()&0x3FFF <= 250 {
		return nil, picture.Unsupported("short rows")
	}
	r.Skip(4)
	height, width := int(r.Big16()), int(r.Big16())
	r.Skip(2)
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	packing := r.Big16()
	r.Skip(16)
	components, depth := r.Big16(), r.Big16()
	rows := pictRows{Bytes: r, unit: 1, write: writeSamples(int(components))}
	switch {
	case components == 3 && depth == 8:
		b.Stream.PixelFormat = avutil.PixelFormatRGB24
	case components == 4 && depth == 8:
		b.Stream.PixelFormat = avutil.PixelFormatARGB
	case components == 3 && depth == 5 || components == 2 && depth == 8:
		b.Stream.PixelFormat = avutil.PixelFormatRGB555LE
		rows.unit, rows.write = 2, writePICTWords
	default:
		return nil, picture.Invalid("pixel format")
	}
	if packing == 0 {
		packing = components
	}
	if packing != 3 && packing != 4 {
		return nil, picture.Unsupported("type of compression")
	}
	if r.Left() < 30 {
		return nil, picture.Invalid("size of the picture")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	r.Skip(30)
	if hasMask {
		r.Skip(pictMaskSize)
	}
	return rows.read(f)
}

// pictRows decompresses the rows of a bitmap. Each row has its size and then runs.
type pictRows struct {
	*bitio.Bytes
	unit    int  // The number of bytes that a run repeats.
	isShort bool // The size of a row has 8 bits, not 16.
	row     []byte
	write   func(dst, src []byte) // Converts a row after the decompression.
}

// read decompresses all rows of a picture and returns the picture. If there is an error, it releases the picture.
//
// Parameters:
//   - f: the picture.
func (p *pictRows) read(f *avutil.Frame) (*avutil.Frame, error) {
	size := f.PixelFormat.Descriptor().Component[0].Step * f.Width
	for y := range f.Height {
		left := 0
		if p.isShort {
			left = int(p.Byte())
		} else {
			left = int(p.Big16())
		}
		if p.Left() < left {
			f.Release()
			return nil, picture.Invalid("size of a row")
		}
		p.row = p.row[:0]
		for left > 0 {
			code := int(p.Byte())
			var pixel [2]byte
			if code&0x80 != 0 {
				p.Read(pixel[:p.unit])
				for range 257 - code {
					p.row = append(p.row, pixel[:p.unit]...)
				}
				left -= 1 + p.unit
				continue
			}
			for range code + 1 {
				pixel = [2]byte{}
				p.Read(pixel[:p.unit])
				p.row = append(p.row, pixel[:p.unit]...)
			}
			left -= 1 + (code+1)*p.unit
		}
		p.write(picture.Row(f, 0, y)[:size], p.row)
	}
	return f, nil
}

// writeSamples returns the function that writes a row in which all samples of a component are together. If there are too many samples,
// the row starts again.
//
// Parameters:
//   - step: the number of components.
func writeSamples(step int) func(dst, src []byte) {
	return func(dst, src []byte) {
		if step == 1 {
			copy(dst, src)
			return
		}
		at := 0
		for _, v := range src {
			if at < len(dst) {
				dst[at] = v
			}
			if at += step; at >= len(dst) {
				at -= len(dst) - 1
			}
		}
	}
}

// writePICTBits returns the function that writes a row with pixels of 2 or 4 bits.
//
// Parameters:
//   - bits: the number of bits.
func writePICTBits(bits int) func(dst, src []byte) {
	return func(dst, src []byte) { picture.Unpack(dst[:min(len(dst), len(src)*8/bits)], src, bits) }
}

// writePICTWords writes a row of pixels with 16 bits.
//
// Parameters:
//   - dst: the destination.
//   - src: the pixels, which are big-endian.
func writePICTWords(dst, src []byte) {
	for i := 0; i < min(len(dst), len(src)); i += 2 {
		dst[i], dst[i+1] = src[i+1], src[i]
	}
}

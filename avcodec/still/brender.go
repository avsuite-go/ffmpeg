// PIX pictures of BRender
// Copyright (c) 2012 Aleksi Nurmi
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

// Ported to Go from libavcodec/brenderpix.c in FFmpeg 9.1.

package still

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	// These are the types of the parts of a BRender file.
	brenderHeader      = 0x03
	brenderOtherHeader = 0x3D
	brenderImage       = 0x21

	brenderPaletteSize = 1032 // The size of a part with a palette. There are 4 zero bytes before and after the colors.
)

// brenderPalette has the default colors: 64 shades of gray, then 32 shades each of blue, green, cyan, red, magenta and yellow.
var brenderPalette = func() (palette [256]uint32) {
	const grays = "\x00\x03\x06\x09\x0C\x0F\x12\x15\x18\x1B\x1E\x21\x24\x27\x2A\x2D\x31\x34\x37\x3A\x3D\x40\x43\x46\x49\x4C\x4F\x52" +
		"\x55\x58\x5B\x5E\x62\x65\x68\x6B\x6E\x71\x74\x77\x7A\x7D\x80\x83\x86\x89\x8C\x8F\x93\x99\xA0\xA7\xAE\xB4\xBB\xC2\xC9\xCF\xD6" +
		"\xDD\xE4\xEA\xF1\xF8"
	// These are the values of the weak components and of the strong components in the shades of a color.
	const weak = "\x00\x02\x05\x07\x0A\x0C\x0F\x11\x14\x16\x18\x1B\x1E\x20\x22\x25\x28\x2A\x2D\x2F\x31\x34\x37\x39\x3C\x54\x6C\x85\x9D\xB5\xCE\xE6"
	const strong = "\x00\x09\x13\x1D\x27\x31\x3B\x45\x4F\x59\x63\x6D\x77\x80\x8A\x94\x9E\xA8\xB2\xBC\xC6\xD0\xDA\xE4\xEE\xF0\xF2\xF4\xF6\xF8\xFA\xFC"
	for i := range len(grays) {
		palette[i] = picture.Opaque | uint32(grays[i])*0x010101
	}
	for i := len(grays); i < len(palette); i++ {
		// The bits of the number of the color select the strong components.
		color, shade := i/len(weak)-1, i%len(weak)
		palette[i] = picture.Opaque
		for component := range 3 {
			value := weak[shade]
			if color>>component&1 != 0 {
				value = strong[shade]
			}
			palette[i] |= uint32(value) << (8 * component)
		}
	}
	return palette
}()

// brenderFormats gives the pixel format and the number of bytes in a pixel for each type of picture.
var brenderFormats = map[byte]struct {
	format avutil.PixelFormat
	size   int
}{
	3:  {avutil.PixelFormatPAL8, 1},
	4:  {avutil.PixelFormatRGB555BE, 2},
	5:  {avutil.PixelFormatRGB565BE, 2},
	6:  {avutil.PixelFormatRGB24, 3},
	7:  {avutil.PixelFormat0RGB, 4},
	8:  {avutil.PixelFormatARGB, 4},
	18: {avutil.PixelFormatYA8, 2},
}

// readBRenderHeader reads the header of a picture or of a palette. The result ok is false if it is damaged.
//
// Parameters:
//   - r: the file, after the type of the part.
func readBRenderHeader(r *bitio.Bytes) (kind byte, width, height int, ok bool) {
	const known = 7 // The number of bytes that this function reads after the size.
	size := int(r.Big32())
	kind = r.Byte()
	r.Skip(2)
	width, height = int(r.Big16()), int(r.Big16())
	if size < known+4 {
		return 0, 0, 0, false
	}
	r.Skip(size - known)
	return kind, width, height, true
}

// readBRender reads a BRender PIX file. Refer to [picture.Function].
func readBRender(b *picture.Base, data []byte) (*avutil.Frame, error) {
	r := bitio.NewBytes(data)
	isHeader := func(part uint32) bool { return part == brenderHeader || part == brenderOtherHeader }
	if r.Big32() != 0x12 || r.Big32() != 8 || r.Big32() != 2 || r.Big32() != 2 || !isHeader(r.Big32()) {
		return nil, picture.Invalid("signature")
	}
	kind, width, height, ok := readBRenderHeader(&r)
	if !ok {
		return nil, picture.Invalid("size of the header")
	}
	format, ok := brenderFormats[kind]
	if !ok {
		return nil, picture.Unsupported("type of the picture")
	}
	b.Stream.PixelFormat = format.format
	size := format.size * width
	if r.Left() < size*height {
		return nil, picture.Invalid("size of the image")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	part := r.Big32()
	if hasPalette := format.format == avutil.PixelFormatPAL8; hasPalette && isHeader(part) {
		if part, ok = readBRenderPalette(&r, picture.Palette(f)); !ok {
			f.Release()
			return nil, picture.Invalid("palette")
		}
	} else if hasPalette {
		copy(picture.Palette(f), brenderPalette[:])
	}
	left := int(r.Big32())
	r.Skip(8)
	if part != brenderImage || left != r.Left() || left < size*height {
		f.Release()
		return nil, picture.Invalid("image")
	}
	for y := range height {
		r.Read(picture.Row(f, 0, y)[:size])
	}
	return f, nil
}

// readBRenderPalette reads the palette of a picture. The first result is the type of the part after it. The second result is false if the
// palette is damaged.
//
// Parameters:
//   - r: the file, after the type of the header of the palette.
//   - palette: the destination.
func readBRenderPalette(r *bitio.Bytes, palette []uint32) (uint32, bool) {
	if _, _, _, ok := readBRenderHeader(r); !ok {
		return 0, false
	}
	part, size := r.Big32(), r.Big32()
	r.Skip(8)
	if part != brenderImage || size != brenderPaletteSize || r.Left() < brenderPaletteSize {
		return 0, false
	}
	for i := range 256 {
		palette[i] = picture.Opaque | r.Big32()
	}
	r.Skip(8)
	return r.Big32(), true
}

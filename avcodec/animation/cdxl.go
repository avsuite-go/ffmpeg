// Commodore CDXL decoder
// Copyright (c) 2011-2012 Paul B Mahol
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

// Ported to Go from libavcodec/cdxl.c in FFmpeg 9.1.

package animation

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() { picture.RegisterFunction("cdxl", "Commodore CDXL video", readCDXL) }

// readCDXL reads a picture of an Amiga computer. Refer to [picture.Function].
func readCDXL(b *picture.Base, data []byte) (*avutil.Frame, error) {
	const (
		headerSize = 32
		// These are the possible arrangements of the bits.
		bitPlanes = 0x00 // One complete plane after the other one.
		chunky    = 0x20 // One complete pixel after the other one.
		bitLines  = 0x80 // One row of each plane.
	)
	if len(data) < headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	big := func(at int) int { return int(binary.BigEndian.Uint16(data[at:])) }
	kind, isHAM, format := data[0], data[1]&7 == 1, data[1]&0xE0
	isPlain := data[1]&7 == 0
	width, height, depth, paletteSize := big(14), big(16), int(data[19]), big(20)
	if kind > 1 || paletteSize > 768-256*int(kind) || len(data) < headerSize+paletteSize || depth < 1 {
		return nil, picture.Invalid("header")
	}
	if format != bitPlanes && format != bitLines && format != chunky {
		return nil, picture.Unsupported("arrangement of the pixels")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	palette := readCDXLPalette(data[headerSize:][:paletteSize], kind == 1)
	data = data[headerSize+paletteSize:]
	columns := width
	if format != chunky {
		columns = (width + 15) &^ 15
	}
	if len(data) < columns*height*depth/8 {
		return nil, picture.Invalid("size of the packet")
	}
	switch {
	case isPlain && paletteSize != 0 && depth <= 8 && format != chunky:
		b.Stream.PixelFormat = avutil.PixelFormatPAL8
	case isHAM && (depth == 6 || depth == 8) && format != chunky:
		if paletteSize != 1<<(depth-1) {
			return nil, picture.Invalid("size of the palette")
		}
		b.Stream.PixelFormat = avutil.PixelFormatBGR24
	case isPlain && depth == 24 && format == chunky && paletteSize == 0:
		b.Stream.PixelFormat = avutil.PixelFormatRGB24
	default:
		return nil, picture.Unsupported("type of the pixels")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	if format == chunky {
		for y := range height {
			copy(picture.Row(f, 0, y), data[y*width*3:][:width*3])
		}
		return f, nil
	}
	next, plane := columns/8*height, columns/8 // The distances to the next plane and to the next row.
	if format == bitLines {
		next, plane = columns/8, columns/8*depth
	}
	indexes := make([]byte, width)
	for y := range height {
		row := indexes
		if !isHAM {
			row = picture.Row(f, 0, y)[:width]
		}
		clear(row)
		for i := range depth {
			picture.AddPlane(row, data[y*plane+i*next:][:columns/8], i)
		}
		if isHAM && !paintHAM(picture.Row(f, 0, y), row, palette, depth) {
			f.Release()
			return nil, picture.Invalid("number of a color")
		}
	}
	if !isHAM {
		copy(picture.Palette(f), palette)
	}
	return f, nil
}

// readCDXLPalette returns the colors.
//
// Parameters:
//   - data: the palette in the packet.
//   - isShort: a color has 16 bits. If not, it has 24 bits.
func readCDXLPalette(data []byte, isShort bool) (palette []uint32) {
	if isShort {
		for ; len(data) >= 2; data = data[2:] {
			palette = append(palette, shortColor(uint32(binary.BigEndian.Uint16(data)))|picture.Opaque)
		}
		return palette
	}
	for ; len(data) >= 3; data = data[3:] {
		palette = append(palette, uint32(data[0])<<16|uint32(data[1])<<8|uint32(data[2])|picture.Opaque)
	}
	return palette
}

// shortColor converts a color with 4 bits for each component to 8 bits for each component.
//
// Parameters:
//   - v: the color.
func shortColor(v uint32) uint32 { return (v>>8&15<<16 | v>>4&15<<8 | v&15) * 0x11 }

// paintHAM writes a row in the mode "hold and modify" of the Amiga. A pixel selects a color of the palette, or it changes one component
// of the color on its left. The function returns false if the palette does not have the color.
//
// Parameters:
//   - dst: the pixels, with the components blue, green and red.
//   - src: the codes.
//   - palette: the colors. It has at least one color.
//   - depth: the number of bits in a code. The two high bits select what the code does.
func paintHAM(dst, src []byte, palette []uint32, depth int) bool {
	bits := uint(depth-2) & 7
	low := uint32(0xFF) >> bits // The bits of a component that do not change.
	if bits == 4 {
		low = 0
	}
	color := palette[0]
	for x, code := range src {
		value := uint32(code & (1<<bits - 1))
		if kind := code >> bits; kind == 0 {
			if int(value) >= len(palette) {
				return false
			}
			color = palette[value]
		} else {
			component := value << (8 - bits)
			if bits == 4 {
				component |= value
			}
			shift := [4]uint{0, 0, 16, 8}[kind&3]
			color = color&^(0xFF<<shift) | color&(low<<shift) | component<<shift
		}
		dst[3*x], dst[3*x+1], dst[3*x+2] = byte(color), byte(color>>8), byte(color>>16)
	}
	return true
}

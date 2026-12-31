// DPX pictures: the pixels
// Copyright (c) 2009 Jimmy Christensen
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

// Ported to Go from libavcodec/dpx.c in FFmpeg 9.1.

package dpx

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// unpack reads the pixels.
//
// Parameters:
//   - f: the picture.
//   - e: the type of the pixels.
//   - depth: the number of bits of a value.
//   - stride: the number of bytes from one row to the next in the file.
func (h *header) unpack(f *avutil.Frame, e element, depth, stride int) {
	data := h.data[h.start:]
	planes := f.PixelFormat.Descriptor().Flags&avutil.PixelPlanar != 0
	values := f.Width * e.components
	switch {
	case planes && depth == 8: // The first component is a color difference. As in FFmpeg, the rows have no padding.
		for y := range f.Height {
			distribute(f, y, data[y*values:][:values], [...]int{1, 0, 2, 3})
		}
	case depth == 8 || depth == 16:
		for y := range f.Height {
			copy(picture.Row(f, 0, y), data[y*stride:][:values*depth/8])
		}
	case depth == 10 && e.components == 3 && h.packing == 1 && !h.isContinuous:
		for y := range f.Height {
			h.unpackColors(f, y, data[y*stride:])
		}
	default:
		row := make([]uint16, values+2) // A word can have two more values.
		for y := range f.Height {
			switch src := data[y*stride:]; {
			case h.isContinuous:
				first := y * values
				h.unpackWords(row, data[first/3*4:], e.components == 1)
				// The first values can be from the row before this one.
				if skipped := first % 3; skipped != 0 {
					copy(row, row[skipped:])
					h.unpackWords(row[3-skipped:], data[(first/3+1)*4:], e.components == 1)
				}
			case depth == 10:
				h.unpackWords(row, src, e.components == 1)
			case h.packing != 0:
				shift := 0
				if h.packing == 1 {
					shift = 4
				}
				for x := range row[:values] {
					row[x] = h.Uint16(src[x*2:]) >> shift & 0xFFF
				}
			default:
				h.unpackBits(row[:values], src)
			}
			if planes {
				distribute(f, y, row[:values], [...]int{2, 0, 1, 3})
			} else {
				copy(avutil.View[uint16](picture.Row(f, 0, y)), row[:values])
			}
		}
	}
}

// distribute writes the values of a row to the planes.
//
// Parameters:
//   - f: the picture.
//   - y: the number of the row.
//   - row: the values of all components.
//   - planes: the plane for each component.
func distribute[T uint8 | uint16](f *avutil.Frame, y int, row []T, planes [4]int) {
	components := len(row) / f.Width
	for i, plane := range planes[:components] {
		dst := avutil.View[T](picture.Row(f, plane, y))[:f.Width]
		for x := range dst {
			dst[x] = row[x*components+i]
		}
	}
}

// word returns 32 bits of the picture. It is faster than the functions of the interface in [header].
//
// Parameters:
//   - src: the bytes.
func (h *header) word(src []byte) uint32 {
	v := binary.LittleEndian.Uint32(src)
	if h.isBig {
		v = bits.ReverseBytes32(v)
	}
	return v
}

// unpackColors reads a row of a picture with three colors and 10 bits. A word contains a complete pixel. This is the usual format of
// film scanners.
//
// Parameters:
//   - f: the picture.
//   - y: the number of the row.
//   - src: the words.
func (h *header) unpackColors(f *avutil.Frame, y int, src []byte) {
	green := avutil.View[uint16](picture.Row(f, 0, y))[:f.Width]
	blue := avutil.View[uint16](picture.Row(f, 1, y))[:len(green)]
	red := avutil.View[uint16](picture.Row(f, 2, y))[:len(green)]
	src = src[:4*len(green)]
	for x := range green {
		v := h.word(src[4*x:])
		red[x], green[x], blue[x] = uint16(v>>22), uint16(v>>12&0x3FF), uint16(v>>2&0x3FF)
	}
}

// unpackWords reads values with 10 bits. Each word has three values.
//
// Parameters:
//   - row: the values. The function also uses the space for the unused values of the last word.
//   - src: the words.
//   - isGray: the picture has one component. Then the first value of a word is in the lowest bits.
func (h *header) unpackWords(row []uint16, src []byte, isGray bool) {
	const mask = 0x3FF
	padding := 0 // The number of unused bits below the values.
	if h.packing == 1 {
		padding = 2
	}
	for ; len(row) >= 3; row = row[3:] {
		if len(src) < 4 {
			return
		}
		word := h.word(src)
		src = src[4:]
		values := (*[3]uint16)(row)
		values[0], values[1], values[2] = uint16(word>>(20+padding)&mask), uint16(word>>(10+padding)&mask), uint16(word>>padding&mask)
		if isGray {
			slices.Reverse(values[:])
		} else if padding == 0 {
			values[2] |= uint16(word >> 30) // FFmpeg does not remove these unused bits.
		}
	}
}

// unpackBits reads values with 12 bits without padding.
//
// Parameters:
//   - row: the values.
//   - src: the words. The first value is in the lowest bits.
func (h *header) unpackBits(row []uint16, src []byte) {
	var hold uint64
	count := 0
	for x := range row {
		if count < 12 {
			hold |= uint64(h.word(src)) << count
			src = src[4:]
			count += 32
		}
		row[x] = uint16(hold & 0xFFF)
		hold >>= 12
		count -= 12
	}
}

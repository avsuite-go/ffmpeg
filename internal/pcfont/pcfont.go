// Fonts of graphics cards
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

// Ported to Go from libavcodec/cga_data.c in FFmpeg 9.1.

// Package pcfont has the fonts in the memory of the first graphics cards for personal computers.
package pcfont

import _ "embed"

// Font has the 256 characters of code page 437. A character has one byte for each row, and the high bit is the pixel on the left.
type Font struct {
	Height int // The number of rows. The width is 8 pixels.
	bits   string
}

//go:embed cga8.bin
var cga string

//go:embed vga16.bin
var vga string

// CGA is the font of the Color Graphics Adapter, and VGA is the font of the Video Graphics Array.
var (
	CGA = Font{Height: 8, bits: cga}
	VGA = Font{Height: 16, bits: vga}
)

// Draw draws a character.
//
// Parameters:
//   - dst: the picture from the top left corner of the character, with one byte in a pixel.
//   - stride: the number of bytes from one row to the next one.
//   - character: the character.
//   - front, back: the colors.
func (f Font) Draw(dst []byte, stride int, character, front, back byte) {
	for y := range f.Height {
		row := dst[y*stride:][:8]
		line := f.bits[int(character)*f.Height+y]
		for x := range row {
			row[x] = back
			if line<<x&0x80 != 0 {
				row[x] = front
			}
		}
	}
}

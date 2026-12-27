// The colors of old graphics cards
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

// Package cga has the colors of the first graphics cards for personal computers.
package cga

// EGA returns a color of the Enhanced Graphics Adapter.
//
// Parameters:
//   - index: the number of the color, from 0 to 63. The three low bits switch on the strong part of red, green and blue. The three
//     high bits switch on the weak part.
func EGA(index int) uint32 {
	color := uint32(0xFF000000)
	for component := range 3 {
		strong, weak := uint32(index>>component&1), uint32(index>>(component+3)&1)
		color |= (strong*0xAA + weak*0x55) << (8 * component)
	}
	return color
}

// Palette has the 16 colors of the Color Graphics Adapter.
var Palette = func() (palette [16]uint32) {
	const brown = 6 // The monitor shows this color with half of its green part.
	for i := range 8 {
		palette[i], palette[i+8] = EGA(i), EGA(i|0x38)
	}
	palette[brown] = 0xFFAA5500
	return palette
}()

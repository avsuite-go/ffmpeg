// Compressed textures
// Copyright (C) 2009 Benjamin Dobell, Glass Echidna
// Copyright (C) 2012 Matthäus G. "Anteru" Chajdas (http://anteru.net)
// Copyright (C) 2015 Vittorio Giovara <vittorio.giovara@gmail.com>
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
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

// Ported to Go from libavcodec/texturedsp.c and libavcodec/texturedsp_template.c in FFmpeg 9.1.

// Package texture decompresses and compresses the blocks of graphics card textures. Each block has four rows and four columns.
package texture

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
)

// Size is the number of rows and columns of a block.
const Size = 4

// Format is a type of compression.
type Format struct {
	BlockSize int // The number of bytes of a block.
	PixelSize int // The number of bytes of a pixel after the decompression.
	unpack    func(dst []byte, stride int, src []byte)
}

// These are the formats. Unless the description tells something different, a pixel has the four bytes red, green, blue and alpha.
var (
	// DXT1 has two colors for each block. The other two colors are between them, or one of them is black.
	DXT1 = newColors(8, func(p *pixels, src []byte) { p.setColors(src, false, 0xFF<<24) })
	// DXT1A is DXT1 with transparent black.
	DXT1A = newColors(8, func(p *pixels, src []byte) { p.setColors(src, false, 0) })
	// DXT2 is DXT3 for pixels that include a multiplication with alpha.
	DXT2 = newColors(16, func(p *pixels, src []byte) { p.setDirectAlpha(src); p.divideByAlpha() })
	// DXT3 has an alpha value with four bits for each pixel.
	DXT3 = newColors(16, (*pixels).setDirectAlpha)
	// DXT4 is DXT5 for pixels that include a multiplication with alpha.
	DXT4 = newColors(16, func(p *pixels, src []byte) { p.setBlockAlpha(src); p.divideByAlpha() })
	// DXT5 has two alpha values for each block, and values between them.
	DXT5 = newColors(16, (*pixels).setBlockAlpha)
	// DXT5Y has the brightness in place of alpha, and two color differences.
	DXT5Y = newColors(16, func(p *pixels, src []byte) { p.setBlockAlpha(src); p.convertDifferences(false) })
	// DXT5YS is DXT5Y with a scale for the color differences.
	DXT5YS = newColors(16, func(p *pixels, src []byte) { p.setBlockAlpha(src); p.convertDifferences(true) })
	// RGTC1U has one component, which goes to all colors.
	RGTC1U = newColors(8, func(p *pixels, src []byte) { p.setGray(src, false) })
	// RGTC1S is RGTC1U with values that have a sign.
	RGTC1S = newColors(8, func(p *pixels, src []byte) { p.setGray(src, true) })
	// RGTC2U has the two components of a normal vector.
	RGTC2U = newColors(16, func(p *pixels, src []byte) { p.setNormals(src, src[8:], false) })
	// RGTC2S is RGTC2U with values that have a sign.
	RGTC2S = newColors(16, func(p *pixels, src []byte) { p.setNormals(src, src[8:], true) })
	// DXN3DC is RGTC2U with the components in the opposite sequence.
	DXN3DC = newColors(16, func(p *pixels, src []byte) { p.setNormals(src[8:], src, false) })
	// Gray is RGTC1U for a picture with one byte in a pixel.
	Gray = &Format{8, 1, func(dst []byte, stride int, src []byte) { setComponent(dst, stride, 1, src) }}
	// Gray2A is the first component of a block with two components, for a picture with one byte in a pixel.
	Gray2A = &Format{16, 1, Gray.unpack}
	// Gray2B is the second component of such a block.
	Gray2B = &Format{16, 1, func(dst []byte, stride int, src []byte) { setComponent(dst, stride, 1, src[8:]) }}
	// Alpha is RGTC1U for the alpha values. It does not change the colors.
	Alpha = &Format{8, 4, func(dst []byte, stride int, src []byte) { setComponent(dst[3:], stride, 4, src) }}
)

// newColors returns a format that sets all bytes of a pixel.
//
// Parameters:
//   - blockSize: the number of bytes of a block.
//   - set: calculates the pixels of a block.
func newColors(blockSize int, set func(p *pixels, src []byte)) *Format {
	return &Format{blockSize, 4, func(dst []byte, stride int, src []byte) {
		var p pixels
		set(&p, src)
		for y := range Size {
			row := dst[y*stride:][:Size*4]
			for x, v := range p[y*Size:][:Size] {
				binary.LittleEndian.PutUint32(row[x*4:], v)
			}
		}
	}}
}

// Unpack decompresses all blocks of a picture.
//
// Parameters:
//   - dst: the picture. It must have space for complete blocks.
//   - stride: the number of bytes from one row to the next.
//   - src: the blocks, starting with those of the first row.
//   - columns, rows: the size of the picture in blocks.
//   - threads: the number of goroutines.
func (f *Format) Unpack(dst []byte, stride int, src []byte, columns, rows int, threads picture.Threads) {
	size := columns * f.BlockSize
	threads.Each(rows, func(y int) {
		row, blocks := dst[y*Size*stride:], src[y*size:][:size]
		for x := range columns {
			f.unpack(row[x*Size*f.PixelSize:], stride, blocks[x*f.BlockSize:][:f.BlockSize])
		}
	})
}

// UnpackBlock decompresses one block.
//
// Parameters:
//   - dst: the position of the block in the picture.
//   - stride: the number of bytes from one row to the next.
//   - src: the block.
func (f *Format) UnpackBlock(dst []byte, stride int, src []byte) { f.unpack(dst, stride, src) }

// pixels has the pixels of a block. The first component is in the low bits.
type pixels [Size * Size]uint32

// pack returns a pixel. It uses only the low eight bits of each component.
//
// Parameters:
//   - r, g, b: the colors.
func pack(r, g, b int) uint32 { return uint32(uint8(r)) | uint32(uint8(g))<<8 | uint32(uint8(b))<<16 }

// expandColor returns the components of a color with 16 bits.
//
// Parameters:
//   - c: the color.
func expandColor(c uint16) (r, g, b int) {
	r, g, b = int(c>>11)*255+16, int(c>>5&63)*255+32, int(c&31)*255+16
	return (r/32 + r) / 32, (g/64 + g) / 64, (b/32 + b) / 32
}

// setColors calculates the colors.
//
// Parameters:
//   - src: the part of the block with the colors.
//   - isFour: the block always has four colors, and the function sets alpha to zero. If not, the sequence of the two colors selects
//     this, and all colors are opaque.
//   - black: the fourth color, if there are only three.
func (p *pixels) setColors(src []byte, isFour bool, black uint32) {
	first, second := binary.LittleEndian.Uint16(src), binary.LittleEndian.Uint16(src[2:])
	r0, g0, b0 := expandColor(first)
	r1, g1, b1 := expandColor(second)
	colors := [4]uint32{pack(r0, g0, b0), pack(r1, g1, b1)}
	if isFour || first > second {
		colors[2] = pack((2*r0+r1)/3, (2*g0+g1)/3, (2*b0+b1)/3)
		colors[3] = pack((2*r1+r0)/3, (2*g1+g0)/3, (2*b1+b0)/3)
	} else {
		colors[2] = pack((r0+r1)/2, (g0+g1)/2, (b0+b1)/2)
	}
	if !isFour {
		for i := range colors {
			colors[i] |= picture.Opaque
		}
		if first <= second {
			colors[3] = black
		}
	}
	codes := binary.LittleEndian.Uint32(src[4:])
	for i := range p {
		p[i] = colors[codes&3]
		codes >>= 2
	}
}

// setDirectAlpha calculates the pixels of a block that starts with 16 alpha values.
//
// Parameters:
//   - src: the block.
func (p *pixels) setDirectAlpha(src []byte) {
	p.setColors(src[8:], true, 0)
	alpha := binary.LittleEndian.Uint64(src)
	for i := range p {
		p[i] |= uint32(alpha&15*17) << 24
		alpha >>= 4
	}
}

// setBlockAlpha calculates the pixels of a block that starts with two alpha values.
//
// Parameters:
//   - src: the block.
func (p *pixels) setBlockAlpha(src []byte) {
	p.setColors(src[8:], true, 0)
	var alpha [Size * Size]uint8
	interpolate(&alpha, src, false)
	for i, a := range alpha {
		p[i] |= uint32(a) << 24
	}
}

// interpolate calculates one component of a block. The block has two values, and the other values are between them.
//
// Parameters:
//   - dst: the component.
//   - src: the part of the block with the component.
//   - isSigned: the values have a sign.
func interpolate(dst *[Size * Size]uint8, src []byte, isSigned bool) {
	first, second := int(src[0]), int(src[1])
	if isSigned {
		first, second = first^128, second^128
	}
	values := [8]uint8{uint8(first), uint8(second), 6: 0, 7: 255}
	steps := 5
	if first > second {
		steps = 7
	}
	for i := 1; i < steps; i++ {
		values[i+1] = uint8(((steps-i)*first + i*second) / steps)
	}
	codes := binary.LittleEndian.Uint64(src) >> 16
	for i := range dst {
		dst[i] = values[codes&7]
		codes >>= 3
	}
}

// divideByAlpha reverses the multiplication of the colors with alpha.
func (p *pixels) divideByAlpha() {
	for i, v := range p {
		if a := int(v >> 24); a != 0 {
			divide := func(c uint32) int { return min(int(c&255)*255/a, 255) }
			p[i] = pack(divide(v), divide(v>>8), divide(v>>16)) | v&(0xFF<<24)
		}
	}
}

// convertDifferences converts pixels with a brightness and two color differences.
//
// Parameters:
//   - isScaled: the blue component has a scale. If not, it has the alpha value.
func (p *pixels) convertDifferences(isScaled bool) {
	for i, v := range p {
		orange, green, other, luma := int(v&255)-128, int(v>>8&255)-128, v>>16&255, int(v>>24)
		alpha := other
		if isScaled {
			scale := int(other>>3) + 1
			orange, green, alpha = orange/scale, green/scale, 255
		}
		p[i] = pack(Clip(luma+orange-green), Clip(luma+green), Clip(luma-orange-green)) | alpha<<24
	}
}

// Clip limits a component to the range from 0 to 255.
//
// Parameters:
//   - v: the component.
func Clip(v int) int { return min(max(v, 0), 255) }

// setGray gives the same value to all colors of a pixel.
//
// Parameters:
//   - src: the block.
//   - isSigned: the values have a sign.
func (p *pixels) setGray(src []byte, isSigned bool) {
	var values [Size * Size]uint8
	interpolate(&values, src, isSigned)
	for i, v := range values {
		p[i] = uint32(v)*0x010101 | picture.Opaque
	}
}

// setNormals calculates the pixels of a block with normal vectors.
//
// Parameters:
//   - red, green: the parts of the block with the two components.
//   - isSigned: the values have a sign.
func (p *pixels) setNormals(red, green []byte, isSigned bool) {
	var r, g [Size * Size]uint8
	interpolate(&r, red, isSigned)
	interpolate(&g, green, isSigned)
	for i := range p {
		p[i] = pack(int(r[i]), int(g[i]), Normal(int(r[i]), int(g[i]))) | picture.Opaque
	}
}

// Normal returns the third component of a normal vector.
//
// Parameters:
//   - x, y: the first two components.
func Normal(x, y int) int {
	square := (255*255 - x*x - y*y) / 2
	if square <= 0 {
		return 127
	}
	return int(math.RoundToEven(float64(float32(math.Sqrt(float64(square))))))
}

// setComponent writes the values of a block with one component.
//
// Parameters:
//   - dst: the position of the first value.
//   - stride: the number of bytes from one row to the next.
//   - step: the number of bytes from one value to the next.
//   - src: the block.
func setComponent(dst []byte, stride, step int, src []byte) {
	var values [Size * Size]uint8
	interpolate(&values, src, false)
	for y := range Size {
		row := dst[y*stride:]
		for x, v := range values[y*Size:][:Size] {
			row[x*step] = v
		}
	}
}

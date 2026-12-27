// IBM UltiMotion decoder
// Copyright (C) 2004 Konstantin Shishkov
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

// Ported to Go from libavcodec/ulti.c in FFmpeg 9.1.

package gamevideo

import (
	_ "embed"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// ultiCodebook has groups of four brightness values.
//
//go:embed ulticodebook.bin
var ultiCodebook []byte

// ultiGradients gives the number of the brightness value for each pixel of a block. Each table is a different direction.
var ultiGradients = [9][16]byte{
	{0, 1, 2, 3, 0, 1, 2, 3, 0, 1, 2, 3, 0, 1, 2, 3},
	{1, 2, 3, 3, 0, 1, 2, 3, 0, 1, 2, 3, 0, 0, 1, 2},
	{1, 2, 3, 3, 1, 2, 2, 3, 0, 1, 1, 2, 0, 0, 1, 2},
	{2, 3, 3, 3, 1, 2, 2, 3, 0, 1, 1, 2, 0, 0, 0, 1},
	{3, 3, 3, 3, 2, 2, 2, 2, 1, 1, 1, 1, 0, 0, 0, 0},
	{3, 3, 3, 2, 3, 2, 2, 1, 2, 1, 1, 0, 1, 0, 0, 0},
	{3, 3, 2, 2, 3, 2, 1, 1, 2, 2, 1, 0, 1, 1, 0, 0},
	{3, 3, 2, 1, 3, 2, 1, 0, 3, 2, 1, 0, 2, 1, 0, 0},
	{0, 0, 1, 1, 0, 0, 1, 1, 2, 2, 3, 3, 2, 2, 3, 3},
}

// ultiSquare is the number of the table in which each value has two rows and two columns.
const ultiSquare = 8

// ultiChromas converts a color with 4 bits.
var ultiChromas = [16]byte{
	0x60, 0x67, 0x6D, 0x73, 0x7A, 0x80, 0x86, 0x8D, 0x93, 0x99, 0xA0, 0xA6, 0xAC, 0xB3, 0xB9, 0xC0,
}

// ultiLumas converts a brightness with 6 bits.
var ultiLumas = [64]byte{
	0x10, 0x13, 0x17, 0x1A, 0x1E, 0x21, 0x25, 0x28, 0x2C, 0x2F, 0x33, 0x36, 0x3A, 0x3D, 0x41, 0x44,
	0x48, 0x4B, 0x4F, 0x52, 0x56, 0x59, 0x5C, 0x60, 0x63, 0x67, 0x6A, 0x6E, 0x71, 0x75, 0x78, 0x7C,
	0x7F, 0x83, 0x86, 0x8A, 0x8D, 0x91, 0x94, 0x98, 0x9B, 0x9F, 0xA2, 0xA5, 0xA9, 0xAC, 0xB0, 0xB3,
	0xB7, 0xBA, 0xBE, 0xC1, 0xC5, 0xC8, 0xCC, 0xCF, 0xD3, 0xD6, 0xDA, 0xDD, 0xE1, 0xE4, 0xE8, 0xEB,
}

// ultiMotion decodes the videos of IBM. A picture has blocks of 8x8 pixels, and a block has four parts.
type ultiMotion struct {
	picture.Kept
	blocks int // The number of complete blocks.
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "ulti", Name: "ultimotion", LongName: "IBM UltiMotion"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &ultiMotion{Kept: picture.NewKept(stream), blocks: (stream.Width / 8) * (stream.Height / 8)}
			if d.blocks == 0 {
				return nil, picture.Invalid("size of the picture")
			}
			d.Stream.PixelFormat = avutil.PixelFormatYUV410P
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *ultiMotion) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		escapes = 0x70 // The first of eight commands that are not blocks.
		change  = 0x70 // The type of the blocks changes.
		once    = 0x71 // Each part of the next block has a color.
		toggle  = 0x72 // The color applies to the blocks, or to their parts.
		end     = 0x73
		skip    = 0x74
	)
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	r := bitio.NewBytes(packet.Data)
	isDetailed, isOnce, hasColors := false, false, false
	for x, y, count := 0, 0, 0; count < d.blocks && y < f.Height; {
		if r.Left() < 1 {
			return nil, picture.Invalid("size of the packet")
		}
		command := r.Byte()
		if command&0xF8 != escapes {
			if !readUltiBlock(f, &r, x, y, command, isDetailed, hasColors || isOnce) {
				return nil, picture.Invalid("size of the packet")
			}
			isOnce = false
			count++
			if x += 8; x >= f.Width {
				x, y = 0, y+8
			}
			continue
		}
		switch command {
		case change:
			isDetailed = r.Byte() != 0
		case once:
			isOnce = true
		case toggle:
			hasColors = !hasColors
		case end:
			return d.Show()
		case skip:
			blocks := int(r.Byte())
			if count+blocks >= d.blocks {
				break
			}
			count += blocks
			for x += blocks * 8; x >= f.Width; y += 8 {
				x -= f.Width
			}
		}
	}
	return d.Show()
}

// readUltiBlock reads a block. It returns false if the packet is too short.
//
// Parameters:
//   - f: the picture.
//   - r: the packet.
//   - x, y: the position of the block.
//   - kinds: the types of the four parts.
//   - isDetailed: the parts have all brightness values.
//   - hasColors: each part has a color.
func readUltiBlock(f *avutil.Frame, r *bitio.Bytes, x, y int, kinds byte, isDetailed, hasColors bool) bool {
	const (
		keep  = 0
		plain = 1 // One brightness, or two that are almost equal.
		four  = 2 // Four brightness values.
	)
	chroma := byte(0)
	if !hasColors && kinds != 0 {
		chroma = r.Byte()
	}
	for i, at := range [4][2]int{{0, 0}, {0, 4}, {4, 4}, {4, 0}} {
		kind := kinds >> (6 - 2*i) & 3
		if kind == keep {
			continue
		}
		if hasColors {
			chroma = r.Byte()
		}
		b := ultiBlock{f: f, x: x + at[0], y: y + at[1], chroma: chroma}
		switch {
		case kind == plain:
			v := r.Byte()
			luma := v & 0x3F
			angle := [4]byte{0, 2, 6, 12}[v>>6]
			second := luma
			if angle != 0 {
				second = min(luma+1, 0x3F)
			}
			b.gradient([4]byte{luma, luma, second, second}, angle)
		case kind == four && isDetailed:
			b.paint(sixBitValues(r), &ultiGradients[ultiSquare])
		case kind == four:
			v := r.Big16()
			b.gradient([4]byte(ultiCodebook[v&0xFFF<<2:]), byte(v>>12))
		case isDetailed:
			if r.Left() < 12 {
				return false
			}
			for row := range 4 {
				b.paintRow(row, sixBitValues(r))
			}
		default:
			if r.Left() < 4 {
				return false
			}
			mask := r.Big16()
			if mask&0x8000 != 0 {
				b.gradient([4]byte{byte(mask >> 6 & 0x3F), byte(mask & 0x3F), r.Byte() & 0x3F, r.Byte() & 0x3F}, byte(mask>>12&7))
				continue
			}
			lumas := [2]byte{r.Byte() & 0x3F, r.Byte() & 0x3F}
			for row := range 4 {
				var values [4]byte
				for column := range values {
					values[column] = lumas[mask>>(15-4*row-column)&1]
				}
				b.paintRow(row, values)
			}
		}
	}
	return true
}

// sixBitValues reads four values with 6 bits.
//
// Parameters:
//   - r: the packet.
func sixBitValues(r *bitio.Bytes) [4]byte {
	v := r.Big24()
	return [4]byte{byte(v >> 18), byte(v >> 12 & 0x3F), byte(v >> 6 & 0x3F), byte(v & 0x3F)}
}

// ultiBlock is a part of a block, with 4x4 pixels.
type ultiBlock struct {
	f      *avutil.Frame
	x, y   int
	chroma byte // The two colors.
}

// gradient paints a gradient.
//
// Parameters:
//   - lumas: the brightness values.
//   - angle: the direction. The bit with the value 8 reverses the sequence of the values.
func (b *ultiBlock) gradient(lumas [4]byte, angle byte) {
	if angle&8 != 0 {
		lumas = [4]byte{lumas[3], lumas[2], lumas[1], lumas[0]}
	}
	b.paint(lumas, &ultiGradients[angle&7])
}

// paint paints all pixels.
//
// Parameters:
//   - lumas: the brightness values.
//   - pattern: the number of the brightness value for each pixel.
func (b *ultiBlock) paint(lumas [4]byte, pattern *[16]byte) {
	for row := range 4 {
		p := pattern[4*row:][:4]
		b.paintRow(row, [4]byte{lumas[p[0]&3], lumas[p[1]&3], lumas[p[2]&3], lumas[p[3]&3]})
	}
}

// paintRow paints one row. The first row also sets the color.
//
// Parameters:
//   - row: the number of the row.
//   - lumas: the brightness of the pixels.
func (b *ultiBlock) paintRow(row int, lumas [4]byte) {
	if b.x >= b.f.Width || b.y+row >= b.f.Height {
		return
	}
	dst := picture.Row(b.f, 0, b.y+row)[b.x:][:4]
	for i, luma := range lumas {
		dst[i] = ultiLumas[luma&0x3F]
	}
	if row == 0 {
		picture.Row(b.f, 1, b.y/4)[b.x/4] = ultiChromas[b.chroma>>4]
		picture.Row(b.f, 2, b.y/4)[b.x/4] = ultiChromas[b.chroma&15]
	}
}

// CD Graphics decoder
// Copyright (c) 2009 Michael Tison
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

// Ported to Go from libavcodec/cdgraphics.c in FFmpeg 9.1.

package animation

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// These are the sizes in a picture of a karaoke disc.
const (
	cdgWidth        = 300
	cdgHeight       = 216
	cdgBorderWidth  = 6
	cdgBorderHeight = 12
	cdgTileWidth    = 6
	cdgTileHeight   = 12
)

// cdGraphics decodes the pictures of karaoke discs. A packet has one instruction.
type cdGraphics struct {
	picture.Kept
	scrollX, scrollY int       // The position of the tiles.
	alpha            [16]uint8 // The alpha value for each color of the next palettes.
}

func init() {
	picture.Register(avcodec.Descriptor{Name: "cdgraphics", LongName: "CD Graphics video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &cdGraphics{Kept: picture.NewKept(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatPAL8
			for i := range d.alpha {
				d.alpha[i] = 0xFF
			}
			return d, d.SetSize(cdgWidth, cdgHeight)
		})
}

// ReadPicture implements [picture.Reader].
func (d *cdGraphics) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize, smallest = 8, 6
		graphics, mask       = 9, 0x3F // The command for graphics, and the bits of each byte that have a function.
		// These are the instructions.
		clearMemory = 1
		clearBorder = 2
		drawTile    = 6
		scroll      = 20
		scrollRound = 24
		transparent = 28
		lowColors   = 30
		highColors  = 31
		changeTile  = 38
	)
	var data [16]byte
	size := len(packet.Data)
	if size < smallest || size > headerSize+len(data) {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	copy(data[:], packet.Data[4:])
	if packet.Data[0]&mask != graphics {
		return nil, nil
	}
	instruction, isComplete := packet.Data[1]&mask, true
	switch instruction {
	case clearMemory:
		if data[1]&15 == 0 {
			fillArea(f, 0, 0, cdgWidth, cdgHeight, data[0]&15)
		}
	case clearBorder:
		if data[1]&15 == 0 {
			fillArea(f, 0, 0, cdgWidth, cdgBorderHeight, data[0]&15)
			fillArea(f, 0, cdgHeight-cdgBorderHeight, cdgWidth, cdgBorderHeight, data[0]&15)
			fillArea(f, 0, 0, cdgBorderWidth, cdgHeight, data[0]&15)
			fillArea(f, cdgWidth-cdgBorderWidth, 0, cdgBorderWidth, cdgHeight, data[0]&15)
		}
	case lowColors, highColors:
		if isComplete = size == headerSize+len(data); isComplete {
			d.readColors(f, &data, int(instruction-lowColors)*8)
		}
	case drawTile, changeTile:
		if isComplete = size == headerSize+len(data); isComplete && !d.readTile(f, &data, instruction == changeTile) {
			return nil, picture.Invalid("position of a tile")
		}
	case scroll, scrollRound:
		if isComplete = size >= headerSize+3; isComplete {
			d.scroll(f, &data, instruction == scrollRound)
		}
	case transparent:
		for i := range d.alpha {
			d.alpha[i] = 255 - data[i]&mask<<2
		}
	}
	if !isComplete {
		return nil, picture.Invalid("size of the packet")
	}
	return d.Show()
}

// fillArea sets the pixels of a rectangle.
//
// Parameters:
//   - f: the picture, with one byte in a pixel.
//   - x, y: the position.
//   - width, height: the size.
//   - color: the color.
func fillArea(f *avutil.Frame, x, y, width, height int, color byte) {
	for i := range height {
		row := picture.Row(f, 0, y+i)[x:][:width]
		for j := range row {
			row[j] = color
		}
	}
}

// readColors changes 8 colors of the palette.
//
// Parameters:
//   - f: the picture.
//   - data: the data of the instruction.
//   - first: the number of the first color.
func (d *cdGraphics) readColors(f *avutil.Frame, data *[16]byte, first int) {
	palette := picture.Palette(f)[first:]
	for i := range 8 {
		color := uint32(data[2*i])<<6 + uint32(data[2*i+1]&0x3F)
		palette[i] = shortColor(color) | uint32(d.alpha[first+i])<<24
	}
}

// readTile draws a tile with two colors. It returns false if the tile is not in the picture.
//
// Parameters:
//   - f: the picture.
//   - data: the data of the instruction.
//   - isChange: the instruction inverts bits of the pixels. If not, it replaces the pixels.
func (d *cdGraphics) readTile(f *avutil.Frame, data *[16]byte, isChange bool) bool {
	x, y := int(data[3]&0x3F)*cdgTileWidth+d.scrollX, int(data[2]&0x1F)*cdgTileHeight+d.scrollY
	if x > cdgWidth-cdgTileWidth || y > cdgHeight-cdgTileHeight {
		return false
	}
	colors := [2]byte{data[0] & 15, data[1] & 15}
	for i, line := range data[4:] {
		row := picture.Row(f, 0, y+i)[x:][:cdgTileWidth]
		for j := range row {
			color := colors[line>>(5-j)&1]
			if isChange {
				color ^= row[j]
			}
			row[j] = color
		}
	}
	return true
}

// scroll moves the picture.
//
// Parameters:
//   - f: the picture.
//   - data: the data of the instruction.
//   - isRound: the pixels that go out of the picture come in again on the opposite side. If not, the new pixels have one color.
func (d *cdGraphics) scroll(f *avutil.Frame, data *[16]byte, isRound bool) {
	x, y := min(int(data[1]&7), cdgBorderWidth-1), min(int(data[2]&15), cdgBorderHeight-1)
	moveX, moveY := x-d.scrollX, d.scrollY-y
	d.scrollX, d.scrollY = x, y
	// The two commands also move the picture by a complete tile.
	moveX += [4]int{0, cdgTileWidth, -cdgTileWidth, 0}[data[1]>>4&3]
	moveY += [4]int{0, cdgTileHeight, -cdgTileHeight, 0}[data[2]>>4&3]
	if moveX == 0 && moveY == 0 {
		return
	}
	old := make([]byte, cdgWidth*cdgHeight)
	for i := range cdgHeight {
		copy(old[i*cdgWidth:][:cdgWidth], picture.Row(f, 0, i))
	}
	// copyArea copies a rectangle from the old picture.
	copyArea := func(toX, toY, fromX, fromY, width, height int) {
		for i := range height {
			copy(picture.Row(f, 0, toY+i)[toX:][:width], old[(fromY+i)*cdgWidth+fromX:])
		}
	}
	copyArea(max(moveX, 0), max(moveY, 0), max(-moveX, 0), max(-moveY, 0), cdgWidth-abs(moveX), cdgHeight-abs(moveY))
	// The function first makes the new rows and then the new columns. The corners thus come from the columns.
	newX, oldX := 0, cdgWidth-moveX
	if moveX < 0 {
		newX, oldX = cdgWidth+moveX, 0
	}
	newY, oldY := 0, cdgHeight-moveY
	if moveY < 0 {
		newY, oldY = cdgHeight+moveY, 0
	}
	if isRound {
		copyArea(0, newY, 0, oldY, cdgWidth, abs(moveY))
		copyArea(newX, 0, oldX, 0, abs(moveX), cdgHeight)
	} else {
		fillArea(f, 0, newY, cdgWidth, abs(moveY), data[0]&15)
		fillArea(f, newX, 0, abs(moveX), cdgHeight, data[0]&15)
	}
}

// abs returns the absolute value.
//
// Parameters:
//   - v: the value.
func abs(v int) int { return max(v, -v) }

// Wing Commander III video decoder
// Copyright (C) 2003 The FFmpeg project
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

// Ported to Go from libavcodec/xan.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// xanGamma is the correction of the brightness for the first 64 values. The other values give almost the same result after they rotate
// to the left by two bits. The table has the values of the game.
var xanGamma = [256]byte{
	0x00, 0x09, 0x10, 0x16, 0x1C, 0x21, 0x27, 0x2C, 0x31, 0x35, 0x3A, 0x3F, 0x43, 0x48, 0x4C, 0x50,
	0x54, 0x59, 0x5D, 0x61, 0x65, 0x69, 0x6D, 0x71, 0x75, 0x79, 0x7D, 0x80, 0x84, 0x88, 0x8C, 0x8F,
	0x93, 0x97, 0x9A, 0x9E, 0xA2, 0xA5, 0xA9, 0xAC, 0xB0, 0xB3, 0xB7, 0xBA, 0xBE, 0xC1, 0xC5, 0xC8,
	0xCB, 0xCF, 0xD2, 0xD5, 0xD9, 0xDC, 0xDF, 0xE3, 0xE6, 0xE9, 0xED, 0xF0, 0xF3, 0xF6, 0xFA, 0xFD,
	0x03, 0x0B, 0x12, 0x18, 0x1D, 0x23, 0x28, 0x2D, 0x32, 0x36, 0x3B, 0x40, 0x44, 0x49, 0x4D, 0x51,
	0x56, 0x5A, 0x5E, 0x62, 0x66, 0x6A, 0x6E, 0x72, 0x76, 0x7A, 0x7D, 0x81, 0x85, 0x89, 0x8D, 0x90,
	0x94, 0x98, 0x9B, 0x9F, 0xA2, 0xA6, 0xAA, 0xAD, 0xB1, 0xB4, 0xB8, 0xBB, 0xBF, 0xC2, 0xC5, 0xC9,
	0xCC, 0xD0, 0xD3, 0xD6, 0xDA, 0xDD, 0xE0, 0xE4, 0xE7, 0xEA, 0xED, 0xF1, 0xF4, 0xF7, 0xFA, 0xFD,
	0x05, 0x0D, 0x13, 0x19, 0x1F, 0x24, 0x29, 0x2E, 0x33, 0x38, 0x3C, 0x41, 0x45, 0x4A, 0x4E, 0x52,
	0x57, 0x5B, 0x5F, 0x63, 0x67, 0x6B, 0x6F, 0x73, 0x77, 0x7B, 0x7E, 0x82, 0x86, 0x8A, 0x8D, 0x91,
	0x95, 0x99, 0x9C, 0xA0, 0xA3, 0xA7, 0xAA, 0xAE, 0xB2, 0xB5, 0xB9, 0xBC, 0xBF, 0xC3, 0xC6, 0xCA,
	0xCD, 0xD0, 0xD4, 0xD7, 0xDA, 0xDE, 0xE1, 0xE4, 0xE8, 0xEB, 0xEE, 0xF1, 0xF5, 0xF8, 0xFB, 0xFD,
	0x07, 0x0E, 0x15, 0x1A, 0x20, 0x25, 0x2A, 0x2F, 0x34, 0x39, 0x3D, 0x42, 0x46, 0x4B, 0x4F, 0x53,
	0x58, 0x5C, 0x60, 0x64, 0x68, 0x6C, 0x70, 0x74, 0x78, 0x7C, 0x7F, 0x83, 0x87, 0x8B, 0x8E, 0x92,
	0x96, 0x99, 0x9D, 0xA1, 0xA4, 0xA8, 0xAB, 0xAF, 0xB2, 0xB6, 0xB9, 0xBD, 0xC0, 0xC4, 0xC7, 0xCB,
	0xCE, 0xD1, 0xD5, 0xD8, 0xDB, 0xDF, 0xE2, 0xE5, 0xE9, 0xEC, 0xEF, 0xF2, 0xF6, 0xF9, 0xFC, 0xFD,
}

// xan decodes the videos of the game "Wing Commander III". The file has all palettes, and a packet selects one of them.
type xan struct {
	screen
	last     []byte // The pixels of the last picture, or nil.
	palettes [][256]uint32
	current  int    // The number of the current palette.
	commands []byte // The commands after the decompression.
	colors   []byte // The pixels after the decompression.
}

func init() {
	register("xan_wc3", "xan_wc3", "Wing Commander III / Xan", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		d := &xan{screen: newScreen(stream)}
		d.commands, d.colors = make([]byte, len(d.pixels)), make([]byte, len(d.pixels))
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *xan) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		newPalette = "PALT"
		setPalette = "SHOT"
		pixels     = "VGA "
	)
	r := bitio.NewBytes(packet.Data)
	for tag := ""; r.Left() > 8 && tag != pixels; {
		tag = string(r.Next(4))
		size := int(int32(r.Big32()))
		if size < 0 {
			return nil, picture.Invalid("size of a chunk")
		}
		size = min(size, r.Left())
		switch tag {
		case newPalette:
			if size < 3*256 || len(d.palettes) >= 256 {
				return nil, picture.Invalid("size of the palette")
			}
			var palette [256]uint32
			for i := range palette {
				for range 3 {
					palette[i] = palette[i]<<8 | uint32(xanGamma[r.Byte()])
				}
				palette[i] |= picture.Opaque
			}
			d.palettes = append(d.palettes, palette)
		case setPalette:
			if size < 4 {
				return nil, picture.Invalid("size of a chunk")
			}
			if number := int(r.Little32()); number < len(d.palettes) {
				d.current = number
			}
		case pixels:
		default:
			r.Skip(size)
		}
	}
	if len(d.palettes) == 0 {
		return nil, picture.Invalid("palette")
	}
	if r.Left() < 9 {
		return nil, picture.Invalid("size of the packet")
	}
	d.palette = d.palettes[d.current]
	clear(d.pixels)
	if !d.readPixels(r.Rest()) {
		return nil, picture.Invalid("data of the picture")
	}
	f, err := d.show()
	if err != nil {
		return nil, err
	}
	if d.last == nil {
		d.last = make([]byte, len(d.pixels))
	}
	d.pixels, d.last = d.last, d.pixels
	return f, nil
}

// readPixels reads the picture. It returns false if the data is not correct.
//
// Parameters:
//   - data: the data. It has four parts: the commands, large sizes, vectors and pixels.
func (d *xan) readPixels(data []byte) bool {
	const (
		change      = 0  // The meaning of the next run changes.
		firstVector = 12 // This command and the ones after it have a vector.
		isPacked    = 2  // The pixels are compressed.
	)
	var parts [4]bitio.Bytes
	for i := range parts {
		at := int(binary.LittleEndian.Uint16(data[2*i:]))
		if at >= len(data) {
			return false
		}
		parts[i] = bitio.NewBytes(data[at:])
	}
	codes, sizes, vectors, colors := parts[0], &parts[1], &parts[2], parts[3]
	count, isCorrect := readXanCodes(d.commands, codes.Rest())
	if !isCorrect {
		return false
	}
	if colors.Byte() == isPacked {
		size, _ := unpackXan(d.colors, &colors, true)
		colors = bitio.NewBytes(d.colors[:size])
	}
	at, isKept := 0, false
	for _, command := range d.commands[:count] {
		if at == len(d.pixels) {
			break
		}
		if command == change {
			isKept = !isKept
			continue
		}
		size := 0
		switch {
		case command < 9:
			size = int(command)
		case command >= firstVector && command < 19:
			size = int(command) - 10
		case command == 9, command == 19:
			if sizes.Left() < 1 {
				return false
			}
			size = int(sizes.Byte())
		case command == 10, command == 20:
			if sizes.Left() < 2 {
				return false
			}
			size = int(sizes.Big16())
		case command == 11, command == 21:
			if sizes.Left() < 3 {
				return false
			}
			size = int(sizes.Big24())
		}
		if size > len(d.pixels)-at {
			break
		}
		if command >= firstVector {
			if vectors.Left() == 0 {
				return false
			}
			vector := int8(vectors.Byte())
			d.copyRun(at, size, int(vector>>4), int(vector<<4>>4))
			isKept = false
		} else if isKept = !isKept; isKept {
			d.copyRun(at, size, 0, 0)
		} else {
			if colors.Left() < size {
				break
			}
			colors.Read(d.pixels[at : at+size])
		}
		at += size
	}
	return true
}

// copyRun copies pixels from the last picture. If there is no last picture, the pixels come from the current one.
//
// Parameters:
//   - at: the position.
//   - count: the number of pixels.
//   - moveX, moveY: the vector.
func (d *xan) copyRun(at, count, moveX, moveY int) {
	width := d.Stream.Width
	x, y := at%width+moveX, at/width+moveY
	if x < 0 || x >= width || y < 0 || y >= d.Stream.Height {
		return
	}
	src := d.last
	if src == nil {
		if src = d.pixels; abs(moveY*width+moveX) < count {
			return // The two parts overlap.
		}
	}
	copy(d.pixels[at:at+count], src[y*width+x:])
}

// readXanCodes decompresses the commands. They have Huffman codes. It returns the number of commands, and false if the data is not
// correct.
//
// Parameters:
//   - dst: the commands.
//   - data: the number of nodes in the tree, the tree and the codes.
func readXanCodes(dst, data []byte) (int, bool) {
	const end = 0x16 // The values below this one are commands.
	nodes := int(data[0])
	tree := data[1:]
	if len(tree) < 2*nodes {
		return 0, false
	}
	bits := bitio.NewLittleReader(tree[2*nodes:])
	left := 8 * (len(tree) - 2*nodes)
	root := byte(nodes + end)
	for at, node := 0, root; node != end; {
		if left == 0 {
			return 0, false
		}
		left--
		child := int(node) - end - 1 + int(bits.Bits(1))*nodes
		if child < 0 || child >= 2*nodes {
			return 0, false
		}
		if node = tree[child]; node < end {
			if at == len(dst) {
				return at, true
			}
			dst[at], node = node, root
			at++
		} else if node == end {
			return at, true
		}
	}
	return 0, true
}

// xanCommand is a command of the compression: some new bytes, and then a copy of earlier bytes.
type xanCommand struct {
	size      int  // The number of new bytes.
	back      int  // The distance to the bytes for the copy, or 0.
	count     int  // The number of bytes in the copy.
	isLong    bool // The command has the longest form.
	isEnd     bool // The command is at the end of the data.
	isCorrect bool // The data has all bytes of the command.
}

// readXanCommand reads a command.
//
// Parameters:
//   - r: the data.
func readXanCommand(r *bitio.Bytes) xanCommand {
	const (
		firstPlain = 0xE0 // This command and the ones after it have no copy.
		firstEnd   = 0xFC // This command and the ones after it are at the end.
	)
	command := int(r.Byte())
	c := xanCommand{size: command & 3, isCorrect: true}
	switch {
	case command >= firstEnd:
		c.isEnd = true
	case command >= firstPlain:
		c.size = command&0x1F<<2 + 4
	case command >= 0xC0:
		c.isLong, c.isCorrect = true, r.Left() >= 3
		c.back = command&0x10<<12 + int(r.Big16()) + 1
		c.count = command&0x0C<<6 + int(r.Byte()) + 5
	case command >= 0x80:
		c.isCorrect = r.Left() >= 2
		c.size = int(r.PeekByte() >> 6)
		c.back = int(r.Big16())&0x3FFF + 1
		c.count = command&0x3F + 4
	default:
		c.isCorrect = r.Left() >= 1
		c.back = command&0x60<<3 + int(r.Byte()) + 1
		c.count = command&0x1C>>2 + 3
	}
	return c
}

// unpackXan decompresses data with copies of earlier bytes. It returns the number of bytes in the result, and false if it did not find
// the end of the data.
//
// Parameters:
//   - dst: the result.
//   - r: the data.
//   - isStrict: a command must have all its bytes.
func unpackXan(dst []byte, r *bitio.Bytes, isStrict bool) (int, bool) {
	at := 0
	for at < len(dst) {
		if r.Left() == 0 {
			return at, false
		}
		c := readXanCommand(r)
		if len(dst)-at < c.size+c.count {
			// A long copy that does not fit is the end in the C version.
			return at, c.isLong
		}
		if at+c.size < c.back || isStrict && r.Left() < c.size {
			return at, false
		}
		r.Read(dst[at : at+c.size])
		at += c.size
		if c.isEnd {
			break
		}
		repeat(dst, at, c.back, c.count)
		at += c.count
	}
	return at, true
}

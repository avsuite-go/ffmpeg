// VMware screen codec decoder
// Copyright (c) 2006 Konstantin Shishkov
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

// Ported to Go from libavcodec/vmnc.c in FFmpeg 9.1.

package screen

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// The types of the rectangles in a VMware picture. The names of the other types are the texts WMVd to WMVj.
const (
	vmwareRaw    = 0
	vmwareTiles  = 5
	vmwareCursor = 'W'<<24 | 'M'<<16 | 'V'<<8 | 'd'
)

// vmware decodes the pictures of the VMware screen recorder. They use the protocol RFB of the program VNC.
type vmware struct {
	picture.Kept
	depth       int // The number of bytes in a pixel.
	order       int // 1 if the first byte of a pixel in the packet is the high one.
	x, y        int // The position of the cursor.
	hotX, hotY  int // The point in the cursor that shows the position.
	width       int // The size of the cursor.
	height      int
	keep, flip  []byte // For each pixel of the cursor: the bits of the screen that stay, and the bits that change.
	covered     []byte // The pixels below the cursor.
	hasCursor   bool   // The cursor is in the last picture.
	bitio.Bytes        // The packet.
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "vmnc", Name: "vmnc", LongName: "VMware Screen Codec / VMware Video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &vmware{Kept: picture.NewKept(stream)}
			switch stream.BitsPerCodedSample {
			case 8:
				d.depth, d.Stream.PixelFormat = 1, avutil.PixelFormatPAL8
			case 16:
				d.depth, d.Stream.PixelFormat = 2, avutil.PixelFormatRGB555LE
			case 24, 32: // Some programs write 24, but the pixels have 32 bits.
				d.depth, d.Stream.PixelFormat = 4, avutil.PixelFormatBGR0
			default:
				return nil, picture.Unsupported("number of bits")
			}
			return d, nil
		})
}

// pixel reads a pixel, and returns its bytes in the order of the picture.
func (d *vmware) pixel() uint32 {
	switch 2*d.depth + d.order {
	case 2, 3:
		return uint32(d.Byte())
	case 4:
		return uint32(d.Little16())
	case 5:
		return uint32(d.Big16())
	case 8:
		return d.Little32()
	case 9:
		return d.Big32()
	}
	return 0
}

// put writes a pixel.
//
// Parameters:
//   - dst: the memory of the pixel.
//   - v: the pixel.
func (d *vmware) put(dst []byte, v uint32) {
	for i := range dst[:d.depth] {
		dst[i] = byte(v >> (8 * i))
	}
}

// readPixels reads a rectangle of pixels.
//
// Parameters:
//   - dst: the pixels.
//   - stride: the distance between two rows.
//   - width, height: the size of the rectangle.
func (d *vmware) readPixels(dst []byte, stride, width, height int) {
	for y := range height {
		row := dst[y*stride:]
		if d.order == 0 && len(d.Rest()) >= width*d.depth {
			copy(row, d.Next(width*d.depth))
			continue
		}
		for x := range width {
			d.put(row[x*d.depth:], d.pixel())
		}
	}
}

// fill fills a rectangle with one color.
//
// Parameters:
//   - dst, stride, width, height: refer to readPixels.
//   - color: the color.
func (d *vmware) fill(dst []byte, stride, width, height int, color uint32) {
	var pixel [4]byte
	d.put(pixel[:], color)
	for y := range height {
		picture.Repeat(dst[y*stride:][:width*d.depth], pixel[:d.depth])
	}
}

// ReadPicture implements [picture.Reader].
func (d *vmware) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const headerSize = 12 // The header of a rectangle.
	d.Bytes = bitio.NewBytes(packet.Data)
	d.Skip(2)
	count := int(d.Big16())
	if count*headerSize > d.Left() {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	f.Key, f.Picture = false, avutil.PictureP
	d.removeCursor(f)
	for range count {
		if d.Left() < headerSize {
			return nil, picture.Invalid("size of the packet")
		}
		x, y, width, height := int(d.Big16()), int(d.Big16()), int(d.Big16()), int(d.Big16())
		kind := d.Big32()
		if x+width > f.Width || y+height > f.Height {
			return nil, picture.Invalid("size of a rectangle")
		}
		isKnown, err := d.readRectangle(f, kind, x, y, width, height)
		if err != nil {
			return nil, err
		}
		if !isKnown {
			break
		}
	}
	d.drawCursor(f)
	return d.Show()
}

// readRectangle reads a rectangle, or a command. The result is false if the type is not known.
//
// Parameters:
//   - f: the picture.
//   - kind: the type.
//   - x, y, width, height: the position and the size.
func (d *vmware) readRectangle(f *avutil.Frame, kind uint32, x, y, width, height int) (isKnown bool, err error) {
	const formatSize = 13 // The other data of the pixel format.
	stride := f.Linesize[0]
	switch kind {
	case vmwareRaw:
		if d.Left() < width*height*d.depth {
			return true, picture.Invalid("size of the packet")
		}
		d.readPixels(f.Data[0][y*stride+x*d.depth:], stride, width, height)
	case vmwareTiles:
		return true, d.readTiles(f.Data[0][y*stride+x*d.depth:], stride, width, height)
	case vmwareCursor:
		size := width * height * d.depth
		if d.Left() < 2+2*size {
			return true, picture.Invalid("size of the packet")
		}
		d.Skip(2)
		d.width, d.height, d.hotX, d.hotY = width, height, x, y
		if x > width || y > height {
			d.hotX, d.hotY = 0, 0
		}
		d.keep, d.flip, d.covered = make([]byte, size), make([]byte, size), make([]byte, size)
		d.readPixels(d.keep, width*d.depth, width, height)
		d.readPixels(d.flip, width*d.depth, width, height)
	case vmwareCursor + 1, vmwareCursor + 6: // Not known.
		d.Skip(2)
	case vmwareCursor + 2: // The new position of the cursor.
		d.x, d.y = x-d.hotX, y-d.hotY
	case vmwareCursor + 3:
		d.Skip(10)
	case vmwareCursor + 4:
		d.Skip(4)
	case vmwareCursor + 5: // The start of the connection, with the pixel format.
		f.Key, f.Picture = true, avutil.PictureI
		d.Skip(2)
		if d.order = int(d.Byte()); d.order > 1 {
			return true, picture.Invalid("order of the bytes")
		}
		d.Skip(formatSize)
	default:
		return false, nil
	}
	return true, nil
}

// readTiles reads a rectangle that has tiles with 16x16 pixels. A tile has a background and some smaller rectangles.
//
// Parameters:
//   - dst, stride, width, height: refer to readPixels.
func (d *vmware) readTiles(dst []byte, stride, width, height int) error {
	const (
		tileSize = 16

		// The flags of a tile.
		raw           = 1
		hasBackground = 2
		hasForeground = 4
		hasParts      = 8
		hasColors     = 16 // Each part has its color.
	)
	background, foreground := uint32(0), uint32(0)
	for y := 0; y < height; y += tileSize {
		rows := min(height-y, tileSize)
		for x := 0; x < width; x += tileSize {
			tile, columns := dst[y*stride+x*d.depth:], min(width-x, tileSize)
			if d.Left() <= 0 {
				return picture.Invalid("size of the packet")
			}
			flags := d.Byte()
			if flags&raw != 0 {
				if d.Left() < columns*rows*d.depth {
					return picture.Invalid("size of the packet")
				}
				d.readPixels(tile, stride, columns, rows)
				continue
			}
			if flags&hasBackground != 0 {
				background = d.pixel()
			}
			if flags&hasForeground != 0 {
				foreground = d.pixel()
			}
			parts, partSize := 0, 2
			if flags&hasParts != 0 {
				parts = int(d.Byte())
			}
			if flags&hasColors != 0 {
				partSize += d.depth
			}
			d.fill(tile, stride, columns, rows, background)
			if d.Left() < parts*partSize {
				return picture.Invalid("size of the packet")
			}
			for range parts {
				if flags&hasColors != 0 {
					foreground = d.pixel()
				}
				position, size := int(d.Byte()), int(d.Byte())
				left, top, partWidth, partHeight := position>>4, position&15, size>>4+1, size&15+1
				if left+partWidth > width-x || top+partHeight > height-y {
					return picture.Invalid("size of a rectangle")
				}
				d.fill(tile[top*stride+left*d.depth:], stride, partWidth, partHeight, foreground)
			}
		}
	}
	return nil
}

// eachCursorRow calls a function for each visible row of the cursor.
//
// Parameters:
//   - f: the picture.
//   - visit: gets the pixels of the picture and the number of the row. All rows start at the first visible column.
func (d *vmware) eachCursorRow(f *avutil.Frame, visit func(pixels []byte, row int)) {
	x, y := max(d.x, 0), max(d.y, 0)
	width, height := min(d.x+d.width, f.Width)-x, min(d.y+d.height, f.Height)-y
	if width <= 0 {
		return
	}
	for row := range height {
		visit(f.Data[0][(y+row)*f.Linesize[0]+x*d.depth:][:width*d.depth], row)
	}
}

// removeCursor writes the pixels that the cursor covers in the last picture.
//
// Parameters:
//   - f: the picture.
func (d *vmware) removeCursor(f *avutil.Frame) {
	if !d.hasCursor {
		return
	}
	d.eachCursorRow(f, func(pixels []byte, row int) { copy(pixels, d.covered[row*d.width*d.depth:]) })
	d.hasCursor = false
}

// drawCursor writes the cursor and keeps the pixels below it. If a part of the cursor is to the left of the picture or above it, the
// visible part is the first part, as in the C version.
//
// Parameters:
//   - f: the picture.
func (d *vmware) drawCursor(f *avutil.Frame) {
	d.eachCursorRow(f, func(pixels []byte, row int) {
		at := row * d.width * d.depth
		copy(d.covered[at:], pixels)
		for i := range pixels {
			pixels[i] = pixels[i]&d.keep[at+i] ^ d.flip[at+i]
		}
		d.hasCursor = true
	})
}

// Motion Pixels video decoder
// Copyright (c) 2008 Gregory Montoir (cyx@users.sourceforge.net)
// Copyright (c) 2009 Reimar Döffinger <Reimar.Doeffinger@gmx.de>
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

// Ported to Go from libavcodec/motionpixels.c and libavcodec/motionpixels_tablegen.h in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"
	"math/bits"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// mpColor is a color with 5 bits for the brightness, and with two signed color differences.
type mpColor struct{ y, v, u int8 }

// rgb converts the color to a pixel with 5 bits for each component. It returns the components before the conversion to one number.
func (c mpColor) rgb() (r, g, b int) {
	y, v, u := int(c.y), int(c.v), int(c.u)
	return (1000*y + 701*v) / 1000, (1000*y - 357*v - 172*u) / 1000, (1000*y + 886*u) / 1000
}

// pixel converts the color to a pixel. Values that are too large or too small change to the nearest correct value.
func (c mpColor) pixel() uint16 {
	r, g, b := c.rgb()
	return uint16(clip5(r)<<10 | clip5(g)<<5 | clip5(b))
}

// clip5 limits a value to 5 bits.
//
// Parameters:
//   - v: the value.
func clip5(v int) int { return min(max(v, 0), 31) }

// mpColors returns the table that converts a pixel to a color.
var mpColors = sync.OnceValue(func() *[1 << 15]mpColor {
	table, none := new([1 << 15]mpColor), mpColor{}
	for y := range 32 {
		for v := -31; v <= 31; v++ {
			for u := -31; u <= 31; u++ {
				c := mpColor{int8(y), int8(v), int8(u)}
				r, g, b := c.rgb()
				if r|g|b >= 0 && r < 32 && g < 32 && b < 32 && table[r<<10|g<<5|b] == none {
					table[r<<10|g<<5|b] = c
				}
			}
		}
	}
	// The pixels that no color gives get the color of a neighbor.
	for first := 0; first < len(table); first += 32 {
		row := table[first:][:32]
		for i := range 31 {
			for j := 31; j > i; j-- {
				if row[j] == none {
					row[j] = row[j-1]
				}
			}
			for j := range 31 - i {
				if row[j] == none {
					row[j] = row[j+1]
				}
			}
		}
	}
	return table
})

// motionPixels decodes the videos of games from Sirius Publishing. A packet has rectangles that do not change or that have one color.
// The other pixels are differences from the pixel on the left.
type motionPixels struct {
	picture.Kept
	changes  []byte    // The width of the rectangle that starts at a pixel, or 0. There are complete blocks of 4 rows.
	columns  []mpColor // The colors of the first column.
	blocks   []mpColor // The colors of the blocks with 4x4 pixels.
	gradient [3]int    // The factor for the next difference of each component.
	bits     bitio.Reader
	deltas   *bitio.VLC // The codes of the differences, or nil if there is only one difference.
	delta    int        // The only difference.
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "motionpixels", Name: "motionpixels", LongName: "Motion Pixels video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
				return nil, err
			}
			if len(stream.Extradata) < 2 {
				return nil, picture.Invalid("size of the header")
			}
			d := &motionPixels{Kept: picture.NewKept(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatRGB555LE
			rows := (stream.Height + 3) / 4
			d.changes, d.columns = make([]byte, stream.Width*rows*4), make([]mpColor, stream.Height)
			d.blocks = make([]mpColor, (stream.Width+3)/4*rows)
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *motionPixels) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	// The data has words of 32 bits, little-endian. The other bytes at the end stay as they are.
	data := append([]byte(nil), packet.Data...)
	for i := 0; i+4 <= len(data); i += 4 {
		binary.BigEndian.PutUint32(data[i:], binary.LittleEndian.Uint32(data[i:]))
	}
	d.bits = bitio.NewReader(data)
	if d.readHeader(f) {
		d.readPixels(f)
	}
	return d.Show()
}

// pixels returns a row of the picture.
//
// Parameters:
//   - f: the picture.
//   - y: the number of the row.
func (d *motionPixels) pixels(f *avutil.Frame, y int) []uint16 {
	return avutil.View[uint16](picture.Row(f, 0, y))[:f.Width]
}

// readHeader reads the rectangles and the codes. It returns false if there are no more data for the picture.
//
// Parameters:
//   - f: the picture.
func (d *motionPixels) readHeader(f *avutil.Frame) bool {
	const (
		hasUnchanged = 2 // The packets have rectangles that do not change.
		shortHeader  = 5
	)
	clear(d.changes)
	header := d.Stream.Extradata
	for i := range 2 {
		if i == 0 && header[1]&hasUnchanged == 0 {
			continue
		}
		large, small := int(d.bits.Bits(12)), int(d.bits.Bits(12))
		d.readRectangles(f, large, 8, i == 1)
		d.readRectangles(f, small, 4, i == 1)
	}
	count := int(d.bits.Bits(4))
	if count == 0 {
		return false
	}
	if d.changes[0] == 0 {
		d.pixels(f, 0)[0] = uint16(d.bits.Bits(15))
		d.changes[0] = 1
	}
	if !d.readCodes(count) {
		return false
	}
	size := d.bits.Bits(18)
	if header[0] != shortHeader {
		size += d.bits.Bits(18)
	}
	return size != 0
}

// readRectangles reads rectangles.
//
// Parameters:
//   - f: the picture.
//   - count: the number of rectangles.
//   - size: the number of bits in the width and in the height.
//   - hasColor: the rectangles have a color. If not, they do not change.
func (d *motionPixels) readRectangles(f *avutil.Frame, count, size int, hasColor bool) {
	width, height := f.Width, f.Height
	positionSize := bits.Len(uint(width * height))
	for range count {
		at := int(d.bits.Bits(positionSize))
		columns, rows, color := int(d.bits.Bits(size))+1, int(d.bits.Bits(size))+1, uint16(0)
		if hasColor {
			color = uint16(d.bits.Bits(15))
		}
		x, y := at%width, at/width
		if y >= height {
			continue
		}
		columns = min(columns, width-x)
		for row := y; row < min(y+rows, height); row++ {
			d.changes[row*width+x] = byte(columns)
			if hasColor {
				for i, dst := 0, d.pixels(f, row)[x:][:columns]; i < len(dst); i++ {
					dst[i] = color
				}
			}
		}
	}
}

// readCodes reads the codes of the differences. It returns false if they are not correct.
//
// Parameters:
//   - count: the number of codes.
func (d *motionPixels) readCodes(count int) bool {
	if d.deltas = nil; count == 1 {
		d.delta = int(d.bits.Bits(4))
		return true
	}
	most := int(d.bits.Bits(4))
	symbols, lengths := make([]uint8, count), make([]int8, 0, count)
	// The codes are in descending order.
	for i := range symbols {
		symbols[count-1-i] = uint8(d.bits.Bits(4))
	}
	// A bit with the value 1 is a node of the tree. The branch with the value 1 comes first.
	var readNode func(length int) bool
	readNode = func(length int) bool {
		for d.bits.Flag() {
			if length++; length > most || !readNode(length) {
				return false
			}
		}
		if len(lengths) == count {
			return false
		}
		lengths = append(lengths, int8(length))
		return true
	}
	if !readNode(0) || len(lengths) < count {
		return false
	}
	for i, j := 0, count-1; i < j; i, j = i+1, j-1 {
		lengths[i], lengths[j] = lengths[j], lengths[i]
	}
	codes, err := bitio.NewVLC(min(most, 9), bitio.CodesFromLengths(lengths, symbols))
	d.deltas = codes
	return err == nil
}

// change reads a difference and adds it to a component.
//
// Parameters:
//   - v: the component.
//   - component: the number of the component.
//   - least, most: the limits of the result.
func (d *motionPixels) change(v *int8, component, least, most int) {
	const largest = 14
	delta := d.delta
	if d.deltas != nil {
		delta = int(d.bits.VLC(d.deltas))
	}
	*v = int8(min(max(int(*v)+(delta-largest/2)*d.gradient[component], least), most))
	d.gradient[component] = 1
	if delta == 0 || delta == largest {
		d.gradient[component] = 2
	}
}

// changeColor reads the differences of a pixel.
//
// Parameters:
//   - c: the color.
//   - hasChroma: there are also differences for the color.
func (d *motionPixels) changeColor(c *mpColor, hasChroma bool) {
	d.change(&c.y, 0, 0, 31)
	if hasChroma {
		d.change(&c.v, 1, -32, 31)
		d.change(&c.u, 2, -32, 31)
	}
}

// readPixels reads the pixels out of the rectangles.
//
// Parameters:
//   - f: the picture.
func (d *motionPixels) readPixels(f *avutil.Frame) {
	table := mpColors()
	var c mpColor
	for y := range f.Height {
		row := d.pixels(f, y)
		if d.changes[y*f.Width] != 0 {
			d.gradient = [3]int{1, 1, 1}
			c = table[row[0]&0x7FFF]
			continue
		}
		d.changeColor(&c, y&3 == 0)
		d.columns[y] = c
		row[0] = c.pixel()
	}
	for first := range 2 {
		for y := first; y < f.Height; y += 2 {
			d.readRow(d.pixels(f, y), y, table)
		}
	}
}

// readRow reads the pixels of one row.
//
// Parameters:
//   - row: the pixels.
//   - y: the number of the row.
//   - table: converts a pixel to a color.
func (d *motionPixels) readRow(row []uint16, y int, table *[1 << 15]mpColor) {
	width := len(row)
	changes := d.changes[y*width:]
	first := y / 4 * width // The colors of the blocks start here, after a division by 4.
	c, x := d.columns[y], 0
	if changes[0] == 0 {
		d.gradient = [3]int{1, 1, 1}
		x = 1
	}
	for x < width {
		if size := int(changes[x]); size != 0 {
			// The rows below need the colors of the blocks if the rectangle ends before them.
			if y&3 == 0 && (int(changes[x+width]) < size || int(changes[x+2*width]) < size || int(changes[x+3*width]) < size) {
				for i := (x + 3) &^ 3; i < x+size; i += 4 {
					d.blocks[(first+i)/4] = table[row[i]&0x7FFF]
				}
			}
			x += size
			d.gradient = [3]int{1, 1, 1}
			c = table[row[x-1]&0x7FFF]
			continue
		}
		d.changeColor(&c, (x|y)&3 == 0)
		if x&3 == 0 {
			if block := &d.blocks[(first+x)/4]; y&3 == 0 {
				*block = c
			} else {
				c.v, c.u = block.v, block.u
			}
		}
		row[x] = c.pixel()
		x++
	}
}

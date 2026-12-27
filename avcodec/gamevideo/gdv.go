// Gremlin Digital Video decoder
// Copyright (c) 2017 Konstantin Shishkov
// Copyright (c) 2017 Paul B Mahol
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

// Ported to Go from libavcodec/gdv.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// gdvPreamble is the number of bytes before the pixels. A copy can have its source there.
const gdvPreamble = 4096

// gremlin decodes the videos of games from Gremlin Interactive. The pixels can have the half width, the half height, or both.
type gremlin struct {
	screen
	memory []byte // The preamble and the pixels of the last picture.
	isWide bool   // Each pixel has two columns.
	isTall bool   // Each pixel has two rows.
}

// gremlinData decompresses a picture. Its methods write to the memory of the decoder.
type gremlinData struct {
	bitio.Bytes
	memory []byte
	at     int // The position in the memory.
	queue  uint32
	fill   int // The number of bits in the queue.
}

func init() {
	register("gdv", "gdv", "Gremlin Digital Video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		d := &gremlin{screen: newScreen(stream)}
		d.memory = make([]byte, gdvPreamble+len(d.pixels))
		for i := range d.memory[:gdvPreamble] {
			d.memory[i] = byte(i / 8)
		}
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *gremlin) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		palette = iota
		black   // This type also has a palette.
		simple
		same
		_
		longer
		packed
		_
		packedToo
	)
	r := bitio.NewBytes(packet.Data)
	flags := r.Little32()
	kind := flags & 15
	if kind > packedToo || kind == 4 || kind == 7 {
		return nil, picture.Invalid("type of the picture")
	}
	picture.UpdatePalette(&d.palette, packet)
	if kind <= black && r.Left() < 3*len(d.palette) {
		return nil, picture.Invalid("size of the packet")
	}
	d.rescale(flags&0x10 != 0, flags&0x20 != 0)
	data := gremlinData{Bytes: r, memory: d.memory, at: min(gdvPreamble+int(flags>>8), len(d.memory))}
	isCorrect := true
	switch kind {
	case palette, black:
		if kind == black {
			clear(d.memory[gdvPreamble:])
		}
		for i := range d.palette {
			d.palette[i] = picture.Opaque | uint32(r.Byte())<<18 | uint32(r.Byte())<<10 | uint32(r.Byte())<<2
		}
	case simple:
		for i := range d.memory[:gdvPreamble] {
			d.memory[i] = byte(i / 16)
		}
		data.at = gdvPreamble
		isCorrect = data.readSimple()
	case same:
	case longer:
		isCorrect = data.readLonger()
	default:
		isCorrect = data.readPacked(kind == packedToo)
	}
	if !isCorrect {
		return nil, picture.Invalid("data of the picture")
	}
	return d.enlarge()
}

// enlarge copies the memory to a frame with the full size.
func (d *gremlin) enlarge() (*avutil.Frame, error) {
	src, width := d.memory[gdvPreamble:], d.stride
	size := width
	if d.isWide {
		size /= 2
	}
	for y := range d.Stream.Height {
		if row := d.row(y); d.isWide {
			for x := range row {
				row[x] = src[x/2]
			}
		} else {
			copy(row, src)
		}
		if !d.isTall || y&1 == 1 {
			src = src[size:]
		}
	}
	return d.show()
}

// rescale changes the size of the pixels in the memory. The source and the result use the same memory, thus the sequence of the rows
// and of the pixels is important.
//
// Parameters:
//   - isWide: each pixel has two columns.
//   - isTall: each pixel has two rows.
func (d *gremlin) rescale(isWide, isTall bool) {
	if d.isWide == isWide && d.isTall == isTall {
		return
	}
	pixels, width, height := d.memory[gdvPreamble:], d.Stream.Width, d.Stream.Height
	half := width / 2
	for y := height - 1; y >= 0; y-- {
		from := y
		if d.isTall {
			from /= 2
		}
		if d.isWide {
			for x := width - 1; x >= 0; x-- {
				pixels[y*width+x] = pixels[from*half+x/2]
			}
		} else if d.isTall {
			copy(pixels[y*width:][:width], pixels[from*width:])
		}
	}
	d.isWide, d.isTall = isWide, isTall
	switch {
	case isWide && isTall:
		for y := range height / 2 {
			for x := range half {
				pixels[y*half+x] = pixels[y*2*width+2*x]
			}
		}
	case isTall:
		for y := range height / 2 {
			copy(pixels[y*width:][:width], pixels[y*2*width:])
		}
	case isWide:
		// The rows stay at their positions, as in the C version.
		for y := range height {
			row := pixels[y*width:][:width]
			for x := range half {
				row[x] = row[2*x]
			}
		}
	}
}

// canRead tells if there are more data, and memory for more pixels.
func (g *gremlinData) canRead() bool { return g.at < len(g.memory) && g.Left() > 0 }

// skipPixels does not change some pixels.
//
// Parameters:
//   - count: the number of pixels.
func (g *gremlinData) skipPixels(count int) { g.at = min(g.at+count, len(g.memory)) }

// readPixels copies pixels from the packet.
//
// Parameters:
//   - count: the number of pixels.
func (g *gremlinData) readPixels(count int) {
	count = min(count, len(g.memory)-g.at)
	readZeros(&g.Bytes, g.memory[g.at:][:count])
	g.at += count
}

// copyPixels copies pixels in the memory. The source can be after the current position.
//
// Parameters:
//   - offset: the position of the first pixel, relative to the current position.
//   - count: the number of pixels.
func (g *gremlinData) copyPixels(offset, count int) {
	count = min(count, len(g.memory)-g.at)
	if offset < 0 {
		repeat(g.memory, g.at, -offset, count)
	} else {
		n := copy(g.memory[g.at:][:count], g.memory[min(g.at+offset, len(g.memory)):])
		clear(g.memory[g.at+n:][:count-n])
	}
	g.at += count
}

// readTag reads two bits from the most significant end of a byte.
func (g *gremlinData) readTag() uint32 {
	if g.fill == 0 {
		g.queue, g.fill = uint32(g.Byte()), 8
	}
	g.fill -= 2
	return g.queue >> g.fill & 3
}

// readBits reads bits from the least significant end of the queue.
//
// Parameters:
//   - count: the number of bits.
func (g *gremlinData) readBits(count int) int {
	v := g.queue & (1<<count - 1)
	g.queue >>= count
	if g.fill -= count; g.fill <= 16 {
		g.queue |= uint32(g.Little16()) << g.fill
		g.fill += 16
	}
	return int(v)
}

// readCopy reads a copy command with two bytes, and copies the pixels.
func (g *gremlinData) readCopy() {
	v := int(g.Byte())
	g.copyPixels(int(g.Byte())<<4+v>>4-gdvPreamble, v&15+3)
}

// readSimple reads a picture of the type 2. It returns false if the data is not correct.
func (g *gremlinData) readSimple() bool {
	for g.canRead() {
		switch g.readTag() {
		case 0:
			g.readPixels(1)
		case 1:
			g.readCopy()
		case 2:
			g.skipPixels(int(g.Byte()) + 2)
		default:
			return g.at == len(g.memory)
		}
	}
	return g.at == len(g.memory)
}

// readLonger reads a picture of the type 5. It returns false if the data is not correct.
func (g *gremlinData) readLonger() bool {
	for g.canRead() {
		tag := g.readTag()
		if g.Left() < 1 {
			return false
		}
		switch tag {
		case 0:
			g.readPixels(1)
		case 1:
			g.readCopy()
		case 2:
			count := int(g.Byte())
			if count == 0 {
				return true
			}
			if count == 0xFF {
				count = int(g.Little16())
			}
			g.skipPixels(count + 1)
		default:
			v := int(g.Byte())
			g.copyPixels(-(v>>2)-1, v&3+2)
		}
	}
	return g.at == len(g.memory)
}

// readPacked reads a picture of the type 6 or 8. It returns false if the data is not correct.
//
// Parameters:
//   - hasLongCopies: the type is 8.
func (g *gremlinData) readPacked(hasLongCopies bool) bool {
	const (
		pixels = 0
		skip   = 1
		copies = 2
	)
	g.queue, g.fill = g.Little32(), 32
	for g.canRead() {
		switch g.readBits(2) {
		case pixels:
			count := 1
			if g.readBits(1) == 1 {
				// The count has groups of bits. Each group has one more bit, and a group that is not all ones is the last one.
				count = 2
				for size := 1; ; size++ {
					v := g.readBits(size)
					if count += v; v != 1<<size-1 {
						break
					}
					if size == 16 {
						return false
					}
				}
			}
			g.readPixels(count)
		case skip:
			if g.readBits(1) == 0 {
				g.skipPixels(g.readBits(4) + 2)
			} else if v := int(g.Byte()); v < 0x80 {
				g.skipPixels(v + 18)
			} else {
				g.skipPixels(v&0x7F<<8 + int(g.Byte()) + 146)
			}
		case copies:
			if g.readShortCopy() {
				return true
			}
		default:
			g.readLongCopy(hasLongCopies)
		}
	}
	return g.at == len(g.memory)
}

// readShortCopy reads a copy of 2 to 5 pixels, or some equal pairs of pixels. It returns true at the end of the picture.
func (g *gremlinData) readShortCopy() bool {
	const (
		lastCopy = 0xF80 // The larger offsets are pairs of pixels.
		end      = 0xFFF
	)
	size := g.readBits(2)
	if size == 3 {
		v := int(g.Byte())
		g.copyPixels(-(v&0x7F)-1, 2+v>>7)
		return false
	}
	offset := g.readBits(4) << 8
	offset += int(g.Byte())
	if size != 0 || offset <= lastCopy {
		g.copyPixels(offset-gdvPreamble, size+3)
		return false
	}
	if offset == end {
		return true
	}
	from := g.at - (offset>>4&7 + 1)
	pair := [2]byte{g.memory[from], g.memory[from+1]}
	for i := range min((offset&15+2)*2, len(g.memory)-g.at) {
		g.memory[g.at] = pair[i&1]
		g.at++
	}
	return false
}

// readLongCopy reads a copy of 6 or more pixels.
//
// Parameters:
//   - hasLongCopies: the type of the picture is 8.
func (g *gremlinData) readLongCopy(hasLongCopies bool) {
	v := int(g.Byte())
	high, count := v&15, v>>4+6
	switch {
	case !hasLongCopies:
		if v>>4 == 15 {
			count = int(g.Byte()) + 21
		}
	case v >= 0xC0:
		// The source is after the current position.
		high = g.readBits(4)
		g.copyPixels(high<<8+int(g.Byte())+1, v&0x3F+8)
		return
	case v >= 0x80:
		high, count = g.readBits(4), v&0x3F+14
	}
	g.copyPixels(high<<8+int(g.Byte())-gdvPreamble, count)
}

// Interplay MVE video decoder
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

// Ported to Go from libavcodec/interplayvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// mveBlock is the number of rows and columns in a block of an MVE picture.
const mveBlock = 8

// interplay decodes the videos of games from Interplay. The blocks can come from the last two pictures.
type interplay struct {
	screen           // The current picture.
	last   [2][]byte // The last picture and the picture before it, or nil.
	hidden [2][]byte // The current and the last page of the format with a map of changes. The user does not see these pages directly.
	size   int       // The number of bytes in a pixel.
	limit  int       // The last position from which a block can come.
	shown  int       // The number of pictures that the user got.
}

func init() {
	register("interplayvideo", "interplayvideo", "Interplay MVE video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		d := &interplay{size: 1}
		if stream.BitsPerCodedSample == 16 {
			d.size = 2
		}
		d.start(stream)
		return d, nil
	})
}

// start makes the memory for a new size of the pictures.
//
// Parameters:
//   - stream: the parameters of the stream.
func (d *interplay) start(stream *avcodec.Parameters) {
	format := avutil.PixelFormatPAL8
	if d.size == 2 {
		format = avutil.PixelFormatRGB555LE
	}
	palette := d.palette
	d.screen, d.last = newPaddedScreen(stream, format, d.size), [2][]byte{}
	d.palette = palette
	d.hidden = [2][]byte{make([]byte, len(d.pixels)), make([]byte, len(d.pixels))}
	d.limit = (stream.Height-mveBlock)*d.stride + (stream.Width-mveBlock)*d.size
}

// ReadPicture implements [picture.Reader].
func (d *interplay) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize  = 8
		innerHeader = 14 // The number of bytes before the pixels.
		hasSize     = 8  // The new parameters have a size.
		hasRate     = 4  // The new parameters have a sample rate before the size.
		mapped      = 0x06
		skipping    = 0x10
		coded       = 0x11
	)
	if change := packet.SideData.Get(avcodec.SideParameterChange); len(change) >= 4 {
		r := bitio.NewBytes(change)
		flags := r.Little32()
		if flags&hasRate != 0 {
			r.Skip(4)
		}
		if flags&hasSize != 0 && r.Left() >= 8 {
			if err := d.SetSize(int(int32(r.Little32())), int(int32(r.Little32()))); err != nil {
				return nil, err
			}
		}
		d.start(&d.Stream)
	}
	data := packet.Data
	if len(data) < headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	field := func(at int) int { return int(binary.LittleEndian.Uint16(data[at:])) }
	format, isShown := data[0], data[1] != 0
	size, codes, skips := field(2), field(4), field(6)
	body := data[headerSize:]
	if d.size == 2 && (format == mapped || format == skipping) ||
		format == mapped && codes != 0 || (format == skipping || format == coded) && codes == 0 ||
		(format == mapped || format == coded) && skips != 0 || format == skipping && skips == 0 {
		return nil, picture.Invalid("size of a map")
	}
	if format == mapped {
		// The map comes before the pixels.
		codes = d.Stream.Width / mveBlock * (d.Stream.Height / mveBlock) * 2
		if size -= codes + innerHeader; size <= 0 || codes == 0 || len(body) < innerHeader+codes+size {
			return nil, picture.Invalid("size of the packet")
		}
	} else if len(body) < size+codes+skips {
		return nil, picture.Invalid("size of the packet")
	}
	clear(d.pixels)
	if d.size == 1 {
		picture.UpdatePalette(&d.palette, packet)
	}
	switch format {
	case mapped:
		d.readMapped(body[innerHeader:][:codes], bitio.NewBytes(body[innerHeader+codes:][:size]))
	case skipping:
		d.readSkipping(body[size:][:codes], body[size+codes:][:skips], bitio.NewBytes(body[min(innerHeader, size):size]))
	case coded:
		d.readCoded(body[size:][:codes], bitio.NewBytes(body[min(innerHeader, size):size]))
	}
	var f *avutil.Frame
	if isShown {
		var err error
		if f, err = d.show(); err != nil {
			return nil, err
		}
		d.shown++
	}
	old := d.last[1]
	if old == nil {
		old = make([]byte, len(d.pixels))
	}
	d.last[0], d.last[1], d.pixels = d.pixels, d.last[0], old
	return f, nil
}

// copyBlock copies a block. If the horizontal position is out of the picture, the block comes from the next row or from the row before
// it. The function returns false if the position is not correct.
//
// Parameters:
//   - dst, src: the pictures.
//   - at: the position of the block in bytes.
//   - moveX, moveY: the distance to the initial block.
func (d *interplay) copyBlock(dst, src []byte, at, moveX, moveY int) bool {
	x, y := at%d.stride/d.size+moveX, at/d.stride+moveY
	if x >= d.Stream.Width {
		x, y = x-d.Stream.Width, y+1
	} else if x < 0 {
		x, y = x+d.Stream.Width, y-1
	}
	from := y*d.stride + x*d.size
	if from < 0 || from > d.limit || src == nil {
		return false
	}
	for i := range mveBlock {
		copy(dst[at+i*d.stride:][:mveBlock*d.size], src[from+i*d.stride:])
	}
	return true
}

// eachBlock calls a function for each block, until the function returns false.
//
// Parameters:
//   - do: the function. Its parameter is the position of the block in bytes.
func (d *interplay) eachBlock(do func(at int) bool) {
	for y := 0; y < d.Stream.Height; y += mveBlock {
		for x := 0; x < d.Stream.Width; x += mveBlock {
			if !do(y*d.stride + x*d.size) {
				return
			}
		}
	}
}

// readBlock copies the pixels of a block from the data.
//
// Parameters:
//   - dst: the picture.
//   - at: the position of the block.
//   - r: the data.
func (d *interplay) readBlock(dst []byte, at int, r *bitio.Bytes) {
	for i := range mveBlock {
		r.Read(dst[at+i*d.stride:][:mveBlock])
	}
}

// moveBlock copies a block to a position that a code gives.
//
// Parameters:
//   - dst, last: the current picture and the last picture.
//   - at: the position of the block.
//   - code: the code. It is negative for the last picture, and positive for the current picture.
func (d *interplay) moveBlock(dst, last []byte, at, code int) {
	const (
		lastStart    = 0xC000
		currentStart = 0x4000
	)
	switch {
	case code < 0:
		position := int(uint16(code)) - lastStart
		d.copyBlock(dst, last, at, position%d.Stream.Width, position/d.Stream.Width)
	case code > 0:
		position := code - currentStart
		d.copyBlock(dst, dst, at, position%d.Stream.Width, position/d.Stream.Width)
	}
}

// readMapped reads a picture with a map that has one code of 16 bits for each block.
//
// Parameters:
//   - codes: the map.
//   - r: the pixels of the new blocks.
func (d *interplay) readMapped(codes []byte, r bitio.Bytes) {
	// The new blocks must be complete before the copies start.
	b := bitio.NewBytes(codes)
	d.eachBlock(func(at int) bool {
		if b.Little16() == 0 {
			d.readBlock(d.pixels, at, &r)
		} else if d.shown > 2 {
			d.copyBlock(d.pixels, d.last[1], at, 0, 0)
		}
		return true
	})
	b.Seek(0)
	d.eachBlock(func(at int) bool {
		d.moveBlock(d.pixels, d.last[0], at, int(int16(b.Little16())))
		return true
	})
}

// mveSkips reads the map that shows which blocks change. Each number of 16 bits has flags from the high bit to the low bit. The last
// flag that is 1 shows the end of the number.
type mveSkips struct {
	bitio.Bytes
	flags int16
}

// newMVESkips starts the map.
//
// Parameters:
//   - data: the map.
func newMVESkips(data []byte) *mveSkips {
	s := &mveSkips{Bytes: bitio.NewBytes(data)}
	s.flags = int16(s.Little16())
	return s
}

// next tells if the next block changes. The second result is false at the end of the map.
func (s *mveSkips) next() (isChange, ok bool) {
	for s.flags == 0 || s.flags == -0x8000 {
		if s.Left() < 2 {
			return false, false
		}
		s.flags = int16(s.Little16())
	}
	isChange = s.flags < 0
	s.flags <<= 1
	return isChange, true
}

// readSkipping reads a picture with a map of the blocks that change. The map of codes has one number for each of these blocks.
//
// Parameters:
//   - codes, skips: the maps.
//   - r: the pixels of the new blocks.
func (d *interplay) readSkipping(codes, skips []byte, r bitio.Bytes) {
	page := d.hidden[0]
	for _, isNew := range []bool{true, false} {
		b, s := bitio.NewBytes(codes), newMVESkips(skips)
		isComplete := true
		d.eachBlock(func(at int) bool {
			var isChange bool
			if isChange, isComplete = s.next(); !isChange {
				return isComplete
			}
			switch code := int(int16(b.Little16())); {
			case !isNew:
				d.moveBlock(page, d.hidden[1], at, code)
			case code == 0:
				d.readBlock(page, at, &r)
			}
			return true
		})
		if !isComplete {
			return
		}
	}
	s, isComplete := newMVESkips(skips), true
	d.eachBlock(func(at int) bool {
		var isChange bool
		if isChange, isComplete = s.next(); !isComplete {
			return false
		}
		if isChange {
			d.copyBlock(d.pixels, page, at, 0, 0)
		} else if d.shown > 0 {
			d.copyBlock(d.pixels, d.last[0], at, 0, 0)
		}
		return true
	})
	if isComplete {
		d.hidden[0], d.hidden[1] = d.hidden[1], d.hidden[0]
	}
}

// readCoded reads a picture with a code of 4 bits for each block. It stops at the first block that is not correct.
//
// Parameters:
//   - codes: the codes. The first code is in the low bits of the first byte.
//   - r: the data of the blocks.
func (d *interplay) readCoded(codes []byte, r bitio.Bytes) {
	vectors := &r
	if d.size == 2 {
		// The pictures with 16 bits have a separate part for some of the vectors.
		start := r
		start.Skip(int(r.Little16()))
		vectors = &start
	}
	small := mvePainter[uint8]{Bytes: &r, isSplit: func(a, b uint8) bool { return a > b }}
	deep := mvePainter[uint16]{Bytes: &r, isSplit: func(a, _ uint16) bool { return a&0x8000 != 0 }}
	number := 0
	d.eachBlock(func(at int) bool {
		if number/2 >= len(codes) {
			return false
		}
		code := codes[number/2] >> (number & 1 * 4) & 15
		number++
		if src, x, y, isMove := d.readVector(code, vectors, &r); isMove {
			return d.copyBlock(d.pixels, src, at, x, y)
		}
		if d.size == 1 {
			return small.paint(code, d.pixels[at:], d.stride)
		}
		return deep.paint(code, d.pixels[at:], d.stride)
	})
}

// readVector reads the vector of a block. The last result is false if the block does not have a vector.
//
// Parameters:
//   - code: the type of the block.
//   - vectors, r: the data of short vectors and of the other vectors.
func (d *interplay) readVector(code byte, vectors, r *bitio.Bytes) (src []byte, x, y int, isMove bool) {
	const (
		last        = 0x0
		beforeLast  = 0x1
		farBefore   = 0x2 // From the picture before the last one.
		farCurrent  = 0x3
		nearLast    = 0x4
		longLast    = 0x5
		longBefore  = 0x6 // Only for 16 bits. For a palette, the C version leaves the block black.
		beforeLast2 = 0xF // Only for 16 bits.
	)
	switch {
	case code == last:
		return d.last[0], 0, 0, true
	case code == beforeLast, code == beforeLast2 && d.size == 2:
		return d.last[1], 0, 0, true
	case code == farBefore, code == farCurrent:
		if v := int(vectors.Byte()); v < 56 {
			x, y = 8+v%7, v/7
		} else {
			x, y = (v-56)%29-14, (v-56)/29+8
		}
		if code == farCurrent {
			return d.pixels, -x, -y, true
		}
		return d.last[1], x, y, true
	case code == nearLast:
		v := int(vectors.Byte())
		return d.last[0], v&15 - 8, v>>4 - 8, true
	case code == longLast, code == longBefore && d.size == 2:
		x, y = int(int8(r.Byte())), int(int8(r.Byte()))
		return d.last[code-longLast], x, y, true
	}
	return nil, 0, 0, false
}

// mvePainter draws the blocks with new pixels.
type mvePainter[T uint8 | uint16] struct {
	*bitio.Bytes
	// isSplit tells if a pair of colors selects the different form of a block.
	isSplit func(a, b T) bool
	block   [mveBlock * mveBlock]T
}

// colors reads some colors.
//
// Parameters:
//   - dst: the colors.
func (p *mvePainter[T]) colors(dst []T) {
	if _, isSmall := any(p.block[0]).(uint8); isSmall && len(dst) == 4 && p.Left() < 4 {
		dst = dst[:p.Left()] // The C version keeps the colors of the last part.
	}
	for i := range dst {
		if v, isSmall := any(&dst[i]).(*uint8); isSmall {
			*v = p.Byte()
		} else {
			dst[i] = T(p.Little16())
		}
	}
}

// flags reads a number with some parts. If the data is too short, the last parts are 0.
//
// Parameters:
//   - parts: the number of parts.
//   - size: the number of bytes in each part: 1, 2, 4 or 8.
func (p *mvePainter[T]) flags(parts, size int) (flags uint64) {
	for i := range parts {
		var v uint64
		switch size {
		case 1:
			v = uint64(p.Byte())
		case 2:
			v = uint64(p.Little16())
		case 4:
			v = uint64(p.Little32())
		default:
			v = p.Little64()
		}
		flags |= v << (8 * size * i)
	}
	return flags
}

// draw draws a rectangle of the block with some colors.
//
// Parameters:
//   - x, y, width, height: the rectangle.
//   - scaleX, scaleY: the number of columns and rows for each number of a color.
//   - colors: the colors. There are two or four.
//   - flags: the numbers of the colors.
func (p *mvePainter[T]) draw(x, y, width, height, scaleX, scaleY int, colors []T, flags uint64) {
	size := len(colors) / 2 // The number of bits for each color.
	for i := 0; i < height; i += scaleY {
		row := p.block[(y+i)*mveBlock+x:][:width]
		for j := 0; j < width; j += scaleX {
			color := colors[flags&(1<<size-1)]
			flags >>= size
			row[j], row[j+scaleX-1] = color, color
		}
		if scaleY == 2 {
			copy(p.block[(y+i+1)*mveBlock+x:][:width], row)
		}
	}
}

// drawParts draws a block with different colors for its four quarters or for its two halves.
//
// Parameters:
//   - count: the number of colors in each part: 2 or 4.
func (p *mvePainter[T]) drawParts(count int) {
	const half = mveBlock / 2
	var first, second [4]T
	colors := first[:count]
	p.colors(colors)
	if !p.isSplit(colors[0], colors[1]) {
		for i := range 4 {
			if i > 0 {
				p.colors(colors)
			}
			p.draw(i/2*half, i%2*half, half, half, 1, 1, colors, p.flags(1, count))
		}
		return
	}
	flags := p.flags(1, 2*count)
	other := second[:count]
	p.colors(other)
	width, height, x, y := half, mveBlock, half, 0
	if p.isSplit(other[0], other[1]) {
		width, height, x, y = mveBlock, half, 0, half
	}
	p.draw(0, 0, width, height, 1, 1, colors, flags)
	p.draw(x, y, width, height, 1, 1, other, p.flags(1, 2*count))
}

// paint draws a block. It returns false if the data is too short.
//
// Parameters:
//   - code: the type of the block.
//   - dst: the picture, from the first pixel of the block.
//   - stride: the distance between two rows in bytes.
func (p *mvePainter[T]) paint(code byte, dst []byte, stride int) bool {
	const (
		twoColors    = 0x7
		twoInParts   = 0x8
		fourColors   = 0x9
		fourInParts  = 0xA
		plain        = 0xB
		small        = 0xC // One color for 2 rows and 2 columns.
		large        = 0xD // One color for 4 rows and 4 columns.
		oneColor     = 0xE
		checkerboard = 0xF
	)
	const all = mveBlock
	_, isSmall := any(p.block[0]).(uint8)
	// Only the C function for a palette examines the size of the data.
	if least := [16]int{twoColors: 4, twoInParts: 12, fourColors: 8, fourInParts: 16, large: 4}[code]; isSmall && p.Left() < least {
		return false
	}
	var colors [16]T
	switch code {
	case twoColors:
		p.colors(colors[:2])
		if p.isSplit(colors[0], colors[1]) {
			p.draw(0, 0, all, all, 2, 2, colors[:2], p.flags(1, 2))
		} else {
			p.draw(0, 0, all, all, 1, 1, colors[:2], p.flags(8, 1))
		}
	case twoInParts:
		p.drawParts(2)
	case fourColors:
		p.colors(colors[:4])
		isWide, isHigh := p.isSplit(colors[0], colors[1]), p.isSplit(colors[2], colors[3])
		switch {
		case isWide && isHigh:
			p.draw(0, 0, all, all, 1, 2, colors[:4], p.flags(1, 8))
		case isWide:
			p.draw(0, 0, all, all, 2, 1, colors[:4], p.flags(1, 8))
		case isHigh:
			p.draw(0, 0, all, all, 2, 2, colors[:4], p.flags(1, 4))
		default:
			for y := range all {
				p.draw(0, y, all, 1, 1, 1, colors[:4], p.flags(1, 2))
			}
		}
	case fourInParts:
		p.drawParts(4)
	case plain:
		p.colors(p.block[:])
	case small:
		p.colors(colors[:16])
		for i := range p.block {
			p.block[i] = colors[i/16*4+i%8/2]
		}
	case large:
		p.colors(colors[:4])
		for i := range p.block {
			p.block[i] = colors[i/32*2+i%8/4]
		}
	case oneColor:
		p.colors(colors[:1])
		for i := range p.block {
			p.block[i] = colors[0]
		}
	case checkerboard:
		p.colors(colors[:2])
		for i := range p.block {
			p.block[i] = colors[(i+i/8)&1]
		}
	default:
		return true
	}
	for y := range all {
		row := p.block[y*all:][:all]
		copy(dst[y*stride:], avutil.Bytes(row))
	}
	return true
}

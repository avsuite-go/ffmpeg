// Electronic Arts TGQ video decoder
// Copyright (c) 2007-2008 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/eatgq.c in FFmpeg 9.1.

package gamempeg

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// tgq decodes the TGQ format. It has its own codes for the coefficients.
type tgq struct {
	reference
	bitio.Bytes
	factors [64]int32
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "tgq", Name: "eatgq", LongName: "Electronic Arts TGQ video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &tgq{reference: reference{Base: picture.NewBase(stream)}}
			d.Stream.PixelFormat, d.Stream.FrameRate = avutil.PixelFormatYUV420P, avutil.Rational{Num: 15, Den: 1}
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *tgq) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 16
		mostBytes  = 0xFFFFF // A larger size of the packet shows that the numbers are big-endian.
	)
	data := packet.Data
	if len(data) < headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if binary.LittleEndian.Uint32(data[4:]) > mostBytes {
		order = binary.BigEndian
	}
	width, height := int(order.Uint16(data[8:])), int(order.Uint16(data[10:]))
	if width != d.Stream.Width || height != d.Stream.Height {
		d.Close()
		if err := d.SetSize(width, height); err != nil {
			return nil, err
		}
	}
	d.setScale(int32(data[12]))
	d.Bytes = bitio.NewBytes(data[headerSize:])
	columns, rows := (width+15)/16, (height+15)/16
	if d.Left() < columns*rows {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	f.Key = true
	for y := range rows {
		for x := range columns {
			if !d.readMacroblock(f, x, y) {
				f.Release()
				return nil, picture.Invalid("macroblock")
			}
		}
	}
	d.keep(f)
	return f, nil
}

// setScale calculates the factors of the coefficients.
//
// Parameters:
//   - scale: the quality from the packet.
func (d *tgq) setScale(scale int32) {
	step, first := 14*(100-scale)/100+1, 11*(100-scale)/100+4
	for i := range d.factors {
		d.factors[i] = (step*int32(i/8+i%8)/14 + first) * inverseScales[i] >> 10
	}
}

// readMacroblock reads a macroblock. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the macroblock.
func (d *tgq) readMacroblock(f *avutil.Frame, x, y int) bool {
	const (
		copied    = 1
		oneLevel  = 3 // One value is for the four blocks of the brightness.
		sixLevels = 6
		wide      = 12 // Six values, and an unused byte after each value.
	)
	var levels [6]byte
	switch kind := int(d.Byte()); {
	case kind > wide:
		return d.readBlocks(f, x, y, kind)
	case kind == copied:
		vector := d.Byte()
		return d.copyMacroblock(f, x, y, int(int8(vector)>>4), int(int8(vector<<4)>>4))
	case kind == oneLevel:
		level := d.Byte()
		levels = [6]byte{level, level, level, level, d.Byte(), d.Byte()}
	case kind == sixLevels:
		if d.Read(levels[:]) != len(levels) {
			return false
		}
	case kind == wide:
		for i := range levels {
			levels[i] = d.Byte()
			d.Bytes.Skip(1)
		}
	default:
		return false
	}
	for i, level := range levels {
		const middle = 128<<4 + 8
		color := byte(min(max((int32(int8(level))*d.factors[0]+middle)>>4, 0), 255))
		dst, stride := pixels(f, x, y, i)
		for row := range 8 {
			picture.Repeat(dst[row*stride:][:8], []byte{color})
		}
	}
	return true
}

// copyMacroblock copies a macroblock from the last picture. It returns false if this is not possible.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the macroblock.
//   - vectorX, vectorY: the vector from the source to the macroblock.
func (d *tgq) copyMacroblock(f *avutil.Frame, x, y, vectorX, vectorY int) bool {
	left, top := x*16-vectorX, y*16-vectorY
	if d.last == nil || left < 0 || left+16 > f.Width || top < 0 || top+16 > f.Height {
		return false
	}
	f.Key = false
	for plane, shift := range [3]int{0, 1, 1} {
		stride, size := f.Linesize[plane], 16>>shift
		dst, src := f.Data[plane][(y*stride+x)*size:], d.last.Data[plane][top>>shift*stride+left>>shift:]
		for row := range size {
			copy(dst[row*stride:][:size], src[row*stride:])
		}
	}
	return true
}

// readBlocks reads the coefficients of a macroblock. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the macroblock.
//   - size: the number of bytes.
func (d *tgq) readBlocks(f *avutil.Frame, x, y, size int) bool {
	r := boundedReader{bitio.NewLittleReader(d.Rest()), 8 * (min(size, d.Left()) + 1)}
	d.Bytes.Skip(size)
	var all [6]blocks.Block
	for i := range all {
		if !d.readBlock(&r, &all[i]) {
			return false
		}
	}
	for i := range all {
		dst, stride := pixels(f, x, y, i)
		writeArts(dst, stride, &all[i])
	}
	return true
}

// boundedReader reads bits up to a last position, and stays there. Then it always gives the same bits, as in the C version.
type boundedReader struct {
	bitio.LittleReader
	last int
}

// Skip goes to a position after the current one.
//
// Parameters:
//   - n: the number of bits.
func (r *boundedReader) Skip(n int) { r.SetPosition(min(r.Position()+n, r.last)) }

// Bits reads an unsigned number.
//
// Parameters:
//   - n: the number of bits.
func (r *boundedReader) Bits(n int) uint32 {
	v := r.Peek(n)
	r.Skip(n)
	return v
}

// signed reads a signed number.
//
// Parameters:
//   - n: the number of bits.
func (r *boundedReader) signed(n int) int32 {
	unused := 32 - n
	return int32(r.Bits(n)<<unused) >> unused
}

// readBlock reads the coefficients of a block. It returns false if there are too many coefficients.
//
// Parameters:
//   - r: the data.
//   - block: the block. All coefficients are 0.
func (d *tgq) readBlock(r *boundedReader, block *blocks.Block) bool {
	const (
		middle = 128 << 4
		wide   = 0x3F // The value has 8 bits.
	)
	block[0] = int16(r.signed(8)*d.factors[0]) + middle
	for i := 1; i < 64; {
		var level int32
		switch r.Peek(3) {
		case 0:
			r.Skip(3)
		case 4:
			if i >= 63 {
				return false
			}
			r.Skip(3)
			i++
		case 1, 5:
			r.Skip(2)
			run := int(r.Bits(6))
			if run > 64-i {
				return false
			}
			i += run
			continue
		case 2:
			r.Skip(3)
			level = 1
		case 6:
			r.Skip(3)
			level = -1
		default:
			r.Skip(2)
			if r.Peek(6) == wide {
				r.Skip(6)
				level = r.signed(8)
			} else {
				level = r.signed(6)
			}
		}
		position := mpegtables.ZigzagOrder[i]
		block[position] = int16(level * d.factors[position])
		i++
	}
	return true
}

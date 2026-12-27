// Electronic Arts Madcow video decoder
// Copyright (c) 2007-2009 Peter Ross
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

// Ported to Go from libavcodec/eamad.c in FFmpeg 9.1.

package gamempeg

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// reference is the common part of the decoders that keep the last picture.
type reference struct {
	picture.Base
	last *avutil.Frame // The last picture, or nil.
}

// Close implements [avcodec.Closer].
func (r *reference) Close() {
	if r.last != nil {
		r.last.Release()
		r.last = nil
	}
}

// keep makes a picture the last picture.
//
// Parameters:
//   - f: the picture.
func (r *reference) keep(f *avutil.Frame) {
	r.Close()
	r.last = f.Share()
}

// mad decodes the Madcow format.
type mad struct {
	reference
	blockReader
	words []byte
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "mad", Name: "eamad", LongName: "Electronic Arts Madcow Video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &mad{reference: reference{Base: picture.NewBase(stream)}, blockReader: blockReader{codes: mpegCodes(), shift: 4}}
			d.Stream.PixelFormat = avutil.PixelFormatYUV420P
			d.readEscape = func(r *bitio.Reader) (run, level int32) {
				level = r.Signed(10)
				return int32(r.Bits(6)) + 1, level
			}
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *mad) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 24
		smallest   = 16
		black      = 0
		gray       = 0x80
	)
	data := packet.Data
	if len(data) < headerSize+2 {
		return nil, picture.Invalid("size of the packet")
	}
	kind := string(data[:4])
	hasVectors, isKept := kind == "MADm" || kind == "MADe", kind != "MADe"
	duration := int(binary.LittleEndian.Uint16(data[14:]))
	d.Stream.FrameRate = avutil.Rational{Num: 1000, Den: duration}
	width, height := int(binary.LittleEndian.Uint16(data[16:])), int(binary.LittleEndian.Uint16(data[18:]))
	d.setScale(int64(data[21]))
	data = data[headerSize:]
	if width < smallest || height < smallest {
		return nil, picture.Invalid("size of the picture")
	}
	if width != d.Stream.Width || height != d.Stream.Height {
		d.Close()
		if width*height/2048*7 > len(data) {
			return nil, picture.Invalid("size of the packet")
		}
		if err := d.SetSize(width, height); err != nil {
			return nil, err
		}
	}
	f, err := d.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	if hasVectors && d.last == nil {
		if d.last, err = d.NewBlockFrame(width, height); err != nil {
			f.Release()
			return nil, err
		}
		for i, color := range [3]byte{black, gray, gray} {
			picture.Repeat(d.last.Data[i], []byte{color})
		}
	}
	d.words = losslessvideo.SwapPairs(d.words, data)
	d.Reader = bitio.NewReader(d.words)
	for y := range (height + 15) / 16 {
		for x := range (width + 15) / 16 {
			if !d.readMacroblock(f, x, y, hasVectors) {
				f.Release()
				return nil, picture.Invalid("coefficients")
			}
		}
	}
	if isKept {
		d.keep(f)
	}
	return f, nil
}

// setScale calculates the factors of the coefficients.
//
// Parameters:
//   - scale: the scale from the packet.
func (d *mad) setScale(scale int64) {
	for i, factor := range inverseScales {
		product := int64(factor) * int64(mpegtables.IntraMatrix[i])
		// The C version keeps only 16 bits.
		if d.factors[i] = int64(int16((product*scale + 32) >> 10)); i == 0 {
			d.factors[i] = product >> 11
		}
	}
}

// readVector reads a component of a vector, or half of the change of the brightness.
func (d *mad) readVector() int {
	if !d.Flag() {
		return 0
	}
	v := 1
	if d.Flag() {
		v = -16
	}
	return v + int(d.Bits(4))
}

// readMacroblock reads a macroblock. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the macroblock.
//   - hasVectors: the picture can depend on the last picture.
func (d *mad) readMacroblock(f *avutil.Frame, x, y int, hasVectors bool) bool {
	const (
		allBlocks = 1<<6 - 1
		middle    = 128
	)
	copied, vectorX, vectorY := uint32(0), 0, 0 // Each bit of the first number is for a block that has a vector.
	if hasVectors {
		if d.Flag() {
			copied = allBlocks
		} else if d.Flag() {
			copied = d.Bits(6)
		} else {
			hasVectors = false
		}
	}
	if hasVectors {
		vectorX, vectorY = d.readVector(), d.readVector()
	}
	for i := range 6 {
		if copied>>i&1 != 0 {
			d.copyBlock(f, x, y, i, vectorX, vectorY, int32(2*d.readVector()))
			continue
		}
		var block blocks.Block
		block[0] = int16((middle + int64(d.Signed(8))) * d.factors[0])
		if !d.readCoefficients(&block) {
			return false
		}
		dst, stride := pixels(f, x, y, i)
		writeArts(dst, stride, &block)
	}
	return true
}

// copyBlock copies a block from the last picture and adds a number to all pixels. A block outside of the picture stays black.
//
// Parameters:
//   - f: the picture.
//   - x, y, number: the position of the block. Refer to [pixels].
//   - vectorX, vectorY: the vector.
//   - change: the number.
func (d *mad) copyBlock(f *avutil.Frame, x, y, number, vectorX, vectorY int, change int32) {
	plane, size, height := max(number-3, 0), 16, f.Height
	offset := 0
	stride := d.last.Linesize[plane]
	if plane != 0 {
		size, height, vectorX, vectorY = 8, height/2, vectorX/2, vectorY/2
	} else {
		offset = number>>1*8*stride + number&1*8
	}
	offset += (y*size+vectorY)*stride + x*size + vectorX
	if offset < 0 || offset >= (height-7)*stride-7 {
		return
	}
	dst, _ := pixels(f, x, y, number)
	src := d.last.Data[plane][offset:]
	for row := range 8 {
		from, to := (*[8]byte)(src[row*stride:]), (*[8]byte)(dst[row*stride:])
		for i, v := range from {
			to[i] = clip(int32(v) + change)
		}
	}
}

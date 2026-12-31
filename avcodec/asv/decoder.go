// ASUS V1 and V2 decoder
// Copyright (c) 2003 Michael Niedermayer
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

// Ported to Go from libavcodec/asvdec.c in FFmpeg 9.1.

package asv

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	for i := range formats {
		register(&formats[i], [2]func(factors *[64]int32) blockReader{newReader1, newReader2}[i])
	}
}

// register adds the decoder of one version.
//
// Parameters:
//   - f: the version.
//   - newReader: makes the object that reads the blocks. Its parameter has the factors in the order of the stream.
func register(f *format, newReader func(factors *[64]int32) blockReader) {
	picture.Register(avcodec.Descriptor{ID: f.id, Name: string(f.id), LongName: f.longName},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &decoder{Base: picture.NewBase(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatYUV420P
			quality := f.usual
			if len(stream.Extradata) > 0 && stream.Extradata[0] != 0 {
				quality = int(stream.Extradata[0])
			}
			var factors [64]int32
			for i, position := range order {
				factors[i] = 2 * f.weight(position) / int32(quality)
			}
			d.blockReader = newReader(&factors)
			return d, nil
		})
}

// blockReader reads the blocks of one version.
type blockReader interface {
	// start sets the packet.
	start(data []byte)
	// read reads a block of which all coefficients are zero. It returns false if the data is not correct.
	read(b *blocks.Block) bool
}

// decoder decodes the pictures.
type decoder struct {
	picture.Base
	blockReader
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const smallest = 13 // The number of bits in the smallest macroblock.
	width, height := d.Stream.Width, d.Stream.Height
	if len(packet.Data)*8 < (width+size-1)/size*((height+size-1)/size)*smallest {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	d.start(packet.Data)
	isCorrect := macroblocks(width, height, func(m macroblock) bool {
		var coefficients [blockCount]blocks.Block
		for i := range coefficients {
			if !d.read(&coefficients[i]) {
				return false
			}
		}
		for i := range coefficients {
			dst, stride, _, _ := m.block(f, i)
			blocks.Inverse.Best(&coefficients[i])
			blocks.Write.Best(dst, stride, &coefficients[i])
		}
		return true
	})
	if !isCorrect {
		f.Release()
		return nil, picture.Invalid("coefficients")
	}
	return f, nil
}

// readGroup reads the coefficients of a group.
//
// Parameters:
//   - b: gets the coefficients.
//   - group: the number of the group.
//   - pattern: the pattern.
//   - factors: the factors.
//   - readLevel: reads one level.
func readGroup(b *blocks.Block, group int, pattern int32, factors *[64]int32, readLevel func() int32) {
	for i := group * 4; pattern&15 != 0; i, pattern = i+1, pattern<<1 {
		if pattern&8 != 0 {
			b[order[i]] = int16(readLevel() * factors[i] >> 4)
		}
	}
}

// reader1 reads the blocks of version 1.
type reader1 struct {
	bitio.Reader
	factors          *[64]int32
	patterns, levels *bitio.VLC
	words            []byte
}

// newReader1 returns a reader. The parameter is the same as in [register].
func newReader1(factors *[64]int32) blockReader {
	return &reader1{
		factors: factors, patterns: bitio.MustVLC(5, slices.Clone(patterns1)), levels: bitio.MustVLC(4, slices.Clone(levels1)),
	}
}

// start implements [blockReader].
func (r *reader1) start(data []byte) {
	r.words = losslessvideo.SwapWords(r.words, data)
	r.Reader = bitio.NewReader(r.words)
}

// read implements [blockReader].
func (r *reader1) read(b *blocks.Block) bool {
	b[0] = int16(8 * r.Bits(8))
	for group := range groups1 + 1 {
		pattern := r.VLC(r.patterns)
		if pattern == endOfBlock {
			break
		}
		if pattern < 0 || pattern > 0 && group == groups1 {
			return false
		}
		readGroup(b, group, pattern, r.factors, r.level)
	}
	return true
}

// level reads one level.
func (r *reader1) level() int32 {
	if symbol := r.VLC(r.levels); symbol != escape1 {
		return symbol - escape1
	}
	return r.Signed(8)
}

// reader2 reads the blocks of version 2.
type reader2 struct {
	bitio.LittleReader
	factors                         *[64]int32
	firstPatterns, patterns, levels *bitio.VLC
}

// newReader2 returns a reader. The parameter is the same as in [register].
func newReader2(factors *[64]int32) blockReader {
	return &reader2{
		factors: factors, firstPatterns: newLittle(4, firstPatterns2), patterns: newLittle(6, patterns2), levels: newLittle(10, levels2),
	}
}

// newLittle makes a table for the codes of version 2. The parameters are the same as for [bitio.NewLittleVLC].
func newLittle(size int, codes []bitio.Code) *bitio.VLC {
	table, err := bitio.NewLittleVLC(size, slices.Clone(codes))
	if err != nil {
		panic(err)
	}
	return table
}

// start implements [blockReader].
func (r *reader2) start(data []byte) { r.LittleReader = bitio.NewLittleReader(data) }

// read implements [blockReader].
func (r *reader2) read(b *blocks.Block) bool {
	last := int(r.Bits(4))
	b[0] = int16(8 * r.Bits(8))
	table := r.firstPatterns
	for group := range last + 1 {
		readGroup(b, group, r.VLC(table), r.factors, r.level)
		table = r.patterns
	}
	return true
}

// level reads one level.
func (r *reader2) level() int32 {
	if symbol := r.VLC(r.levels); symbol != escape2 {
		return symbol - escape2
	}
	return int32(int8(r.Bits(8)))
}

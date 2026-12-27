// Sony PlayStation MDEC video decoder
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

// Ported to Go from libavcodec/mdec.c in FFmpeg 9.1.

package gamempeg

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// mdec decodes the format of the motion decoder in the Sony PlayStation. All pictures are independent.
type mdec struct {
	picture.Base
	blockReader
	version uint32
	words   []byte
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "mdec", Name: "mdec", LongName: "Sony PlayStation MDEC (Motion DECoder)"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &mdec{Base: picture.NewBase(stream), blockReader: blockReader{codes: mpegCodes(), shift: 3, isExact: true}}
			d.Stream.PixelFormat, d.Stream.Color.Range = avutil.PixelFormatYUVJ420P, avutil.RangeFull
			d.readEscape = func(r *bitio.Reader) (run, level int32) { return int32(r.Bits(6)) + 1, r.Signed(10) }
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *mdec) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const middle = 128
	columns, rows := (d.Stream.Width+15)/16, (d.Stream.Height+15)/16
	if columns*rows*3 > len(packet.Data) {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.NewBlockFrame(d.Stream.Width, d.Stream.Height)
	if err != nil {
		return nil, err
	}
	d.words = losslessvideo.SwapPairs(d.words, packet.Data)
	d.Reader = bitio.NewReader(d.words)
	d.Skip(32)
	scale := int64(d.Bits(16))
	for i, factor := range mpegtables.IntraMatrix {
		d.factors[i] = int64(factor) * scale
	}
	d.version, d.lastMeans = d.Bits(16), [3]int32{middle, middle, middle}
	// The macroblocks go from top to bottom, and then from left to right.
	for x := range columns {
		for y := range rows {
			if !d.readMacroblock(f, x, y) {
				f.Release()
				return nil, picture.Invalid("coefficients")
			}
		}
	}
	return f, nil
}

// readMacroblock reads a macroblock. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the macroblock.
func (d *mdec) readMacroblock(f *avutil.Frame, x, y int) bool {
	for _, i := range [6]int{5, 4, 0, 1, 2, 3} {
		var block blocks.Block
		if d.version <= 2 {
			block[0] = int16(2*d.Signed(10) + 1024)
		} else {
			block[0] = int16(d.readMean(i) * 8)
		}
		if !d.readCoefficients(&block) || d.Left() < 0 {
			return false
		}
		dst, stride := pixels(f, x, y, i)
		blocks.Inverse.Best(&block)
		blocks.Write.Best(dst, stride, &block)
	}
	return true
}

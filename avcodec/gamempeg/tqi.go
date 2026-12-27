// Electronic Arts TQI video decoder
// Copyright (c) 2007-2009 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/eatqi.c in FFmpeg 9.1.

package gamempeg

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// tqi decodes the TQI format, which has only independent pictures.
type tqi struct {
	picture.Base
	blockReader
	words []byte
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "tqi", Name: "eatqi", LongName: "Electronic Arts TQI Video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &tqi{Base: picture.NewBase(stream), blockReader: blockReader{codes: mpegCodes(), shift: 4, readEscape: readEscape}}
			d.Stream.PixelFormat, d.Stream.FrameRate = avutil.PixelFormatYUV420P, avutil.Rational{Num: 15, Den: 1}
			return d, nil
		})
}

// readEscape reads a coefficient without a code as in MPEG-1.
//
// Parameters:
//   - r: the data.
func readEscape(r *bitio.Reader) (run, level int32) {
	run = int32(r.Bits(6)) + 1
	switch level = r.Signed(8); level {
	case 0:
		level = int32(r.Bits(8))
	case -128:
		level = int32(r.Bits(8)) - 256
	}
	return run, level
}

// ReadPicture implements [picture.Reader].
func (d *tqi) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 8
		smallest   = 12
	)
	data := packet.Data
	if len(data) < smallest {
		return nil, picture.Invalid("size of the packet")
	}
	width, height := int(binary.LittleEndian.Uint16(data)), int(binary.LittleEndian.Uint16(data[2:]))
	scale := (215 - 2*int64(data[4])) * 5
	for i, factor := range inverseScales {
		product := int64(factor) * int64(mpegtables.IntraMatrix[i])
		// The C version keeps only 16 bits.
		if d.factors[i] = int64(uint16((product*scale + 32) >> 14)); i == 0 {
			d.factors[i] = product >> 11
		}
	}
	if err := d.SetSize(width, height); err != nil {
		return nil, err
	}
	f, err := d.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	d.words = losslessvideo.SwapWords(d.words, data[headerSize:])
	d.Reader, d.lastMeans = bitio.NewReader(d.words), [3]int32{}
	for y := range (height + 15) / 16 {
		for x := range (width + 15) / 16 {
			if !d.readMacroblock(f, x, y) {
				return f, nil // The other macroblocks stay black.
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
func (d *tqi) readMacroblock(f *avutil.Frame, x, y int) bool {
	var all [6]blocks.Block
	for i := range all {
		all[i][0] = int16(int64(d.readMean(i)) * d.factors[0])
		if !d.readCoefficients(&all[i]) {
			return false
		}
	}
	for i := range all {
		dst, stride := pixels(f, x, y, i)
		writeArts(dst, stride, &all[i])
	}
	return true
}

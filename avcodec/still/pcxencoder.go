// PC Paintbrush PCX image encoder
// Copyright (c) 2009 Daniel Verkamp <daniel at drv.nu>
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

// Ported to Go from libavcodec/pcxenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "pcx", LongName: "PC Paintbrush PCX image"}, picture.Formats(
		avutil.PixelFormatRGB24, avutil.PixelFormatRGB8, avutil.PixelFormatBGR8, avutil.PixelFormatRGB4BYTE, avutil.PixelFormatBGR4BYTE,
		avutil.PixelFormatGRAY8, avutil.PixelFormatPAL8, avutil.PixelFormatMONOBLACK,
	), func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
		return pcxWriter{aspect: stream.SampleAspect}.write, picture.CheckSize(stream)
	})
}

// pcxWriter writes PCX files.
type pcxWriter struct{ aspect avutil.Rational }

// write writes a file. Refer to [picture.Writer].
func (w pcxWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	const headerSize, smallPalette = 128, 16
	bits, planes := 8, f.PixelFormat.Descriptor().Components
	switch f.PixelFormat {
	case avutil.PixelFormatMONOBLACK:
		bits = 1
	case avutil.PixelFormatRGB24:
	default:
		planes = 1
	}
	rowSize := (f.Width*bits + 7) / 8
	aspect := w.aspect
	if aspect.Num > 1<<16-1 || aspect.Den > 1<<16-1 {
		aspect, _ = avutil.Reduce(int64(aspect.Num), int64(aspect.Den), 1<<16-1)
	}
	start, palette := len(out), colors(f)
	out = append(out, 10, 5, 1, byte(bits), 0, 0, 0, 0)
	for _, v := range []int{f.Width - 1, f.Height - 1, aspect.Num, aspect.Den} {
		out = binary.LittleEndian.AppendUint16(out, uint16(v))
	}
	small := make([]uint32, smallPalette)
	copy(small, palette)
	out = append(appendColors(out, small), 0, byte(planes))
	out = binary.LittleEndian.AppendUint16(out, uint16((rowSize+1)&^1))
	out = append(out, make([]byte, headerSize-(len(out)-start))...)

	for y := range f.Height {
		row := picture.Row(f, 0, y)[:rowSize*planes]
		for plane := range planes {
			out = appendPCXRow(out, row[plane:], planes, rowSize)
		}
	}
	if len(palette) == 256 {
		out = appendColors(append(out, 12), palette)
	}
	return out, nil
}

// appendColors writes the red, green and blue values of colors.
//
// Parameters:
//   - out: the function appends the values to it.
//   - palette: the colors.
func appendColors(out []byte, palette []uint32) []byte {
	for _, color := range palette {
		out = append(out, byte(color>>16), byte(color>>8), byte(color))
	}
	return out
}

// appendPCXRow compresses the values of a component. If their number is odd, the function adds a zero.
//
// Parameters:
//   - out: the function appends the result to it.
//   - row: the row, starting with the component.
//   - step: the distance between two values.
//   - count: the number of values.
func appendPCXRow(out, row []byte, step, count int) []byte {
	const longest, marker = 0x3F, 0xC0
	last, run := row[0], 0
	write := func() {
		if run != 1 || last >= marker {
			out = append(out, byte(marker|run))
		}
		out = append(out, last)
	}
	for i := range (count + 1) &^ 1 {
		value := byte(0)
		if i < count {
			value = row[i*step]
		}
		if value != last || run == longest {
			write()
			last, run = value, 0
		}
		run++
	}
	write()
	return out
}

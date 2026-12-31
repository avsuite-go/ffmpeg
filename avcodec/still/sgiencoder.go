// SGI image encoder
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

// Ported to Go from libavcodec/sgienc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "sgi", LongName: "SGI image", Options: []string{"rle"}}, picture.Formats(
		avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatRGB48LE, avutil.PixelFormatRGB48BE, avutil.PixelFormatRGBA64LE,
		avutil.PixelFormatRGBA64BE, avutil.PixelFormatGRAY16LE, avutil.PixelFormatGRAY16BE, avutil.PixelFormatGRAY8,
	), func(stream *avcodec.Parameters, options *avutil.Options) (picture.Writer, error) {
		return sgiWriter{hasRuns: options.Int("rle", 1, 0, 1) != 0}.write, picture.CheckSize(stream)
	})
}

// sgiWriter writes SGI files.
type sgiWriter struct{ hasRuns bool }

// write writes a file. Refer to [picture.Writer].
func (w sgiWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	const signature, headerSize = 474, 512
	d, big, start := f.PixelFormat.Descriptor(), binary.BigEndian, len(out)
	size, dimensions := d.Component[0].Depth/8, 3
	if d.Components == 1 {
		dimensions = 2
	}
	header := make([]byte, headerSize)
	big.PutUint16(header, signature)
	if header[3] = byte(size); w.hasRuns {
		header[2] = 1
	}
	for i, v := range []int{dimensions, f.Width, f.Height, d.Components} {
		big.PutUint16(header[4+2*i:], uint16(v))
	}
	big.PutUint32(header[16:], 1<<(8*size)-1)
	out = append(out, header...)

	rows, row := f.Height*d.Components, make([]byte, size*f.Width)
	tables := len(out) // The positions of all rows, and then the sizes.
	if w.hasRuns {
		out = append(out, make([]byte, 2*4*rows)...)
	}
	for i := range rows {
		sgiRow(row, f, i/f.Height, f.Height-1-i%f.Height)
		if !w.hasRuns {
			out = append(out, row...)
			continue
		}
		position := len(out)
		out = picture.AppendRuns(out, row, size, func(out []byte, count int, isRun bool) []byte {
			if !isRun {
				count |= 0x80
			}
			if size == 1 {
				return append(out, byte(count))
			}
			return big.AppendUint16(out, uint16(count))
		})
		big.PutUint32(out[tables+4*i:], uint32(position-start))
		big.PutUint32(out[tables+4*(rows+i):], uint32(len(out)-position))
	}
	return out, nil
}

// sgiRow gets the values of one component. Values with 16 bits get the big-endian order.
//
// Parameters:
//   - row: the destination.
//   - f: the frame.
//   - component: the number of the component.
//   - y: the number of the row.
func sgiRow(row []byte, f *avutil.Frame, component, y int) {
	d, src := f.PixelFormat.Descriptor(), picture.Row(f, 0, y)
	if d.Component[0].Depth == 8 {
		src = src[component:]
		for x := range row {
			row[x] = src[x*d.Components]
		}
		return
	}
	src, high := src[2*component:], 1
	if d.Flags&avutil.PixelBigEndian != 0 {
		high = 0
	}
	for x := range len(row) / 2 {
		value := src[2*x*d.Components:][:2]
		row[2*x], row[2*x+1] = value[high], value[1-high]
	}
}

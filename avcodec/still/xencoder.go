// XBM and XWD image encoders
// Copyright (c) 2012 Paul B Mahol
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

// Ported to Go from libavcodec/xbmenc.c and libavcodec/xwdenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"
	"fmt"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "xbm", LongName: "XBM (X BitMap) image"},
		picture.Formats(avutil.PixelFormatMONOWHITE), picture.Writer(writeXBM).Open)
	picture.RegisterWriter(avcodec.Descriptor{Name: "xwd", LongName: "XWD (X Window Dump) image"}, picture.Formats(
		avutil.PixelFormatBGRA, avutil.PixelFormatRGBA, avutil.PixelFormatARGB, avutil.PixelFormatABGR, avutil.PixelFormatRGB24,
		avutil.PixelFormatBGR24, avutil.PixelFormatRGB565BE, avutil.PixelFormatRGB565LE, avutil.PixelFormatBGR565BE,
		avutil.PixelFormatBGR565LE, avutil.PixelFormatRGB555BE, avutil.PixelFormatRGB555LE, avutil.PixelFormatBGR555BE,
		avutil.PixelFormatBGR555LE, avutil.PixelFormatRGB8, avutil.PixelFormatBGR8, avutil.PixelFormatRGB4BYTE, avutil.PixelFormatBGR4BYTE,
		avutil.PixelFormatPAL8, avutil.PixelFormatGRAY8, avutil.PixelFormatMONOWHITE,
	), picture.Writer(writeXWD).Open)
}

// writeXBM writes an XBM file, which is a part of a C program. Refer to [picture.Writer].
func writeXBM(out []byte, f *avutil.Frame) ([]byte, error) {
	const longestLine = 509 / 6 // The number of bytes that each C compiler accepts in a line.
	const digits = "0123456789ABCDEF"
	size := (f.Width + 7) / 8
	left, inLine := f.Height*size, 0
	out = fmt.Appendf(out, "#define image_width %d\n#define image_height %d\nstatic unsigned char image_bits[] = {\n", f.Width, f.Height)
	for y := range f.Height {
		for _, value := range picture.Row(f, 0, y)[:size] {
			value = bits.Reverse8(value)
			out = append(out, ' ', '0', 'x', digits[value>>4], digits[value&0xF])
			if left--; left == 0 {
				break
			}
			out = append(out, ',')
			if inLine++; inLine == min(size, longestLine) {
				out, inLine = append(out, '\n'), 0
			}
		}
	}
	return append(out, "\n };\n"...), nil
}

// layoutOfXWD returns the properties of a pixel format in a file. It is the opposite of [xwdLayout.format].
//
// Parameters:
//   - format: the pixel format.
func layoutOfXWD(format avutil.PixelFormat) (l xwdLayout, class xwdClass, green uint32) {
	for l, formats := range xwdColors {
		for order, f := range formats {
			// There are two layouts for the formats with 24 bits. FFmpeg uses the one in which the high bits are red.
			if f != format || l.bits == 24 && l.red != 0xFF0000 {
				continue
			}
			if l.bigEndian = order == 0; l.depth == 0 {
				l.depth = 24
			}
			green := uint32(0xFF00)
			if l.bits == 16 {
				green = 0xFFFF >> (16 - l.depth) &^ (l.red | l.blue)
			}
			return l, xwdTrueColor, green
		}
	}
	switch format {
	case avutil.PixelFormatMONOWHITE:
		return xwdLayout{bits: 1, depth: 1, bigEndian: true}, xwdStaticGray, 0
	case avutil.PixelFormatGRAY8:
		return xwdLayout{bits: 8, depth: 8}, xwdStaticGray, 0
	}
	return xwdLayout{bits: 8, depth: format.Descriptor().BitsPerPixel()}, xwdPseudoColor, 0
}

// writeXWD writes an XWD file. Refer to [picture.Writer].
func writeXWD(out []byte, f *avutil.Frame) ([]byte, error) {
	const windowName = "lavcxwdenc\x00"
	const allColors, padding = 7, 0
	l, class, green := layoutOfXWD(f.PixelFormat)
	var palette []uint32
	if class == xwdPseudoColor {
		palette = colors(f)
	}
	pad, order, bitOrder := 8, 0, 0
	switch l.bits {
	case 16:
		pad = 16
	case 24, 32:
		pad = 32
	case 1:
		bitOrder = 1
	}
	if l.bigEndian {
		order = 1
	}
	rowSize, aligned := (l.bits*f.Width+7)/8, (l.bits*f.Width+pad-1)/pad*pad/8
	big := binary.BigEndian
	for _, v := range []int{
		xwdHeaderSize + len(windowName), xwdVersion, xwdPixels, l.depth, f.Width, f.Height, 0, order, 32, bitOrder, pad, l.bits, aligned, int(class),
		int(l.red), int(green), int(l.blue), 8, len(palette), len(palette), f.Width, f.Height, 0, 0, 0,
	} {
		out = big.AppendUint32(out, uint32(v))
	}
	out = append(out, windowName...)
	for i, color := range palette {
		out = big.AppendUint32(out, uint32(i))
		out = append(out, byte(color>>16), 0, byte(color>>8), 0, byte(color), 0, allColors, padding)
	}
	return picture.AppendRows(out, f, rowSize, aligned, false), nil
}

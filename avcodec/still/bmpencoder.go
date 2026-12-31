// BMP image encoder
// Copyright (c) 2006, 2007 Michel Bardiaux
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

// Ported to Go from libavcodec/bmpenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "bmp", LongName: "BMP (Windows and OS/2 bitmap)"}, picture.Formats(
		avutil.PixelFormatBGRA, avutil.PixelFormatBGR24, avutil.PixelFormatRGB565LE, avutil.PixelFormatRGB555LE, avutil.PixelFormatRGB444LE,
		avutil.PixelFormatRGB8, avutil.PixelFormatBGR8, avutil.PixelFormatRGB4BYTE, avutil.PixelFormatBGR4BYTE, avutil.PixelFormatGRAY8,
		avutil.PixelFormatPAL8, avutil.PixelFormatMONOBLACK,
	), func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
		stream.BitsPerCodedSample = bmpBits(stream.PixelFormat)
		return writeBMP, nil
	})
}

// bmpBits returns the number of bits of a pixel in the file.
//
// Parameters:
//   - format: the pixel format.
func bmpBits(format avutil.PixelFormat) int {
	if format == avutil.PixelFormatMONOBLACK {
		return 1
	}
	return 8 * format.Descriptor().Component[0].Step
}

// colors returns the palette of a picture. It is empty if the pixels do not have the numbers of colors.
//
// Parameters:
//   - f: the frame.
func colors(f *avutil.Frame) []uint32 {
	switch f.PixelFormat {
	case avutil.PixelFormatPAL8:
		return picture.Palette(f)[:256]
	case avutil.PixelFormatMONOBLACK:
		return []uint32{0, 0xFFFFFF}
	}
	if palette, ok := avutil.SystematicPalette(f.PixelFormat); ok {
		return palette[:]
	}
	return nil
}

// writeBMP writes a file. Refer to [picture.Writer].
func writeBMP(out []byte, f *avutil.Frame) ([]byte, error) {
	const infoSize = 40
	table, compression, bits := colors(f), bmpRGB, bmpBits(f.PixelFormat)
	if f.PixelFormat == avutil.PixelFormatRGB565LE || f.PixelFormat == avutil.PixelFormatRGB444LE {
		for masks, format := range bmpMasks[bits] {
			if format == f.PixelFormat {
				table, compression = masks[:], bmpBitFields
			}
		}
	}
	rowSize := (f.Width*bits + 7) / 8
	aligned := (rowSize + 3) &^ 3
	start, imageSize := bmpFileHeader+infoSize+4*len(table), f.Height*aligned

	little := binary.LittleEndian
	out = little.AppendUint32(append(out, "BM"...), uint32(start+imageSize))
	out = little.AppendUint32(append(out, 0, 0, 0, 0), uint32(start))
	for _, v := range []int{infoSize, f.Width, f.Height, 1 | bits<<16, int(compression), imageSize, 0, 0, 0, 0} {
		out = little.AppendUint32(out, uint32(v))
	}
	for _, color := range table {
		out = little.AppendUint32(out, color&0xFFFFFF)
	}
	return picture.AppendRows(out, f, rowSize, aligned, true), nil
}

// PNM, PAM, PFM and PHM image encoders
// Copyright (c) 2002, 2003 Fabrice Bellard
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

// Ported to Go from libavcodec/pnmenc.c and libavcodec/pamenc.c in FFmpeg 9.1.

package pnm

import (
	"encoding/binary"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/half"
)

func init() {
	for name, e := range map[string]struct {
		write   picture.Writer
		support avcodec.VideoSupport
	}{
		"pbm":    {writeSamples, picture.Formats(avutil.PixelFormatMONOWHITE)},
		"pgm":    {writeSamples, picture.Formats(avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY16BE)},
		"ppm":    {writeSamples, picture.Formats(avutil.PixelFormatRGB24, avutil.PixelFormatRGB48BE)},
		"pgmyuv": {writePlanes, picture.Formats(avutil.PixelFormatYUV420P, avutil.PixelFormatYUV420P16BE)},
		"pfm": {writeFloats, picture.Formats(avutil.PixelFormatGBRPF32LE, avutil.PixelFormatGRAYF32LE, avutil.PixelFormatGBRPF32BE,
			avutil.PixelFormatGRAYF32BE)},
		"phm": {writeHalfFloats, picture.Formats(avutil.PixelFormatGBRPF32LE, avutil.PixelFormatGRAYF32LE)},
		"pam": {writePAM, picture.Formats(
			avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatRGB48BE, avutil.PixelFormatRGBA64BE, avutil.PixelFormatGRAY8,
			avutil.PixelFormatYA8, avutil.PixelFormatGRAY16BE, avutil.PixelFormatYA16BE, avutil.PixelFormatMONOBLACK,
		)},
	} {
		picture.RegisterWriter(avcodec.Descriptor{Name: name, LongName: longNames[name]}, e.support, e.write.Open)
	}
}

// writeSamples writes a file with one plane of integers. Refer to [picture.Writer].
func writeSamples(out []byte, f *avutil.Frame) ([]byte, error) {
	d, kind := f.PixelFormat.Descriptor(), '5'
	switch {
	case d.Component[0].Depth == 1:
		kind = '4'
	case d.Components == 3:
		kind = '6'
	}
	out = fmt.Appendf(out, "P%c\n%d %d\n", kind, f.Width, f.Height)
	if kind != '4' {
		out = fmt.Appendf(out, "%d\n", 1<<d.Component[0].Depth-1)
	}
	size := (f.Width*d.BitsPerPixel() + 7) / 8
	return picture.AppendRows(out, f, size, size, false), nil
}

// writePlanes writes a gray image with the three planes of a picture. The rows of the two color planes are adjacent. Refer to [picture.Writer].
func writePlanes(out []byte, f *avutil.Frame) ([]byte, error) {
	if f.Width&1 != 0 || f.Height&1 != 0 {
		return out, picture.Unsupported("odd size")
	}
	depth := f.PixelFormat.Descriptor().Component[0].Depth
	size := f.Width * depth / 8
	out = fmt.Appendf(out, "P5\n%d %d\n%d\n", f.Width, f.Height*3/2, 1<<depth-1)
	out = picture.AppendRows(out, f, size, size, false)
	for y := range f.Height / 2 {
		out = append(out, picture.Row(f, 1, y)[:size/2]...)
		out = append(out, picture.Row(f, 2, y)[:size/2]...)
	}
	return out, nil
}

// appendFloatHeader writes the header of a file with floating point numbers.
//
// Parameters:
//   - out: the function appends the header to it.
//   - f: the frame.
//   - color, gray: the types of the file for these pictures.
func appendFloatHeader(out []byte, f *avutil.Frame, color, gray byte) []byte {
	d, kind, order := f.PixelFormat.Descriptor(), color, "-1.000000"
	if d.Components == 1 {
		kind = gray
	}
	if d.Flags&avutil.PixelBigEndian != 0 {
		order = "1.000000"
	}
	return fmt.Appendf(out, "P%c\n%d %d\n%s\n", kind, f.Width, f.Height, order)
}

// colorRows returns a row of each component, with red first.
//
// Parameters:
//   - f: the frame.
//   - y: the number of the row.
func colorRows(f *avutil.Frame, y int) [][]byte {
	if d := f.PixelFormat.Descriptor(); d.Components == 1 {
		return [][]byte{picture.Row(f, 0, y)}
	}
	return [][]byte{picture.Row(f, 2, y), picture.Row(f, 0, y), picture.Row(f, 1, y)}
}

// writeFloats writes a PFM file. It starts with the lowest row. Refer to [picture.Writer].
func writeFloats(out []byte, f *avutil.Frame) ([]byte, error) {
	out = appendFloatHeader(out, f, 'F', 'f')
	return appendColorRows(out, f, 4, func(dst, row []byte, step int) {
		for i := range len(row) / 4 {
			binary.LittleEndian.PutUint32(dst[i*step:], binary.LittleEndian.Uint32(row[i*4:]))
		}
	}, true), nil
}

// writeHalfFloats writes a PHM file. Refer to [picture.Writer].
func writeHalfFloats(out []byte, f *avutil.Frame) ([]byte, error) {
	out = appendFloatHeader(out, f, 'H', 'h')
	return appendColorRows(out, f, 2, func(dst, row []byte, step int) {
		for i, v := range avutil.View[float32](row) {
			binary.LittleEndian.PutUint16(dst[i*step:], half.Truncate(v))
		}
	}, false), nil
}

// appendColorRows writes the pixels of a picture with floating point numbers.
//
// Parameters:
//   - out: the function appends the pixels to it.
//   - f: the frame.
//   - size: the number of bytes of a value in the file.
//   - put: writes the values of a component. The parameter step is the number of bytes from one value to the next in the file.
//   - isFlipped: start with the lowest row.
func appendColorRows(out []byte, f *avutil.Frame, size int, put func(dst, row []byte, step int), isFlipped bool) []byte {
	step, start := size*f.PixelFormat.Descriptor().Components, len(out)
	out = append(out, make([]byte, step*f.Width*f.Height)...)
	for i := range f.Height {
		y := i
		if isFlipped {
			y = f.Height - 1 - i
		}
		for c, row := range colorRows(f, y) {
			put(out[start+i*step*f.Width+c*size:], row[:4*f.Width], step)
		}
	}
	return out
}

// writePAM writes a PAM file. Refer to [picture.Writer].
func writePAM(out []byte, f *avutil.Frame) ([]byte, error) {
	d := f.PixelFormat.Descriptor()
	kind := [...]string{"GRAYSCALE", "GRAYSCALE_ALPHA", "RGB", "RGB_ALPHA"}[d.Components-1]
	isBlackAndWhite := f.PixelFormat == avutil.PixelFormatMONOBLACK
	if isBlackAndWhite {
		kind = "BLACKANDWHITE"
	}
	out = fmt.Appendf(out, "P7\nWIDTH %d\nHEIGHT %d\nDEPTH %d\nMAXVAL %d\nTUPLTYPE %s\nENDHDR\n",
		f.Width, f.Height, d.Components, 1<<d.Component[0].Depth-1, kind)
	if !isBlackAndWhite {
		size := f.Width * d.BitsPerPixel() / 8
		return picture.AppendRows(out, f, size, size, false), nil
	}
	for y := range f.Height {
		row := picture.Row(f, 0, y)
		for x := range f.Width {
			out = append(out, row[x/8]>>(7-x%8)&1)
		}
	}
	return out, nil
}

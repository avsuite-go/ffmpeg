// Targa image encoder
// Copyright (c) 2007 Bobby Bingham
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

// Ported to Go from libavcodec/targaenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "targa", LongName: "Truevision Targa image", Options: []string{"rle"}}, picture.Formats(
		avutil.PixelFormatBGR24, avutil.PixelFormatBGRA, avutil.PixelFormatRGB555LE, avutil.PixelFormatGRAY8, avutil.PixelFormatPAL8,
	), func(stream *avcodec.Parameters, options *avutil.Options) (picture.Writer, error) {
		return targaWriter{hasRuns: options.Int("rle", 1, 0, 1) != 0}.write, picture.CheckSize(stream)
	})
}

// These are types of a Targa picture.
const (
	targaPalette = 1
	targaColors  = 2
)

// targaWriter writes Targa files.
type targaWriter struct{ hasRuns bool }

// write writes a file. Refer to [picture.Writer].
func (w targaWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	const headerSize = 18
	little, start := binary.LittleEndian, len(out)
	size := f.PixelFormat.Descriptor().Component[0].Step
	header := [headerSize]byte{2: targaColors, 16: byte(8 * size), 17: targaTopToBottom}
	little.PutUint16(header[12:], uint16(f.Width))
	little.PutUint16(header[14:], uint16(f.Height))
	var palette []byte
	switch f.PixelFormat {
	case avutil.PixelFormatBGRA:
		header[17] |= 8 // The number of bits for the alpha value.
	case avutil.PixelFormatGRAY8:
		header[2] = targaGray
	case avutil.PixelFormatPAL8:
		header[1], header[2], header[6], header[7] = 1, targaPalette, 1, 24 // The palette has 256 colors with 24 bits.
		if transparent := hasTransparentColor(picture.Palette(f)[:256]); transparent {
			header[7] = 32
		}
		for _, color := range picture.Palette(f)[:256] {
			palette = little.AppendUint32(palette, color)[:len(palette)+int(header[7])/8]
		}
	}
	out = append(append(out, header[:]...), palette...)

	image := len(out)
	limit, _ := avutil.ImageSize(f.PixelFormat, f.Width, f.Height)
	if w.hasRuns {
		out = appendTargaRuns(out, f, size, limit)
	}
	if w.hasRuns && len(out)-image <= limit {
		out[start+2] |= targaCompressed
	} else {
		out = picture.AppendRows(out[:image], f, size*f.Width, size*f.Width, false)
	}
	return append(out, "\x00\x00\x00\x00\x00\x00\x00\x00TRUEVISION-XFILE.\x00"...), nil
}

// hasTransparentColor tells if a palette has a color that is not opaque.
//
// Parameters:
//   - palette: the colors.
func hasTransparentColor(palette []uint32) bool {
	for _, color := range palette {
		if color < picture.Opaque {
			return true
		}
	}
	return false
}

// appendTargaRuns compresses the rows of a picture.
//
// Parameters:
//   - out: the function appends the result to it.
//   - f: the frame.
//   - size: the number of bytes of a pixel.
//   - limit: the function stops if the result is larger.
func appendTargaRuns(out []byte, f *avutil.Frame, size, limit int) []byte {
	start := len(out)
	for y := 0; y < f.Height && len(out)-start <= limit; y++ {
		out = picture.AppendRuns(out, picture.Row(f, 0, y)[:size*f.Width], size, func(out []byte, count int, isRun bool) []byte {
			if isRun {
				count |= 0x80
			}
			return append(out, byte(count-1))
		})
	}
	return out
}

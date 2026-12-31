// Sun Rasterfile image encoder
// Copyright (c) 2012 Aneesh Dogra (lionaneesh) <lionaneesh@gmail.com>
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

// Ported to Go from libavcodec/sunrastenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "sunrast", LongName: "Sun Rasterfile image", Options: []string{"rle"}}, picture.Formats(
		avutil.PixelFormatBGR24, avutil.PixelFormatPAL8, avutil.PixelFormatGRAY8, avutil.PixelFormatMONOWHITE,
	), func(_ *avcodec.Parameters, options *avutil.Options) (picture.Writer, error) {
		return sunWriter{hasRuns: options.Int("rle", 1, 0, 1) != 0}.write, nil
	})
}

// sunWriter writes Sun Rasterfiles.
type sunWriter struct{ hasRuns bool }

// write writes a file. Refer to [picture.Writer].
func (w sunWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	const uncompressed, palettePlanes, sizePosition = 1, 1, 16
	big, start, bits, kind := binary.BigEndian, len(out), f.PixelFormat.Descriptor().BitsPerPixel(), uncompressed
	if w.hasRuns {
		kind = sunCompressed
	}
	var palette []byte
	paletteKind := 0
	if f.PixelFormat == avutil.PixelFormatPAL8 {
		paletteKind = palettePlanes
		for shift := 16; shift >= 0; shift -= 8 {
			for _, color := range picture.Palette(f)[:256] {
				palette = append(palette, byte(color>>shift))
			}
		}
	}
	for _, v := range []int{sunSignature, f.Width, f.Height, bits, 0, kind, paletteKind, len(palette)} {
		out = big.AppendUint32(out, uint32(v))
	}
	out = append(out, palette...)
	image, rowSize := len(out), (bits*f.Width+7)/8
	if w.hasRuns {
		out = appendSunRuns(out, f, rowSize)
	} else {
		out = picture.AppendRows(out, f, rowSize, rowSize+rowSize&1, false)
	}
	big.PutUint32(out[start+sizePosition:], uint32(len(out)-image))
	return out, nil
}

// appendSunRuns compresses the rows of a picture. If a row has an odd number of bytes, the function writes the last one again. A run can
// continue in the next row.
//
// Parameters:
//   - out: the function appends the result to it.
//   - f: the frame.
//   - size: the number of bytes of a row.
func appendSunRuns(out []byte, f *avutil.Frame, size int) []byte {
	const longest = 256
	last, run := byte(0), 0
	write := func() {
		switch {
		case run > 2 || run > 0 && last == sunRun:
			if out = append(out, sunRun, byte(run-1)); run > 1 {
				out = append(out, last)
			}
		case run == 2:
			out = append(out, last, last)
		case run == 1:
			out = append(out, last)
		}
	}
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:size]
		for i := range size + size&1 {
			value := row[min(i, size-1)]
			if value != last || run == longest {
				write()
				last, run = value, 0
			}
			run++
		}
	}
	write()
	return out
}

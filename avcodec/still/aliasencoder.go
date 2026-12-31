// Alias PIX image encoder
// Copyright (c) 2014 Vittorio Giovara <vittorio.giovara@gmail.com>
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

// Ported to Go from libavcodec/aliaspixenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "alias_pix", LongName: "Alias/Wavefront PIX image"},
		picture.Formats(avutil.PixelFormatBGR24, avutil.PixelFormatGRAY8),
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
			return writeAlias, picture.CheckSize(stream)
		})
}

// writeAlias writes an Alias PIX file. Refer to [picture.Writer].
func writeAlias(out []byte, f *avutil.Frame) ([]byte, error) {
	const longest = 255
	size := f.PixelFormat.Descriptor().Components
	for _, v := range []int{f.Width, f.Height, 0, 0, 8 * size} {
		out = binary.BigEndian.AppendUint16(out, uint16(v))
	}
	for y := range f.Height {
		for row := picture.Row(f, 0, y)[:f.Width*size]; len(row) > 0; {
			end, limit := size, min(len(row), longest*size)
			for end < limit && string(row[end:end+size]) == string(row[:size]) {
				end += size
			}
			out = append(append(out, byte(end/size)), row[:size]...)
			row = row[end:]
		}
	}
	return out, nil
}

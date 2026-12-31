// Vizrt Binary Image encoder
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

// Ported to Go from libavcodec/vbnenc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/texture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "vbn", LongName: "Vizrt Binary Image", Options: []string{"format"}},
		picture.Formats(avutil.PixelFormatRGBA, avutil.PixelFormatRGB24), openVBN)
}

// openVBN makes the function that writes VBN pictures. Refer to [picture.OpenWriter].
func openVBN(stream *avcodec.Parameters, options *avutil.Options) (picture.Writer, error) {
	const raw, dxt1, dxt5 = 0, 2, 3
	format := options.NamedInt("format", dxt5, raw, dxt5, map[string]int{"raw": raw, "dxt1": dxt1, "dxt5": dxt5})
	appendBlock := (*texture.Pixels).AppendDXT5
	switch format {
	case raw:
		appendBlock = nil
	case dxt1:
		appendBlock = (*texture.Pixels).AppendDXT1
	case dxt5:
	default:
		return nil, picture.Unsupported("texture format")
	}
	if format != raw {
		if stream.PixelFormat != avutil.PixelFormatRGBA {
			return nil, picture.Unsupported("pixel format. Compressed textures need rgba")
		}
		if stream.Width%texture.Size != 0 || stream.Height%texture.Size != 0 {
			return nil, picture.Unsupported("size that is not a multiple of 4")
		}
	}
	return func(out []byte, f *avutil.Frame) ([]byte, error) {
		header := len(out)
		out = append(out, make([]byte, vbnHeaderSize)...)
		// The picture starts with the lowest row.
		components, colors := 4, 5
		if f.PixelFormat == avutil.PixelFormatRGB24 {
			components, colors = 3, 3
		}
		if appendBlock == nil {
			size := components * f.Width
			out = picture.AppendRows(out, f, size, size, true)
		} else {
			var block texture.Pixels
			for y := 0; y < f.Height; y += texture.Size {
				for x := 0; x < f.Width; x += texture.Size {
					block.Load(f, x, y, true)
					out = appendBlock(&block, out)
				}
			}
		}
		const signature, major, minor, secondSize = 0x900DF11E, 3, 4, 64
		size := uint32(len(out) - header - vbnHeaderSize)
		fields := []uint32{signature, major, minor, uint32(f.Width), uint32(f.Height), uint32(components), uint32(format), uint32(colors), 0, size}
		for i, v := range fields {
			binary.LittleEndian.PutUint32(out[header+4*i:], v)
		}
		binary.LittleEndian.PutUint32(out[header+secondSize:], size)
		return out, nil
	}, nil
}

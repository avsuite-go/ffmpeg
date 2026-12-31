// QOI image encoder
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

// Ported to Go from libavcodec/qoienc.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "qoi", LongName: "QOI (Quite OK Image format) image"},
		picture.Formats(avutil.PixelFormatRGBA, avutil.PixelFormatRGB24),
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
			return qoiWriter{isLinear: stream.Color.Transfer == avutil.TransferLinear}.write, nil
		})
}

// qoiHash returns the position of a color in the list of the last colors.
//
// Parameters:
//   - p: the red, green, blue and alpha values.
func qoiHash(p [4]byte) byte { return (p[0]*3 + p[1]*5 + p[2]*7 + p[3]*11) % 64 }

// These are the types of the codes. The low 6 bits have a value.
const (
	qoiIndex = 0x00
	qoiSmall = 0x40
	qoiLuma  = 0x80
	qoiRun   = 0xC0
	qoiRGB   = 0xFE
	qoiRGBA  = 0xFF
)

// qoiWriter writes QOI files.
type qoiWriter struct{ isLinear bool }

// write writes a file. Refer to [picture.Writer].
func (w qoiWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	const longestRun = 62
	channels, transfer := f.PixelFormat.Descriptor().Components, byte(0)
	if w.isLinear {
		transfer = 1
	}
	out = binary.BigEndian.AppendUint32(append(out, "qoif"...), uint32(f.Width))
	out = append(binary.BigEndian.AppendUint32(out, uint32(f.Height)), byte(channels), transfer)

	var recent [64][4]byte
	last, run := [4]byte{3: 0xFF}, 0
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:f.Width*channels]
		for ; len(row) >= channels; row = row[channels:] {
			p := [4]byte{row[0], row[1], row[2], 0xFF}
			if channels == 4 {
				p[3] = row[3]
			}
			if p == last {
				if run++; run == longestRun {
					out = append(out, byte(qoiRun|run-1))
					run = 0
				}
				continue
			}
			if run > 0 {
				out = append(out, byte(qoiRun|run-1))
				run = 0
			}
			if i := qoiHash(p); recent[i] == p {
				out = append(out, qoiIndex|i)
			} else {
				recent[i] = p
				out = appendQOI(out, p, last)
			}
			last = p
		}
	}
	if run > 0 {
		out = append(out, byte(qoiRun|run-1))
	}
	return append(out, 0, 0, 0, 0, 0, 0, 0, 1), nil
}

// appendQOI writes a pixel that is not in the list of the last colors.
//
// Parameters:
//   - out: the function appends the code to it.
//   - p: the pixel.
//   - last: the pixel before it.
func appendQOI(out []byte, p, last [4]byte) []byte {
	if p[3] != last[3] {
		return append(out, qoiRGBA, p[0], p[1], p[2], p[3])
	}
	// The numbers in the code are not negative. A difference that is too small becomes a large number.
	red, green, blue := p[0]-last[0], p[1]-last[1], p[2]-last[2]
	if red+2 < 4 && green+2 < 4 && blue+2 < 4 {
		return append(out, qoiSmall|(red+2)<<4|(green+2)<<2|(blue+2))
	}
	if red, blue := red-green+8, blue-green+8; green+32 < 64 && red < 16 && blue < 16 {
		return append(out, qoiLuma|(green+32), red<<4|blue)
	}
	return append(out, qoiRGB, p[0], p[1], p[2])
}

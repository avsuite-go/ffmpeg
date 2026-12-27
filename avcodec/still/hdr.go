// HDR pictures (Radiance)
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

// Ported to Go from libavcodec/hdrdec.c in FFmpeg 9.1.

package still

import (
	"bytes"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/cscan"
)

const (
	hdrLine        = 512    // The largest number of characters in a line, with the last zero.
	hdrLeastPacked = 8      // The smallest width for the new type of compression.
	hdrMostPacked  = 0x7FFF // The largest width for the new type of compression.
)

// hdrScale gives the factor for each value of the common exponent.
var hdrScale = func() (scale [256]float32) {
	for i := range scale[1:] {
		scale[i+1] = float32(math.Ldexp(1, i+1-128-8))
	}
	return scale
}()

// readHDRLine reads a line of the header. The line contains its last character. It is empty at the end of the data.
//
// Parameters:
//   - r: the file.
func readHDRLine(r *bitio.Bytes) string {
	size := r.Left()
	if i := bytes.IndexByte(r.Rest(), '\n'); i >= 0 {
		size = i + 1
	}
	line := r.Next(size)
	line, _, _ = bytes.Cut(line[:min(size, hdrLine-1)], []byte{0})
	return string(line)
}

// hdrSizes has the forms of the line with the size. The first number is the height if the first letter is Y.
var hdrSizes = []string{
	"-Y %d +X %d\n", "+Y %d +X %d\n", "-Y %d -X %d\n", "+Y %d -X %d\n", "-X %d +Y %d\n", "+X %d +Y %d\n", "-X %d -Y %d\n", "+X %d -Y %d\n",
}

// readHDR reads a Radiance file. As in FFmpeg, the picture always starts at the top left. Refer to [picture.Function].
func readHDR(b *picture.Base, data []byte) (*avutil.Frame, error) {
	r := bitio.NewBytes(data)
	if line := readHDRLine(&r); line != "#?RADIANCE\n" && line != "#?RGBE\n" {
		return nil, picture.Invalid("signature")
	}
	for line := "\n "; line != "" && line != "\n"; {
		line = readHDRLine(&r)
		var aspect float32
		if cscan.Scan(line, "PIXASPECT=%f\n", &aspect) == 1 {
			ratio := avutil.FromFloat(float64(aspect), 4096)
			b.Stream.SampleAspect = avutil.Rational{Num: ratio.Den, Den: ratio.Num}
		}
	}
	line, width, height := readHDRLine(&r), 0, 0
	for _, format := range hdrSizes {
		first, second := &height, &width
		if format[1] == 'X' {
			first, second = &width, &height
		}
		if cscan.Scan(line, format, first, second) == 2 {
			break
		}
	}
	if r.Left() < height*4 {
		return nil, picture.Invalid("size of the image")
	}
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	b.Stream.PixelFormat = avutil.PixelFormatGBRPF32LE
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	row := make([]byte, 4*width)
	for y := range height {
		clear(row)
		if !readHDRRow(&r, row) {
			f.Release()
			return nil, picture.Invalid("row of the image")
		}
		var planes [3][]float32
		for i := range planes {
			planes[i] = avutil.View[float32](picture.Row(f, i, y))[:width]
		}
		green, blue, red := planes[0], planes[1], planes[2]
		for x := range green {
			p := row[4*x : 4*x+4]
			scale := hdrScale[p[3]]
			red[x], green[x], blue[x] = float32(p[0])*scale, float32(p[1])*scale, float32(p[2])*scale
		}
	}
	return f, nil
}

// readHDRRow reads a row of pixels. A pixel has the values for red, green and blue, and a common exponent. The result is false if the
// data is damaged.
//
// Parameters:
//   - r: the file at the position of the row.
//   - row: the destination. All its bytes are zero.
func readHDRRow(r *bitio.Bytes, row []byte) bool {
	width := len(row) / 4
	if width < hdrLeastPacked || width > hdrMostPacked || r.PeekByte() != 2 {
		return readOldHDRRow(r, row, 0)
	}
	row[0], row[1], row[2], row[3] = r.Byte(), r.Byte(), r.Byte(), r.Byte()
	if row[1] != 2 || row[2]&0x80 != 0 {
		return readOldHDRRow(r, row, 1)
	}
	// The row has all the red values, then all the green values, and so on.
	for component := range 4 {
		for x := component; x < len(row) && r.Left() > 0; {
			count, isRun, value := int(r.Byte()), false, byte(0)
			if count > 128 {
				count, isRun, value = count&127, true, r.Byte()
			}
			for ; count > 0 && x < len(row); count-- {
				if !isRun {
					value = r.Byte()
				}
				row[x] = value
				x += 4
			}
		}
	}
	return true
}

// readOldHDRRow reads the pixels of a row in the first version of the format. A pixel with the colors 1, 1 and 1 repeats the last
// pixel.
//
// Parameters:
//   - r: the file.
//   - row: the destination.
//   - done: the number of pixels that the row has already.
func readOldHDRRow(r *bitio.Bytes, row []byte, done int) bool {
	at, shift := 4*done, 0
	for at < len(row) && shift <= 16 {
		if r.Left() < 4 {
			return false
		}
		p := row[at : at+4]
		if r.Read(p); p[0] != 1 || p[1] != 1 || p[2] != 1 {
			at += 4
			shift = 0
			continue
		}
		// As in FFmpeg, a run at the start of a row has no effect.
		for i := int(p[3]) << shift; i > 0 && at < len(row) && at >= 4; i-- {
			copy(row[at:at+4], row[at-4:])
			at += 4
		}
		shift += 8
	}
	return true
}

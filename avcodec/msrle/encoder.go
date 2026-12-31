// Microsoft RLE encoder
// Copyright (c) 2023 Tomas Härdin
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

// Ported to Go from libavcodec/msrleenc.c in FFmpeg 9.1.

package msrle

import (
	"bytes"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "msrle", LongName: "Microsoft RLE", Options: []string{"g"}},
		picture.Formats(avutil.PixelFormatPAL8), openCoder)
}

const (
	longest    = 255 // The largest number in one instruction.
	longestRaw = 254 // The largest even number of pixels without compression in one instruction.
	worthy     = 5   // It is not better to skip fewer pixels.
	worthyRun  = 3   // It is not better to repeat fewer pixels.
	worthyRows = 4   // An instruction that skips fewer rows is not smaller than the ends of these rows.
)

// coder makes Microsoft RLE packets. A packet has instructions for the pixels that are not the same as in the previous picture.
type coder struct {
	data        []byte
	previous    *avutil.Frame
	keyDistance int
	sinceKey    int // The number of packets since the last independent packet.
}

// openCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	e.Parameters.BitsPerCodedSample = 8
	c := &coder{keyDistance: options.Int("g", 12, math.MinInt32, math.MaxInt32)}
	e.New = func() picture.Coder { return c }
	return e, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	out.SideData.Set(avcodec.SidePalette, bytes.Clone(avutil.Bytes(picture.Palette(f)[:256])))
	c.data = out.Data
	if c.sinceKey == 0 {
		for y := f.Height - 1; y >= 0; y-- {
			c.addPixels(picture.Row(f, 0, y)[:f.Width])
			c.data = append(c.data, 0, endOfRow)
		}
	} else {
		out.Dependent = c.addChanges(f)
	}
	out.Data = append(c.data, 0, endOfPicture)
	if !out.Dependent {
		c.sinceKey = 0
	}
	if c.sinceKey++; c.sinceKey >= c.keyDistance {
		c.sinceKey = 0
	}
	c.Close()
	c.previous = f.Share()
	return nil
}

// Close implements [avcodec.Closer].
func (c *coder) Close() {
	if c.previous != nil {
		c.previous.Release()
		c.previous = nil
	}
}

// addChanges writes the pixels that change. The result is false if the packet has all pixels.
//
// Parameters:
//   - f: the frame.
func (c *coder) addChanges(f *avutil.Frame) (isDependent bool) {
	rows := 0 // The number of rows before the current row that do not change.
	for y := f.Height - 1; y >= 0; y-- {
		row, previous := picture.Row(f, 0, y)[:f.Width], picture.Row(c.previous, 0, y)[:f.Width]
		if len(row) >= worthy && bytes.Equal(row, previous) {
			isDependent = true
			rows++
			c.data = append(c.data, 0, endOfRow)
			continue
		}
		c.joinRows(rows)
		rows = 0
		isDependent = c.addRow(row, previous) || isDependent
		c.data = append(c.data, 0, endOfRow)
	}
	c.joinRows(rows)
	return isDependent
}

// addRow writes the pixels of a row that change. The result is true if the function skips some pixels.
//
// Parameters:
//   - row: the row.
//   - previous: the same row of the previous picture.
func (c *coder) addRow(row, previous []byte) (hasSkips bool) {
	start, same := 0, 0 // The first pixel that is not in the data yet, and the number of equal pixels before the current pixel.
	for x, v := range row {
		if v == previous[x] {
			same++
			continue
		}
		if same >= worthy {
			c.addPixels(row[start : x-same])
			c.skip(same)
			start, hasSkips = x, true
		}
		same = 0
	}
	if same >= worthy {
		c.addPixels(row[start : len(row)-same])
		return true
	}
	c.addPixels(row[start:])
	return hasSkips
}

// addPixels writes pixels as runs and as pixels without compression.
//
// Parameters:
//   - row: the pixels.
func (c *coder) addPixels(row []byte) {
	start := 0 // The first pixel that is not in the data yet.
	for x := 0; x < len(row); {
		end := x + 1
		for end < len(row) && row[end] == row[x] {
			end++
		}
		if end-x >= worthyRun {
			c.addRaw(row[start:x])
			c.repeat(end-x, row[x])
			start = end
		}
		x = end
	}
	c.addRaw(row[start:])
}

// repeat writes a run.
//
// Parameters:
//   - count: the number of pixels.
//   - color: the color.
func (c *coder) repeat(count int, color byte) {
	for ; count > 0; count -= longest {
		c.data = append(c.data, byte(min(count, longest)), color)
	}
}

// addRaw writes pixels without compression.
//
// Parameters:
//   - pixels: the pixels.
func (c *coder) addRaw(pixels []byte) {
	for len(pixels) >= worthyRun {
		count := min(len(pixels), longestRaw)
		c.data = append(append(c.data, 0, byte(count)), pixels[:count]...)
		if pixels = pixels[count:]; count&1 != 0 {
			c.data = append(c.data, 0) // The size is a multiple of two bytes.
		}
	}
	for _, color := range pixels { // The instruction for pixels without compression cannot have one or two pixels.
		c.repeat(1, color)
	}
}

// skip moves the position to the right.
//
// Parameters:
//   - count: the number of pixels.
func (c *coder) skip(count int) {
	for ; count > 0; count -= longest {
		c.data = append(c.data, 0, move, byte(min(count, longest)), 0)
	}
}

// joinRows replaces the ends of rows without other data by instructions that skip rows, if this makes the packet smaller.
//
// Parameters:
//   - rows: the number of rows. Their ends are the last bytes of the data.
func (c *coder) joinRows(rows int) {
	if rows < worthyRows {
		return
	}
	c.data = c.data[:len(c.data)-2*rows]
	for rows--; rows > 0; rows -= longest { // The end of the row is one of the rows.
		c.data = append(c.data, 0, move, 0, byte(min(rows, longest)))
	}
	c.data = append(c.data, 0, endOfRow)
}

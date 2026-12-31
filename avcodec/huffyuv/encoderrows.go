// Rows of the HuffYUV encoder
// Copyright (c) 2002-2014 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/huffyuvenc.c in FFmpeg 9.1.

package huffyuv

import (
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// writeRow writes the codes for one row of one component.
//
// Parameters:
//   - c: the coder.
//   - component: the number of the component.
//   - row: the differences.
func writeRow[T losslessvideo.Sample](c *coder, component int, row []T) {
	words, counts := c.words[component], c.counts[component]
	if c.depth < 16 {
		if counts != nil {
			losslessvideo.Count(counts, row)
		}
		losslessvideo.WriteRow(&c.w, words, row)
		return
	}
	const low = 2 // The codes are only for the highest 14 bits.
	for _, v := range row {
		symbol := v >> low
		if counts != nil {
			counts[symbol]++
		}
		c.w.Bits(int(words[symbol].Length), words[symbol].Bits)
		c.w.Bits(low, uint32(v))
	}
}

// encodePlane writes one plane of version 3.
//
// Parameters:
//   - c: the coder.
//   - f: the frame.
//   - plane: the number of the plane.
func encodePlane[T losslessvideo.Sample](c *coder, f *avutil.Frame, plane int) {
	width, height, step := c.width, f.Height, c.step()
	if c.hasChroma && (plane == 1 || plane == 2) {
		width, height = width>>c.shiftX, height>>c.shiftY
	}
	if width == 0 {
		return
	}
	mask := T(1<<c.depth - 1)
	diffs := avutil.View[T](c.diffs[0])[:width]
	row := func(y int) []T { return avutil.View[T](picture.Row(f, plane, y))[:width] }
	left := T(0)
	var n losslessvideo.Neighbors[T]
	for y := range max(height, 1) {
		switch {
		case y < step || c.predictor == predictLeft:
			left = losslessvideo.SubtractLeft(diffs, row(y), left, mask)
		case c.predictor == predictPlane:
			left = losslessvideo.SubtractGradient(diffs, row(y-step), row(y), left, mask)
		default:
			if y == step {
				// FFmpeg uses only the lowest 8 bits of the first sample.
				n = losslessvideo.Neighbors[T]{Left: left, Corner: row(0)[0] & 0xff}
			}
			losslessvideo.SubtractMedian(diffs, row(y-step), row(y), &n, mask)
		}
		writeRow(c, plane, diffs)
	}
}

// predict finds the differences for a row.
//
// Parameters:
//   - y: the number of the row.
//   - predictor: the prediction.
func (c *channel) predict(y, predictor int) {
	const all = 0xff
	row, diffs, start := c.row(y), c.diffs[:c.width], 0
	switch predictor {
	case predictPlane:
		c.n.Left = losslessvideo.SubtractGradient(diffs, c.row(y-c.step), row, c.n.Left, all)
	case predictMedian:
		if y == c.step {
			// The first four pixels do not use the median.
			if start = 4; c.plane > 0 {
				start = 2
			}
			c.n.Left = losslessvideo.SubtractLeft(diffs, row[:start], c.n.Left, all)
			c.n.Corner = c.row(0)[start-1]
		}
		losslessvideo.SubtractMedian(diffs[start:], c.row(y - c.step)[start:], row[start:], &c.n, all)
	default:
		c.n.Left = losslessvideo.SubtractLeft(diffs, row, c.n.Left, all)
	}
}

// encodeYUV writes a picture with luma and chroma of the versions before 3.
//
// Parameters:
//   - f: the frame.
func (c *coder) encodeYUV(f *avutil.Frame) {
	var channels [3]channel
	for i := range channels {
		channels[i] = channel{frame: f, plane: i, width: c.width, step: c.step(), diffs: c.diffs[i]}
		if i > 0 {
			channels[i].width /= 2
		}
	}
	luma, u, v := &channels[0], &channels[1], &channels[2]
	for _, first := range []byte{v.row(0)[0], luma.row(0)[1], u.row(0)[0], luma.row(0)[0]} {
		c.w.Bits(8, uint32(first))
	}
	// If the picture has fewer chroma rows, each row of the chroma is with a row of the luma. The first rows of the two are together.
	together := 1
	if c.predictor == predictMedian {
		together += luma.step
	}
	for y := range f.Height {
		chromaY, hasChroma := y, true
		if c.shiftY > 0 && y >= together {
			chromaY, hasChroma = y/2, y%2 == 0 && y/2 >= together
		}
		index := y // The number of the row in the plane that has the fewest rows.
		if hasChroma {
			index = chromaY
		}
		predictor := c.predictor
		if index < luma.step {
			predictor = predictLeft
		}
		luma.predict(y, predictor)
		if !hasChroma {
			writeRow(c, 0, luma.diffs[:luma.width])
			continue
		}
		u.predict(chromaY, predictor)
		v.predict(chromaY, predictor)
		start := 0
		if y == 0 {
			start = 1 // The first two pixels are not in the codes.
		}
		c.writePairs(luma.diffs[2*start:luma.width], u.diffs[start:u.width], v.diffs[start:v.width])
	}
}

// writePairs writes the codes for luma and chroma.
//
// Parameters:
//   - luma, u, v: the differences. There are two luma samples for each chroma sample.
func (c *coder) writePairs(luma, u, v []byte) {
	if c.counts[0] != nil {
		losslessvideo.Count(c.counts[0], luma)
		losslessvideo.Count(c.counts[1], u)
		losslessvideo.Count(c.counts[2], v)
	}
	v, luma = v[:len(u)], luma[:2*len(u)]
	for x := range u {
		losslessvideo.WritePair(&c.w, c.words[0][luma[2*x]], c.words[1][u[x]])
		losslessvideo.WritePair(&c.w, c.words[0][luma[2*x+1]], c.words[2][v[x]])
	}
}

// encodeRGB writes a picture with packed pixels. The bottom row is the first one.
//
// Parameters:
//   - f: the frame.
func (c *coder) encodeRGB(f *avutil.Frame) {
	const all = 0xff
	size := c.pixel * c.width
	row := func(y int) []byte { return picture.Row(f, 0, f.Height-1-y)[:size] }
	red, green, blue := 2, 1, 0 // The positions of the colors in a pixel.
	if c.pixel == 3 {
		red, blue = 0, 2
	}
	first := row(0)
	if c.pixel == 4 {
		c.w.Bits(8, uint32(first[3]))
	}
	for _, color := range []int{red, green, blue} {
		c.w.Bits(8, uint32(first[color]))
	}
	if c.pixel == 3 {
		c.w.Bits(8, 0)
	}
	left := make([]byte, c.pixel) // The last pixel of the previous row.
	diffs := c.diffs[0][:size]
	for y := range f.Height {
		pixels := row(y)
		if c.predictor == predictPlane && y >= c.step() {
			losslessvideo.SubtractRow(c.diffs[1], pixels, row(y-c.step()), all)
			pixels = c.diffs[1][:size]
		}
		losslessvideo.SubtractRow(diffs[:c.pixel], pixels[:c.pixel], left, all)
		losslessvideo.SubtractRow(diffs[c.pixel:], pixels[c.pixel:], pixels, all)
		copy(left, pixels[size-c.pixel:])
		if y == 0 {
			c.writePixels(diffs[c.pixel:], red, green, blue)
		} else {
			c.writePixels(diffs, red, green, blue)
		}
	}
}

// writePixels writes the codes for packed pixels.
//
// Parameters:
//   - diffs: the differences.
//   - red, green, blue: the positions of the colors in a pixel.
func (c *coder) writePixels(diffs []byte, red, green, blue int) {
	hasCounts := c.counts[0] != nil
	for ; len(diffs) >= c.pixel; diffs = diffs[c.pixel:] {
		g := diffs[green]
		b, r := diffs[blue]-g, diffs[red]-g
		losslessvideo.WritePair(&c.w, c.words[1][g], c.words[0][b])
		last, alpha := c.words[2][r], losslessvideo.Word{}
		if c.pixel == 4 {
			alpha = c.words[2][diffs[3]]
		}
		losslessvideo.WritePair(&c.w, last, alpha)
		if hasCounts {
			c.counts[0][b]++
			c.counts[1][g]++
			c.counts[2][r]++
			if c.pixel == 4 {
				c.counts[2][diffs[3]]++
			}
		}
	}
}

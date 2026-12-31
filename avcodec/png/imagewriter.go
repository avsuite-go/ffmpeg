// PNG image format
// Copyright (c) 2003 Fabrice Bellard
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

// Ported to Go from libavcodec/pngenc.c in FFmpeg 9.1.

package png

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

// partSize is the size of the image data in a chunk. Only the last chunk can be smaller.
const partSize = 4096

// imageWriter filters and compresses the rows of images.
type imageWriter struct {
	*settings
	chunkWriter
	compressor *deflate.Writer

	// sequence is the number of the next chunk in an animation. It is zero if the image data has the usual chunks IDAT.
	sequence int

	filtered, best []byte // The filter and the values of a row.
	current, above []byte // The rows of a pass in an interlaced image.
}

// newImageWriter makes a writer.
//
// Parameters:
//   - s: the properties of the stream.
func newImageWriter(s *settings) *imageWriter {
	size := (s.width*s.bits() + 7) / 8
	w := &imageWriter{settings: s, filtered: make([]byte, size+1), best: make([]byte, size+1)}
	if s.interlaced {
		w.current, w.above = make([]byte, size), make([]byte, size)
	}
	w.compressor = deflate.NewWriter(s.level, partSize, w.addPart)
	return w
}

// addPart writes a chunk with image data.
//
// Parameters:
//   - data: the compressed data.
func (w *imageWriter) addPart(data []byte) {
	if w.sequence == 0 {
		w.add("IDAT", data)
		return
	}
	w.add("fdAT", big32(w.sequence), data)
	w.sequence++
}

// addImage writes the image data of a frame.
//
// Parameters:
//   - f: the frame. In an animation, it can be smaller than the pictures of the stream.
func (w *imageWriter) addImage(f *avutil.Frame) {
	if w.interlaced {
		w.addPasses(f)
	} else {
		var above []byte
		size := (f.Width*w.bits() + 7) / 8
		for y := range f.Height {
			row := picture.Row(f, 0, y)[:size]
			w.addRow(row, above)
			above = row
		}
	}
	w.compressor.Finish()
}

// addPasses writes the seven parts of an interlaced image.
//
// Parameters:
//   - f: the frame.
func (w *imageWriter) addPasses(f *avutil.Frame) {
	for i := range passes {
		p := &passes[i]
		size := p.rowSize(f.Width, w.bits())
		if size == 0 {
			continue
		}
		var above []byte
		for y := range f.Height {
			if has(p.rows, y) {
				p.choosePixels(w.current[:size], picture.Row(f, 0, y), f.Width, w.bits())
				w.addRow(w.current[:size], above)
				above = w.current[:size]
				w.current, w.above = w.above, w.current
			}
		}
	}
}

// choosePixels copies the pixels of a row that are in the pass.
//
// Parameters:
//   - dst: the pixels in the pass.
//   - src: the row.
//   - width: the number of pixels in the row.
//   - bits: the number of bits in a pixel.
func (p *pass) choosePixels(dst, src []byte, width, bits int) {
	step := 1 << p.shift
	if bits < 8 { // There is only one format with small pixels, and they have one bit.
		clear(dst)
		at := 0
		for x := int(p.first); x < width; x += step {
			dst[at/8] |= src[x/8] >> (7 - x%8) & 1 << (7 - at%8)
			at++
		}
		return
	}
	size := bits / 8
	for x := int(p.first); x < width; x += step {
		copy(dst[:size], src[x*size:])
		dst = dst[size:]
	}
}

// addRow filters and compresses a row.
//
// Parameters:
//   - row: the row.
//   - above: the row above it, or nil if it is the first one.
func (w *imageWriter) addRow(row, above []byte) {
	filter, size := w.settings.filter, max(w.bits()/8, 1)
	if above == nil && filter != filterNone {
		filter = filterSub
	}
	out := w.filtered[:len(row)+1]
	if filter != filterMixed {
		out[0] = byte(filter)
		filterRow(out[1:], filter, row, above, size)
		w.compressor.Write(out)
		return
	}
	lowest := -1
	for filter = filterNone; filter <= filterPaeth; filter++ {
		out[0] = byte(filter)
		filterRow(out[1:], filter, row, above, size)
		if cost := sumMagnitudes(out); lowest < 0 || cost < lowest {
			lowest = cost
			w.filtered, w.best = w.best, w.filtered
			out = w.filtered[:len(row)+1]
		}
	}
	w.compressor.Write(w.best[:len(row)+1])
}

// sumMagnitudes returns the sum of the absolute values of signed bytes. A row with a small sum usually has a small size after
// the compression.
//
// Parameters:
//   - data: the bytes.
func sumMagnitudes(data []byte) (sum int) {
	for _, v := range data {
		sum += min(int(v), 256-int(v))
	}
	return sum
}

// filterRow calculates the differences between the bytes of a row and their predictions.
//
// Parameters:
//   - dst: the differences.
//   - filter: the filter that makes the predictions.
//   - row: the row. All slices with bytes have its size.
//   - above: the row above it. It can be nil for the filters that do not use it.
//   - size: the number of bytes in a pixel.
func filterRow(dst []byte, filter int, row, above []byte, size int) {
	dst = dst[:len(row)]
	first := min(size, len(row))
	left := row[:len(row)-first] // The pixels at the left of those after the first pixel.
	switch filter {
	case filterNone:
		copy(dst, row)
	case filterSub:
		copy(dst, row[:first])
		subtract(dst[first:], row[first:], left)
	case filterUp:
		subtract(dst, row, above)
	case filterAverage:
		for i, v := range row[:first] {
			dst[i] = v - above[i]/2
		}
		dst, row, above = dst[first:], row[first:], above[first:]
		row, above = row[:len(dst)], above[:len(dst)]
		for i, a := range left[:len(dst)] {
			dst[i] = row[i] - byte((int(a)+int(above[i]))/2)
		}
	case filterPaeth:
		subtract(dst[:first], row[:first], above[:first])
		filterPaethRow(dst[first:], row[first:], left, above[first:], above[:len(left)])
	}
}

// subtract calculates the difference of each two bytes.
//
// Parameters:
//   - dst: the differences.
//   - a, b: the bytes.
func subtract(dst, a, b []byte) {
	a, b = a[:len(dst)], b[:len(dst)]
	for i := range dst {
		dst[i] = a[i] - b[i]
	}
}

// filterPaethRow uses the adjacent byte that is nearest to left + above - corner as the prediction.
//
// Parameters:
//   - dst: the differences.
//   - row: the bytes.
//   - left, above, corner: the adjacent bytes of each byte.
func filterPaethRow(dst, row, left, above, corner []byte) {
	n := len(dst)
	row, left, above, corner = row[:n], left[:n], above[:n], corner[:n]
	for i := range dst {
		a, b, c := int(left[i]), int(above[i]), int(corner[i])
		// The distances from the prediction to the left, above and corner bytes.
		toLeft, toAbove := b-c, a-c
		toCorner := magnitude(toLeft + toAbove)
		toLeft, toAbove = magnitude(toLeft), magnitude(toAbove)
		nearest := a
		if toLeft > min(toAbove, toCorner) {
			nearest = b
			if toAbove > toCorner {
				nearest = c
			}
		}
		dst[i] = row[i] - byte(nearest)
	}
}

// magnitude returns the absolute value of a number. It has no branch, because the sign is not predictable.
//
// Parameters:
//   - v: the number.
func magnitude(v int) int {
	sign := v >> 63
	return (v ^ sign) - sign
}

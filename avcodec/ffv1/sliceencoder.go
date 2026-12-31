// Slices of the FFV1 encoder
// Copyright (c) 2003-2013 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/ffv1enc.c and libavcodec/ffv1.c in FFmpeg 9.1.

package ffv1

import (
	"errors"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// sliceEncoder compresses an area. The slices are independent, and thus the encoder compresses them at the same time.
type sliceEncoder struct {
	area
	column, row int
	limit       int         // The largest number of bytes. If the encoder needs more, it writes all bits of the samples.
	effort      int         // Refer to [encoderSettings].
	statistics  *statistics // It is nil if this is not the first of two passes.

	coder  rangecoder.Encoder
	start  []byte       // The bytes of the arithmetic coder before the Golomb-Rice codes.
	bits   bitio.Writer // The Golomb-Rice codes.
	isRice bool
	memory []byte // The coder uses it again for the next frame.
	data   []byte // The result.
	err    error

	pixels [mostPlanes][]int32 // The samples of a row before the color transform.
	lists  valueLists
}

// encode compresses the area of a frame. The result is in the fields data and err.
//
// Parameters:
//   - f: the frame.
//   - isKey: whether all contexts return to their first state.
func (s *sliceEncoder) encode(f *avutil.Frame, isKey bool) {
	s.err, s.isRaw, s.red, s.blue = nil, false, 1, 1
	if s.major() > 3 && s.colors != colorYUV {
		s.selectFactors(f)
	}
	before := s.coder
	if isComplete := s.write(f, isKey); !isComplete && s.major() > 3 {
		s.coder, s.isRaw = before, true
		isComplete = s.write(f, isKey)
	} else if !isComplete {
		s.err = errors.New("the picture is too large")
	}
	s.memory = s.data[:0]
}

// write writes the header and the samples of the slice. The result is false if there are too many bytes.
//
// Parameters: refer to [sliceEncoder.encode].
func (s *sliceEncoder) write(f *avutil.Frame, isKey bool) bool {
	if isKey || s.isRaw {
		for i := range s.contextPlanes() {
			p := &s.planes[i]
			p.reset(s.header.coder == coderRice, s.tables[p.table].initial)
		}
	}
	if s.major() > 2 {
		s.writeHeader(f)
	}
	if s.mapping != 0 {
		s.writeLists(f)
	}
	if s.isRice = s.header.coder == coderRice && !s.isRaw; s.isRice {
		s.start = nil
		if s.major() > 2 || s.x == 0 && s.y == 0 {
			s.start = s.coder.Finish(s.major() > 2)
		}
		s.bits.Truncate(0)
	}
	if !s.writeSamples(f) {
		return false
	}
	if s.isRice {
		s.data = append(s.start, s.bits.Bytes()...)
	} else {
		s.data = s.coder.Finish(true)
	}
	return true
}

// writeHeader writes the header that a slice has since version 3. Refer to [slice.readHeader].
//
// Parameters:
//   - f: the frame.
func (s *sliceEncoder) writeHeader(f *avutil.Frame) {
	states := rangecoder.NewStates()
	number := func(list ...int) {
		for _, v := range list {
			s.coder.Number(&states, int32(v), false)
		}
	}
	number(s.column, s.row, 0, 0)
	for i := range s.contextPlanes() {
		number(s.planes[i].table)
	}
	switch {
	case !f.Interlaced:
		number(3)
	case f.TopFieldFirst:
		number(1)
	default:
		number(2)
	}
	number(f.SampleAspect.Num, max(f.SampleAspect.Den, 1))
	if s.major() < 4 {
		return
	}
	s.coder.Bit(&states[0], s.isRaw)
	if s.isRaw {
		number(1)
	} else if number(0); s.colors != colorYUV {
		number(int(s.blue), int(s.red))
	}
	number(s.mapping)
}

// hasSpace tells if there is sufficient space for a row. The limits are those of FFmpeg.
//
// Parameters:
//   - width: the number of samples.
//   - depth: the number of bits of a sample.
func (s *sliceEncoder) hasSpace(width, depth int) bool {
	const mostRange, mostRice = 35, 4 // The largest number of bytes for a sample.
	switch {
	case s.isRaw:
		return s.limit-s.coder.Len() >= (width*depth+7)>>3
	case s.isRice:
		return s.limit-len(s.start)-s.bits.Len()>>3 >= width*mostRice
	}
	return s.limit-s.coder.Len() >= width*mostRange
}

// writeSamples writes all samples. The result is false if there are too many bytes.
//
// Parameters:
//   - f: the frame.
func (s *sliceEncoder) writeSamples(f *avutil.Frame) bool {
	s.runIndex = 0
	switch {
	case s.colors != colorYUV && s.depth >= 16:
		return writeColors[int32](s, f)
	case s.colors != colorYUV:
		return writeColors[int16](s, f)
	}
	for _, p := range s.parts() {
		if !s.writePlane(f, p) {
			return false
		}
	}
	return true
}

// writePlane writes the samples of a plane. The result is false if there are too many bytes.
//
// Parameters:
//   - f: the frame.
//   - p: the plane.
func (s *sliceEncoder) writePlane(f *avutil.Frame, p plane) bool {
	depth := s.depth
	if s.mapping != 0 {
		// FFmpeg always uses all bits. Then a decoder gets incorrect samples from Golomb-Rice codes and from raw samples.
		if used := bits.Len(uint(s.counts[p.mapping] - 1)); used == 0 || s.isRice || s.isRaw {
			depth = used
		}
	}
	s.runIndex = 0
	l := newLineWriter[int16](s, p.contexts, p.width, depth)
	for y := range p.height {
		row := l.next()
		if s.depth <= 8 {
			src := picture.Row(f, p.index, p.y+y)[p.x:]
			for x := range row {
				row[x] = int16(src[x*p.step])
			}
		} else {
			src, shift := avutil.View[uint16](picture.Row(f, p.index, p.y+y))[p.x:], s.unusedBits(f)
			for x := range row {
				row[x] = int16(src[x*p.step] >> (shift & 15))
			}
		}
		if s.mapping != 0 {
			list := s.lists.indexes[p.mapping]
			for x, v := range row {
				row[x] = int16(list[uint16(v)])
			}
		}
		if !l.write() {
			return false
		}
	}
	return true
}

// unusedBits returns the number of bits at the end of each sample that the picture does not use.
//
// Parameters:
//   - f: the frame.
func (s *sliceEncoder) unusedBits(f *avutil.Frame) int {
	if f.PixelFormat.Descriptor().Component[0].Depth == 16 {
		return 16 - s.depth
	}
	return 0
}

// readColors reads a row of samples for the color transform: green, blue, red and possibly alpha. For an image sensor, a row has the
// samples of two rows, and the last list has the second green sample.
//
// Parameters:
//   - f: the frame.
//   - y: the number of the row in the slice.
//   - isHalf: true to read numbers with 32 bits as pairs of numbers with 16 bits.
func (s *sliceEncoder) readColors(f *avutil.Frame, y int, isHalf bool) {
	width, planes := s.width, 3
	if s.hasAlpha {
		planes++
	}
	if s.colors == colorBayer {
		width, planes, y = width/2, 4, 2*y
	}
	if s.pixels[0] == nil {
		for i := range planes {
			s.pixels[i] = make([]int32, width)
		}
	}
	y += s.y
	d := f.PixelFormat.Descriptor()
	green, blue, red, last := s.pixels[0][:width], s.pixels[1][:width], s.pixels[2][:width], s.pixels[3]
	switch {
	case s.colors == colorBayer:
		upper, lower := avutil.View[uint16](picture.Row(f, 0, y))[s.x:], avutil.View[uint16](picture.Row(f, 0, y+1))[s.x:]
		for x := range green {
			red[x], green[x], last[x], blue[x] = int32(upper[2*x]), int32(upper[2*x+1]), int32(lower[2*x]), int32(lower[2*x+1])
		}
	case s.depth <= 8:
		src := avutil.View[uint32](picture.Row(f, 0, y))[s.x:][:width]
		for x, v := range src {
			blue[x], green[x], red[x] = int32(v&0xFF), int32(v>>8&0xFF), int32(v>>16&0xFF)
		}
		for x := range last {
			last[x] = int32(src[x] >> 24)
		}
	case d.Planes() == 1:
		src := avutil.View[uint16](picture.Row(f, 0, y))[planes*s.x:]
		for x := range green {
			p := src[planes*x:][:planes]
			red[x], green[x], blue[x] = int32(p[0]), int32(p[1]), int32(p[2])
			if last != nil {
				last[x] = int32(p[3])
			}
		}
	default:
		for i := range planes {
			from := i
			if i < 2 && s.depth < 16 && !s.hasAlpha {
				from = 1 - i // The streams with these formats have blue and green in the opposite sequence.
			}
			if s.depth == 32 && isHalf {
				loadSamples[uint16](s.pixels[i], picture.Row(f, from, y), 2*s.x)
			} else if s.depth == 32 {
				loadSamples[uint32](s.pixels[i], picture.Row(f, from, y), s.x)
			} else {
				loadSamples[uint16](s.pixels[i], picture.Row(f, from, y), s.x)
			}
		}
	}
}

// loadSamples reads a row of a plane.
//
// Parameters:
//   - dst: gets the samples.
//   - row: the row.
//   - x: the first column.
func loadSamples[V uint16 | uint32](dst []int32, row []byte, x int) {
	for i, v := range avutil.View[V](row)[x:][:len(dst)] {
		dst[i] = int32(v)
	}
}

// writeColors writes the samples of a slice with a color transform. The result is false if there are too many bytes.
//
// Parameters:
//   - s: the slice.
//   - f: the frame.
func writeColors[T sample](s *sliceEncoder, f *avutil.Frame) bool {
	// These are the planes in the sequence of the stream, and their contexts.
	order, contexts, height := []int{0, 1, 2, 3}, []int{0, 1, 1, 2}, s.height
	width := s.width
	if s.colors == colorBayer {
		order, contexts, width, height = []int{0, 3, 1, 2}, []int{0, 2, 1, 1}, width/2, height/2
	} else if !s.hasAlpha {
		order = order[:3]
	}
	depths, offset := s.depths()
	writers := make([]*lineWriter[T], len(order))
	for i := range writers {
		writers[i] = newLineWriter[T](s, contexts[i], width, depths[i])
	}
	for y := range height {
		s.readColors(f, y, false)
		if s.mapping != 0 {
			s.lists.replace(&s.pixels, y*width)
		}
		if !s.isRaw {
			s.transform(offset)
		}
		for i, l := range writers {
			row := l.next()
			for x, v := range s.pixels[order[i]][:len(row)] {
				row[x] = T(v)
			}
		}
		for _, l := range writers {
			if !l.write() {
				return false
			}
		}
	}
	return true
}

// transform changes the colors of a row to luma and to two differences. Refer to [colorReader.restore].
//
// Parameters:
//   - offset: the value for a difference of zero.
func (s *sliceEncoder) transform(offset int32) {
	green := s.pixels[0]
	blue, red := s.pixels[1][:len(green)], s.pixels[2][:len(green)]
	if s.colors == colorBayer {
		s.joinGreen()
		for x := range s.pixels[3] {
			s.pixels[3][x] += offset
		}
	}
	for x, g := range green {
		b, r := blue[x]-g, red[x]-g
		green[x] = g + (b*s.blue+r*s.red)>>2
		blue[x], red[x] = b+offset, r+offset
	}
}

// joinGreen replaces the two green samples of an image sensor with their mean value and their difference.
func (s *sliceEncoder) joinGreen() {
	second := s.pixels[3]
	for x, g := range s.pixels[0][:len(second)] {
		difference := g - second[x]
		s.pixels[0][x], second[x] = second[x]+difference>>1, difference
	}
}

// selectFactors selects the factors for red and blue in the luma samples. It uses the ones with the smallest prediction errors.
//
// Parameters:
//   - f: the frame.
func (s *sliceEncoder) selectFactors(f *avutil.Frame) {
	// The factors for red and blue, in units of 1/4. If the results are equal, the encoder uses the first ones.
	factors := [...][2]int32{
		{0, 0}, {1, 1}, {2, 2}, {0, 2}, {2, 0}, {4, 0}, {0, 4}, {0, 3}, {3, 0}, {3, 1}, {1, 3}, {1, 2}, {2, 1}, {0, 1}, {1, 0},
	}
	var sums [len(factors)]int32 // The sums can wrap, as in FFmpeg.
	var above [3][]int16         // The horizontal differences of the row above.
	height := s.height
	if s.colors == colorBayer {
		height /= 2
	}
	for y := range height {
		s.readColors(f, y, true) // For floating-point numbers with 32 bits, FFmpeg uses incorrect samples here.
		if s.colors == colorBayer {
			s.joinGreen()
		}
		if y == 0 {
			for i := range above {
				above[i] = make([]int16, len(s.pixels[0]))
			}
		}
		// change returns the difference between the horizontal differences of a color in this row and in the row above.
		change := func(i, x int) int32 {
			horizontal := s.pixels[i][x]
			if x > 0 {
				horizontal -= s.pixels[i][x-1]
			}
			result := horizontal - int32(above[i][x])
			above[i][x] = int16(horizontal)
			return result
		}
		for x := range s.pixels[0] {
			g, b, r := change(0, x), change(1, x), change(2, x)
			if x == 0 || y == 0 {
				continue
			}
			b, r = b-g, r-g
			for i := range factors {
				v := g + (r*factors[i][0]+b*factors[i][1])>>2
				sums[i] += max(v, -v)
			}
		}
	}
	best := 0
	for i, sum := range sums {
		if sum < sums[best] {
			best = i
		}
	}
	s.red, s.blue = factors[best][0], factors[best][1]
}

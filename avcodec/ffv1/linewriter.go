// Samples of the FFV1 encoder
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

// Ported to Go from libavcodec/ffv1enc_template.c, libavcodec/ffv1enc.c and libavcodec/put_golomb.h in FFmpeg 9.1.

package ffv1

import (
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// lineWriter writes the rows of a plane.
type lineWriter[T sample] struct {
	*sliceEncoder
	rows   [3][]T // The current row, the row above it and the row above that one.
	table  *contextTable
	state  *planeState
	width  int
	unused int // The number of bits of an int32 that a sample does not use.

	contexts, differences []int32 // Refer to [lineWriter.predictRow].
}

// newLineWriter returns a writer for a plane.
//
// Parameters:
//   - s: the slice.
//   - plane: the number of the contexts of the plane.
//   - width: the number of columns.
//   - depth: the number of bits of a sample.
func newLineWriter[T sample](s *sliceEncoder, plane, width, depth int) *lineWriter[T] {
	state, size := &s.planes[plane], width+extra
	l := &lineWriter[T]{sliceEncoder: s, table: &s.tables[state.table], state: state, width: width, unused: 32 - depth}
	memory := make([]T, len(l.rows)*size)
	for i := range l.rows {
		l.rows[i] = memory[i*size:][:size]
	}
	numbers := make([]int32, 2*width)
	l.contexts, l.differences = numbers[:width], numbers[width:]
	return l
}

// next goes to the next row. The result is the memory for the samples of the row.
func (l *lineWriter[T]) next() []T {
	l.rows = [3][]T{l.rows[2], l.rows[0], l.rows[1]}
	current, above := l.rows[0], l.rows[1]
	current[margin-1] = above[margin]
	above[margin+l.width] = above[margin+l.width-1]
	return current[margin:][:l.width]
}

// write writes the current row. The result is false if there are too many bytes.
func (l *lineWriter[T]) write() bool {
	depth := 32 - l.unused
	switch {
	case depth == 0:
		return true
	case !l.hasSpace(l.width, depth):
		return false
	case l.isRaw:
		l.writeRaw(depth)
	case l.isRice:
		l.predictRow()
		l.writeRice(depth)
	default:
		l.predictRow()
		l.writeRange()
	}
	return true
}

// writeRaw writes the bits of the samples.
//
// Parameters:
//   - depth: the number of bits of a sample.
func (l *lineWriter[T]) writeRaw(depth int) {
	for _, v := range l.rows[0][margin:][:l.width] {
		for i := depth - 1; i >= 0; i-- {
			state := uint8(rangecoder.Middle)
			l.coder.Bit(&state, v>>i&1 != 0)
		}
	}
}

// predictRow calculates the context of each sample and the difference between the sample and its prediction. Refer to
// [lineReader.context].
func (l *lineWriter[T]) predictRow() {
	width, unused, v := l.width, l.unused&31, &l.table.values
	current, above, higher := l.rows[0][margin-2:][:width+2], l.rows[1][margin-1:][:width+2], l.rows[2][margin:][:width]
	contexts, differences := l.contexts[:width], l.differences[:width]
	isWide := l.table.isWide()
	beforeLeft, left, corner, top := int32(current[0]), int32(current[1]), int32(above[0]), int32(above[1])
	current, above = current[2:][:width], above[2:][:width]
	for x, sample := range current {
		right := int32(above[x])
		c := int32(v[0][uint8(left-corner)] + v[1][uint8(corner-top)] + v[2][uint8(top-right)])
		if isWide {
			c += int32(v[3][uint8(beforeLeft-left)] + v[4][uint8(int32(higher[x])-top)])
		}
		sign := c >> 31
		d := (int32(sample) - predict(left, top, corner) ^ sign) - sign
		contexts[x], differences[x] = (c^sign)-sign, d<<unused>>unused
		beforeLeft, left, corner, top = left, int32(sample), top, right
	}
}

// writeRange writes the row with the arithmetic coder.
func (l *lineWriter[T]) writeRange() {
	for x, difference := range l.differences {
		context := l.contexts[x]
		states := &l.state.ranges[context]
		if l.statistics == nil {
			l.coder.Number(states, difference, true)
			continue
		}
		for i, isOne := range rangecoder.Decisions(difference, true) {
			l.statistics.add(int(context), i, states[i], isOne)
			l.coder.Bit(&states[i], isOne)
		}
	}
}

// writeRice writes the row with Golomb-Rice codes. Refer to [lineReader.readRice].
//
// Parameters:
//   - depth: the number of bits of a sample.
func (l *lineWriter[T]) writeRice(depth int) {
	isRun, count := false, 0
	// finish writes the ones for the parts of the run that are complete.
	finish := func() {
		for count >= 1<<runBits[l.runIndex] {
			count -= 1 << runBits[l.runIndex]
			l.runIndex++
			l.bits.Flag(true)
		}
	}
	for x, difference := range l.differences {
		context := l.contexts[x]
		if isRun = isRun || context == 0; isRun {
			if difference == 0 {
				count++
				continue
			}
			finish()
			l.bits.Bits(1+int(runBits[l.runIndex]), uint32(count))
			l.runIndex = max(l.runIndex-1, 0)
			isRun, count = false, 0
			if difference > 0 {
				difference--
			}
		}
		l.state.rice[context].write(&l.bits, difference, depth)
	}
	if isRun {
		if finish(); count > 0 {
			l.bits.Flag(true)
		}
	}
}

// write writes the difference between a sample and its prediction. Refer to [riceState.read].
//
// Parameters:
//   - w: gets the bits.
//   - v: the difference.
//   - depth: the number of bits of a sample.
func (s *riceState) write(w *bitio.Writer, v int32, depth int) {
	const limit = 12
	unused := 32 - depth
	v = (v - s.bias) << unused >> unused
	k := 0
	for i := s.count; i < s.errors; i += i {
		k++
	}
	code := bitio.Zigzag(v ^ (2*s.drift+s.count)>>31)
	if zeros := int(code >> k); zeros < limit {
		w.Bits(zeros+k+1, 1<<k|code&(1<<k-1))
	} else {
		w.Bits(limit+depth, code-limit+1)
	}
	s.update(v)
}

// Encoder for QuickTime Animation video
// Copyright (c) 2007 Clemens Fruhwirth
// Copyright (c) 2007 Alexis Ballier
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

// Ported to Go from libavcodec/qtrleenc.c in FFmpeg 9.1.

package quicktime

import (
	"bytes"
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "qtrle", LongName: "QuickTime Animation (RLE) video", Options: []string{"g"}},
		picture.Formats(avutil.PixelFormatRGB24, avutil.PixelFormatRGB555BE, avutil.PixelFormatARGB, avutil.PixelFormatGRAY8),
		openAnimationCoder)
}

// These are the largest numbers of groups of pixels in one instruction.
const (
	mostCopied   = 127
	mostRepeated = 128
	mostSkipped  = 254
)

// animationCoder makes QuickTime Animation packets.
type animationCoder struct {
	size        int  // The number of bytes of a group of pixels. A group has one pixel, or four gray ones.
	inverted    byte // The bits that change in each byte. In QuickTime, the value 0 is white.
	columns     int  // The number of groups in a row.
	keyDistance int  // The number of frames from one key frame to the next, or zero if all frames are key frames.
	number      int  // The number of the next frame.
	previous    *avutil.Frame
	plan        rowPlan
}

// openAnimationCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openAnimationCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const gray = 32 // QuickTime adds this number if the colors are gray.
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	c := &animationCoder{size: frames.PixelFormat.Descriptor().BitsPerPixel() / 8, columns: frames.Width}
	c.keyDistance = options.Int("g", 12, math.MinInt32, math.MaxInt32)
	switch frames.PixelFormat {
	case avutil.PixelFormatRGB555BE:
		c.size = 2
	case avutil.PixelFormatGRAY8:
		const pixels = 4
		if frames.Width%pixels != 0 {
			return e, picture.Unsupported("width that is not a multiple of 4")
		}
		c.size, c.columns, c.inverted = pixels, frames.Width/pixels, 0xFF
	}
	e.Parameters.BitsPerCodedSample = c.size * 8
	if c.inverted != 0 {
		e.Parameters.BitsPerCodedSample = gray + 8
	}
	c.plan = newRowPlan(c.columns, c.size)
	e.New = func() picture.Coder { return c }
	return e, options.Err()
}

// Close implements [avcodec.Closer].
func (c *animationCoder) Close() {
	if c.previous != nil {
		c.previous.Release()
		c.previous = nil
	}
}

// EncodePicture implements [picture.Coder].
func (c *animationCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	const headerSize, hasPosition = 6, 8
	if c.keyDistance == 0 || c.number%c.keyDistance == 0 {
		c.Close()
	}
	c.number++
	out.Dependent = c.previous != nil
	first, end := c.findChanges(f)
	data := append(out.Data, make([]byte, headerSize)...)
	if (first > 0 || end < f.Height) && first < f.Height {
		data[headerSize-1] = hasPosition
		for _, v := range []int{first, 0, end - first, 0} {
			data = binary.BigEndian.AppendUint16(data, uint16(v))
		}
	}
	for y := first; y < end; y++ {
		row := picture.Row(f, 0, y)
		var previous []byte
		if c.previous != nil {
			previous = picture.Row(c.previous, 0, y)
		}
		c.plan.make(row, previous)
		data = c.appendRow(data, row)
	}
	data = append(data, 0) // The end of the picture.
	binary.BigEndian.PutUint32(data, uint32(len(data)))
	out.Data = data
	c.Close()
	c.previous = f.Share()
	return nil
}

// findChanges returns the first row that changes, and the row after the last one. For a key frame, all rows change.
//
// Parameters:
//   - f: the frame.
func (c *animationCoder) findChanges(f *avutil.Frame) (first, end int) {
	end = f.Height
	if c.previous == nil {
		return 0, end
	}
	size := c.columns * c.size
	isSame := func(y int) bool {
		return bytes.Equal(picture.Row(f, 0, y)[:size], picture.Row(c.previous, 0, y)[:size])
	}
	for first < end && isSame(first) {
		first++
	}
	for end > first && isSame(end-1) {
		end--
	}
	return first, end
}

// appendRow writes the instructions for a row.
//
// Parameters:
//   - out: the function appends the instructions to it.
//   - row: the pixels of the row.
func (c *animationCoder) appendRow(out, row []byte) []byte {
	const end = 0xFF
	x := 0
	if c.plan.steps[0].isSkip() { // A row always starts with the number of skipped groups.
		x = int(c.plan.steps[0].count)
	}
	out = append(out, byte(x+1))
	for x < c.columns {
		step := c.plan.steps[x]
		count := int(step.count)
		pixels := row[x*c.size:][:c.size]
		switch step.kind {
		case stepSkip:
			out = append(out, 0, byte(count+1))
		case stepRepeat:
			out = append(out, byte(-count))
		case stepCopy:
			out = append(out, byte(count))
			pixels = row[x*c.size:][:c.size*count]
		}
		if !step.isSkip() {
			start := len(out)
			out = append(out, pixels...)
			if c.inverted != 0 {
				for i := range out[start:] {
					out[start+i] ^= c.inverted
				}
			}
		}
		x += count
	}
	return append(out, end)
}

// stepKind is the type of an instruction.
type stepKind uint8

// These are the values of [stepKind].
const (
	stepSkip   stepKind = iota // The groups are the same as in the previous picture.
	stepRepeat                 // The groups are equal.
	stepCopy                   // The groups follow in the data.
)

// step is one instruction for a row.
type step struct {
	kind  stepKind
	count uint8 // The number of groups.
}

// isSkip tells if the instruction does not change pixels.
func (s step) isSkip() bool { return s.kind == stepSkip }

// rowPlan finds the shortest sequence of instructions for a row. It starts at the end of the row. Thus, for each position, it knows the
// shortest sequences for all positions after it.
type rowPlan struct {
	size          int      // The number of bytes of a group.
	steps         []step   // The best instruction at each position.
	costs         []int    // The size of the instructions from each position to the end of the row.
	row, previous []uint32 // The groups.
}

// newRowPlan makes a plan.
//
// Parameters:
//   - columns: the number of groups in a row.
//   - size: the number of bytes of a group.
func newRowPlan(columns, size int) rowPlan {
	return rowPlan{
		size: size, steps: make([]step, columns), costs: make([]int, columns+1),
		row: make([]uint32, columns), previous: make([]uint32, columns),
	}
}

// load changes each group to a number.
//
// Parameters:
//   - dst: gets the numbers.
//   - src: the bytes.
func (p *rowPlan) load(dst []uint32, src []byte) {
	for x := range dst {
		group := src[x*p.size:][:p.size]
		v := uint32(group[0]) | uint32(group[1])<<8
		for i := 2; i < len(group); i++ {
			v |= uint32(group[i]) << (8 * i & 31)
		}
		dst[x] = v
	}
}

// candidate is a position at which a copy can end.
type candidate struct {
	cost int // The size of the instructions if a copy goes from the current position to the end position.
	end  int
}

// make finds the instructions for a row.
//
// Parameters:
//   - row: the pixels.
//   - previous: the row of the previous picture, or nil.
func (p *rowPlan) make(row, previous []byte) {
	width := len(p.steps)
	never := candidate{math.MaxInt / 2, width}
	p.load(p.row, row)
	if previous != nil {
		p.load(p.previous, previous)
	}
	best, second := never, never // The second candidate is nearer. It replaces the best one if that is too far away.
	skipped, repeated := 0, 0
	for x := width - 1; x >= 0; x-- {
		if min(width, x+mostCopied) < best.end {
			best, second = second, never
		}
		// The cost of an instruction for one group. Before the first group, there is one more byte if the row does not start with a skip.
		one, skip := 1+p.size, 2
		if x == 0 {
			one++
			skip--
			best.cost++
			second.cost++
		}
		if cost := p.costs[x+1] + one; cost <= best.cost {
			best, second = candidate{cost, x + 1}, never
		} else if cost <= second.cost {
			second = candidate{cost, x + 1}
		}

		if previous != nil && p.row[x] == p.previous[x] {
			skipped = min(skipped+1, mostSkipped)
		} else {
			skipped = 0
		}
		if x < width-1 && p.row[x] == p.row[x+1] {
			repeated = min(repeated+1, mostRepeated)
		} else {
			repeated = 1
		}
		skipCost, repeatCost := p.costs[x+skipped]+skip, p.costs[x+repeated]+one
		switch {
		case repeated > 1 && (skipped == 0 || repeatCost < skipCost):
			p.costs[x], p.steps[x] = repeatCost, step{stepRepeat, uint8(repeated)}
		case skipped > 0:
			p.costs[x], p.steps[x] = skipCost, step{stepSkip, uint8(skipped)}
		default:
			p.costs[x], p.steps[x] = best.cost, step{stepCopy, uint8(best.end - x)}
		}
		best.cost += p.size
		second.cost += p.size
	}
}

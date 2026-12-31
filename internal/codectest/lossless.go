// Tests of lossless encoders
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

package codectest

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// losslessCase is an encoder with its options, and a pixel format.
type losslessCase struct {
	name, options string
	format        avutil.PixelFormat
}

// parseLossless reads the list for [CheckLossless].
//
// Parameters:
//   - tb: the test.
//   - list: the list.
func parseLossless(tb testing.TB, list string) (cases []losslessCase) {
	tb.Helper()
	for line := range strings.Lines(strings.TrimSpace(list)) {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			tb.Fatalf("the line %q is not correct", line)
		}
		for name := range strings.SplitSeq(fields[1], ",") {
			format, err := avutil.ParsePixelFormat(name)
			if err != nil {
				tb.Fatal(err)
			}
			cases = append(cases, losslessCase{fields[0], strings.Join(fields[2:], " "), format})
		}
	}
	return cases
}

// check encodes and decodes pictures, and compares the pixels.
//
// Parameters:
//   - t: the test.
//   - width, height: the size.
//   - count: the number of pictures.
//   - next: gives the next byte of a picture.
func (c *losslessCase) check(t *testing.T, width, height, count int, next func() byte) {
	t.Helper()
	if c.format.Descriptor().Component[0].Depth == 1 {
		width = (width + 7) &^ 7 // The other bits of the last byte can change.
	}
	frames := Pictures(c.format, width, height, count)
	for _, f := range frames {
		fillBytes(f, next)
	}
	packets, stream := EncodeVideo(t, c.name, c.options, frames)
	decoded := DecodePictures(t, stream, packets)
	if len(decoded) != count {
		t.Fatalf("%s %v %dx%d %s: got %d pictures, want %d", c.name, c.format, width, height, c.options, len(decoded), count)
	}
	for i := range decoded {
		if !sameSamples(frames[i], decoded[i]) {
			t.Fatalf("%s %v %dx%d %s: the pixels of picture %d changed, and the format is %v",
				c.name, c.format, width, height, c.options, i, decoded[i].PixelFormat)
		}
	}
}

// sameSamples tells if two pictures have the same pixels. The formats can put the components in different positions.
//
// Parameters:
//   - a, b: the pictures.
func sameSamples(a, b *avutil.Frame) bool {
	if a.PixelFormat == b.PixelFormat {
		return SamePixels(a, b)
	}
	values := components(a)
	return values != nil && bytes.Equal(values, components(b))
}

// components returns the values of the first component, then those of the second one, and so on. Thus a decoder can put the components in planes.
// The result is nil if the values do not fill all bits of 8 or 16.
//
// Parameters:
//   - f: the picture.
func components(f *avutil.Frame) (values []byte) {
	d := f.PixelFormat.Descriptor()
	values = append(values, byte(d.Components), byte(d.Component[0].Depth), byte(d.Flags&avutil.PixelBigEndian))
	for _, c := range d.Component[:d.Components] {
		if c.Depth%8 != 0 || d.ChromaShiftX|d.ChromaShiftY != 0 {
			return nil
		}
		for y := range f.Height {
			row := f.Data[c.Plane][y*f.Linesize[c.Plane]+c.Offset:]
			for x := range f.Width {
				values = append(values, row[x*c.Step:][:c.Depth/8]...)
			}
		}
	}
	return values
}

// fillBytes changes all bytes of a picture. Bits that the format does not use become zero. The colors of a palette become opaque, because most
// files cannot contain transparent colors.
//
// Parameters:
//   - f: the picture.
//   - next: gives the next byte.
func fillBytes(f *avutil.Frame, next func() byte) {
	d := f.PixelFormat.Descriptor()
	for i, plane := range f.Data {
		if i == 1 && d.Flags&avutil.PixelPalette != 0 {
			palette := avutil.View[uint32](plane)
			for j := range palette {
				palette[j] |= 0xFF << 24
			}
			continue
		}
		for j := range plane {
			plane[j] = next()
		}
		depth := d.Component[0].Depth
		if depth <= 8 || depth >= 16 {
			continue
		}
		high := 1
		if d.Flags&avutil.PixelBigEndian != 0 {
			high = 0
		}
		for j := high; j < len(plane); j += 2 {
			plane[j] &= 1<<(depth-8) - 1
		}
	}
}

// CheckLossless encodes pictures for each line of a list, decodes them, and compares the pixels. A line has the encoder, a list of pixel
// formats with commas between them, and the options as in the command. The pictures have equal bytes, short groups of equal bytes, or noise.
//
// Parameters:
//   - t: the test.
//   - list: the list.
//   - count: the number of pictures in a stream.
func CheckLossless(t *testing.T, list string, count int) {
	for _, c := range parseLossless(t, list) {
		t.Run(fmt.Sprintf("%s %v %s", c.name, c.format, c.options), func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(1, 2))
			for _, next := range []func() byte{
				func() byte { return 0 },
				func() byte { return byte(random.IntN(2)) },
				func() byte { return byte(random.Uint32()) },
				func() byte { return -byte(random.IntN(2)) },
			} {
				c.check(t, 301, 40, count, next)
				c.check(t, 34, 12, count, next)
			}
		})
	}
}

// FuzzLossless encodes a picture with any bytes, and compares the decoded pixels.
//
// Parameters:
//   - f: the test.
//   - list: refer to [CheckLossless].
func FuzzLossless(f *testing.F, list string) {
	cases := parseLossless(f, list)
	for i := range cases {
		f.Add(uint8(i), uint8(i), uint8(33), []byte{1, 2, 3, 200, 255, 0, 9})
		f.Add(uint8(i), uint8(16), uint8(i), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	}
	f.Fuzz(func(t *testing.T, number, width, height uint8, data []byte) {
		if len(data) == 0 {
			return
		}
		at := 0
		cases[int(number)%len(cases)].check(t, int(width)+1, int(height)&^3+4, 1, func() byte {
			at++
			return data[at%len(data)]
		})
	})
}

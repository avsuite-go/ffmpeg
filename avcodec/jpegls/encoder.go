// JPEG-LS encoder
// Copyright (c) 2003 Michael Niedermayer
// Copyright (c) 2006 Konstantin Shishkov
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

// Ported to Go from libavcodec/jpeglsenc.c and libavcodec/put_golomb.h in FFmpeg 9.1.

package jpegls

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "jpegls", LongName: "JPEG-LS", Options: []string{"pred"}},
		picture.Formats(avutil.PixelFormatBGR24, avutil.PixelFormatRGB24, avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY16LE), openWriter)
}

// writer writes JPEG-LS files.
type writer struct {
	near       int // The largest permitted difference between a decoded sample and the correct one.
	depth      int // The number of bits in a sample.
	components int
	start      *State // The state at the start of a picture.
}

// openWriter makes a writer. Refer to [picture.OpenWriter].
func openWriter(stream *avcodec.Parameters, options *avutil.Options) (picture.Writer, error) {
	d := stream.PixelFormat.Descriptor()
	w := &writer{depth: d.Component[0].Depth, components: d.Components, start: &State{}}
	// The names are those of FFmpeg, but the number has a different effect.
	w.near = options.NamedInt("pred", 0, 0, 2, map[string]int{"left": 0, "plane": 1, "median": 2})
	if err := picture.CheckSize(stream); err != nil {
		return nil, err
	}
	if err := w.start.Start(w.near, w.depth, Thresholds{}); err != nil {
		return nil, err
	}
	w.start.Reset()
	return w.write, nil
}

// write writes a file. Refer to [picture.Writer].
func (w *writer) write(out []byte, f *avutil.Frame) ([]byte, error) {
	out = w.appendHeader(out, f)
	state := *w.start
	var bits bitio.Writer
	if w.depth == 8 {
		encodeRows[uint8](&state, &bits, f, w.components)
	} else {
		encodeRows[uint16](&state, &bits, f, w.components)
	}
	out = appendEscaped(out, bits.Len(), bits.Bytes())
	return append(out, 0xFF, 0xD9), nil // The end of the image.
}

// appendHeader writes all data before the bitstream. The thresholds have their usual values. Thus the file does not contain them.
//
// Parameters:
//   - out: the function appends the header to it.
//   - f: the frame.
func (w *writer) appendHeader(out []byte, f *avutil.Frame) []byte {
	out = append(out, 0xFF, 0xD8, 0xFF, 0xF7, 0, byte(8+3*w.components), byte(w.depth))
	out = binary.BigEndian.AppendUint16(out, uint16(f.Height))
	out = binary.BigEndian.AppendUint16(out, uint16(f.Width))
	out = append(out, byte(w.components))
	for i := range w.components {
		out = append(out, byte(i+1), 0x11, 0)
	}
	out = append(out, 0xFF, 0xDA, 0, byte(6+2*w.components), byte(w.components))
	for i := range w.components {
		out = append(out, byte(i+1), 0)
	}
	interleaving := byte(0)
	if w.components > 1 {
		interleaving = 1 // Each component has its own row.
	}
	return append(out, byte(w.near), interleaving, 0)
}

// appendEscaped copies the bitstream. After each byte with the value 0xFF, only 7 bits follow. Thus there is no incorrect marker.
//
// Parameters:
//   - out: the function appends the bytes to it.
//   - count: the number of bits.
//   - data: the bitstream.
func appendEscaped(out []byte, count int, data []byte) []byte {
	const full = 0xFF
	r := bitio.NewReader(data)
	for r.Position() < count {
		v := byte(r.Bits(8))
		if out = append(out, v); v == full {
			out = append(out, byte(r.Bits(7)))
		}
	}
	return out
}

// encodeRows writes all rows of a picture.
//
// Parameters:
//   - s: the statistics at the start of the picture.
//   - w: gets the codes.
//   - f: the frame.
//   - components: the number of components.
func encodeRows[T uint8 | uint16](s *State, w *bitio.Writer, f *avutil.Frame, components int) {
	width := f.Width * components
	last := make([]T, width)
	corners := make([]int, components)
	for y := range f.Height {
		row := avutil.View[T](picture.Row(f, 0, y))[:width]
		for c := range components {
			if f.PixelFormat == avutil.PixelFormatBGR24 {
				c = components - 1 - c
			}
			corner := corners[c]
			corners[c] = int(last[c])
			encodeLine(s, w, last[c:], row[c:], corner, width-c, components, c)
		}
	}
}

// writeCode writes a Golomb code with a limit.
//
// Parameters:
//   - w: gets the code.
//   - v: the number.
//   - k: the parameter of the code.
//   - limit: the largest number of bits before the last part.
//   - escape: the number of bits of a number that has no usual code.
func writeCode(w *bitio.Writer, v, k, limit, escape int) {
	if v>>k+1 < limit {
		w.Golomb(uint32(v), k)
		return
	}
	w.Bits64(limit, 1)
	w.Bits(escape, uint32(v-1))
}

// wrap returns the difference with the smallest size that gives the same sample.
//
// Parameters:
//   - difference: the difference.
func (s *State) wrap(difference int) int {
	if difference < 0 {
		difference += s.values
	}
	if difference >= (s.values+1)>>1 {
		difference -= s.values
	}
	return difference
}

// quantize divides a difference by the distance between two values.
//
// Parameters:
//   - difference: the difference.
func (s *State) quantize(difference int) int {
	if difference > 0 {
		return (s.near + difference) / s.step
	}
	return -(s.near - difference) / s.step
}

// writeDifference writes the difference of a sample that is not in a run.
//
// Parameters:
//   - w: gets the code.
//   - q: the number of the context.
//   - difference: the difference.
func (s *State) writeDifference(w *bitio.Writer, q, difference int) {
	k := codeSize(s.count[q], s.sum[q])
	exchanged := 0
	if s.near == 0 && k == 0 && 2*s.bias[q] <= -s.count[q] {
		exchanged = 1
	}
	difference = s.wrap(difference)
	v := 2*difference + exchanged
	if difference < 0 {
		v = -2*difference - 1 - exchanged
	}
	writeCode(w, v, k, s.limit, s.escapeBits)
	s.update(q, difference)
}

// writeEnd writes the difference of the sample after a run.
//
// Parameters:
//   - w: gets the code.
//   - kind: 1 if the samples to the left and above are almost the same, or 0.
//   - used: the number of bits in the size of the run.
//   - difference: the difference.
func (s *State) writeEnd(w *bitio.Writer, kind, used, difference int) {
	q := contexts + kind
	sum := s.sum[q]
	if kind != 0 {
		sum += s.count[q] >> 1
	}
	k := codeSize(s.count[q], sum)
	difference = s.wrap(difference)
	exchanged := 0
	if k == 0 && difference != 0 && 2*s.bias[q] < s.count[q] {
		exchanged = 1
	}
	v := 2*difference - kind - exchanged
	if difference < 0 {
		v = -2*difference - 1 - kind + exchanged
		s.bias[q]++
	}
	writeCode(w, v, k, s.limit-used-1, s.escapeBits)
	s.sum[q] += (v + 1 - kind) >> 1
	s.age(q)
}

// writeRun writes the size of a run.
//
// Parameters:
//   - w: gets the codes.
//   - count: the number of samples in the run.
//   - component: the number of the component.
//   - isComplete: true if the run goes to the end of the row.
func (s *State) writeRun(w *bitio.Writer, count, component int, isComplete bool) {
	index := &s.runIndex[component]
	for size := 1 << runBits[*index]; count >= size; size = 1 << runBits[*index] {
		w.Flag(true)
		count -= size
		if *index < 31 {
			*index++
		}
	}
	switch {
	case !isComplete:
		w.Flag(false)
		w.Bits(int(runBits[*index]), uint32(count))
	case count > 0:
		w.Flag(true)
	}
}

// encodeLine writes one row of a component. The samples in the previous row become the samples that a decoder gets for the row.
//
// Parameters:
//   - s: the statistics.
//   - w: gets the codes.
//   - last: the previous row.
//   - src: the row.
//   - corner: the first sample of the row before the previous row.
//   - width: the number of samples in a row for all components.
//   - step: the distance between two samples of the component.
//   - component: the number of the component.
func encodeLine[T uint8 | uint16](s *State, w *bitio.Writer, last, src []T, corner, width, step, component int) {
	near := s.near
	isNear := func(a, b int) bool { return a-b <= near && b-a <= near }
	// restore returns the sample that a decoder gets, and the difference in units of the smallest difference.
	restore := func(sample, prediction int, isNegative bool) (value, difference int) {
		difference = sample - prediction
		if isNegative {
			difference = -difference
		}
		if near == 0 {
			return sample, difference
		}
		difference = s.quantize(difference)
		value = difference * s.step
		if isNegative {
			value = -value
		}
		return min(max(prediction+value, 0), s.Largest), difference
	}
	a := int(last[0])
	for x := 0; x < width; x += step {
		// The samples are: c b d
		//                  a x
		b := int(last[x])
		c, d := corner, b
		if x+step < width {
			d = int(last[x+step])
		}
		if isNear(d, b) && isNear(b, c) && isNear(c, a) {
			start := x
			for x < width && isNear(int(src[x]), a) {
				last[x] = T(a)
				x += step
			}
			s.writeRun(w, (x-start+step-1)/step, component, x >= width)
			if x >= width {
				return
			}
			b = int(last[x])
			kind, prediction := 0, b
			if isNear(a, b) {
				kind, prediction = 1, a
			}
			value, difference := restore(int(src[x]), prediction, kind == 0 && a > b)
			index := &s.runIndex[component]
			s.writeEnd(w, kind, int(runBits[*index]), difference)
			if *index > 0 {
				*index--
			}
			a = value
		} else {
			q := s.group(d-b)*81 + s.group(b-c)*9 + s.group(c-a)
			prediction := max(min(a, b), min(max(a, b), a+b-c)) // The median.
			isNegative := q < 0
			if isNegative {
				q = -q
				prediction -= s.offset[q]
			} else {
				prediction += s.offset[q]
			}
			prediction = min(max(prediction, 0), s.Largest)
			value, difference := restore(int(src[x]), prediction, isNegative)
			s.writeDifference(w, q, difference)
			a = value
		}
		last[x] = T(a)
		corner = b
	}
}

// Headers of the FFV1 encoder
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

// Ported to Go from libavcodec/ffv1enc.c in FFmpeg 9.1.

package ffv1

import (
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
)

// customTransitions is a table that is better than the default for most pictures.
var customTransitions = rangecoder.Transitions{
	0, 10, 10, 10, 10, 16, 16, 16, 28, 16, 16, 29, 42, 49, 20, 49,
	59, 25, 26, 26, 27, 31, 33, 33, 33, 34, 34, 37, 67, 38, 39, 39,
	40, 40, 41, 79, 43, 44, 45, 45, 48, 48, 64, 50, 51, 52, 88, 52,
	53, 74, 55, 57, 58, 58, 74, 60, 101, 61, 62, 84, 66, 66, 68, 69,
	87, 82, 71, 97, 73, 73, 82, 75, 111, 77, 94, 78, 87, 81, 83, 97,
	85, 83, 94, 86, 99, 89, 90, 99, 111, 92, 93, 134, 95, 98, 105, 98,
	105, 110, 102, 108, 102, 118, 103, 106, 106, 113, 109, 112, 114, 112, 116, 125,
	115, 116, 117, 117, 126, 119, 125, 121, 121, 123, 145, 124, 126, 131, 127, 129,
	165, 130, 132, 138, 133, 135, 145, 136, 137, 139, 146, 141, 143, 142, 144, 148,
	147, 155, 151, 149, 151, 150, 152, 157, 153, 154, 156, 168, 158, 162, 161, 160,
	172, 163, 169, 164, 166, 184, 167, 170, 177, 174, 171, 173, 182, 176, 180, 178,
	175, 189, 179, 181, 186, 183, 192, 185, 200, 187, 191, 188, 190, 197, 193, 196,
	197, 194, 195, 196, 198, 202, 199, 201, 210, 203, 207, 204, 205, 206, 208, 214,
	209, 211, 221, 212, 213, 215, 224, 216, 217, 218, 219, 220, 222, 228, 223, 225,
	226, 224, 227, 229, 240, 230, 231, 232, 233, 234, 235, 236, 238, 239, 237, 242,
	241, 243, 242, 244, 245, 246, 247, 248, 249, 250, 251, 252, 252, 253, 254, 255,
}

// levels has the lowest difference for each value above zero in a part of a [contextTable].
type levels []int

// These are the levels for samples with 8 bits and with more bits.
var (
	levels5      = levels{1, 4}
	levels11     = levels{1, 2, 5, 12, 35}
	levels5Deep  = levels{11, 50}
	levels9Deep  = levels{5, 13, 27, 56}
	unusedLevels levels
)

// newContextTables makes the tables: a small one, a large one with more neighbors, and possibly a very small one.
//
// Parameters:
//   - isShallow: true for the levels for 8 bits.
//   - selected: the number of the table that the encoder uses. The very small table is only in the stream if the encoder uses it.
func newContextTables(isShallow bool, selected int) []contextTable {
	few, many := levels5Deep, levels9Deep
	if isShallow {
		few, many = levels5, levels11
	}
	tables := []contextTable{
		newContextTable(many, many, many, unusedLevels, unusedLevels), newContextTable(many, many, few, few, few),
		newContextTable(few, few, unusedLevels, unusedLevels, unusedLevels),
	}
	return tables[:max(selected+1, 2)]
}

// newContextTable makes a table.
//
// Parameters:
//   - parts: the levels for each difference between two neighbors.
func newContextTable(parts ...levels) (t contextTable) {
	count := 1
	for i, part := range parts {
		values, level := &t.values[i], 0
		for v := 1; v < 128; v++ {
			if level < len(part) && v >= part[level] {
				level++
			}
			values[v] = int16(count * level)
			values[256-v] = -values[v]
		}
		values[128] = -values[127]
		count *= 2*len(part) + 1
	}
	t.count = (count + 1) / 2
	return t
}

// write writes the table. Refer to [contextTable.read].
//
// Parameters:
//   - w: gets the numbers.
func (t *contextTable) write(w *rangecoder.Encoder) {
	for i := range t.values {
		values, s := &t.values[i], rangecoder.NewStates()
		start := 0
		for at := 1; at <= 128; at++ {
			if at == 128 || values[at] != values[at-1] {
				w.Number(&s, int32(at-start-1), false)
				start = at
			}
		}
	}
}

// writeProperties writes the transitions of the arithmetic coder and the properties of the samples.
//
// Parameters:
//   - w: gets the numbers.
//   - s: the states.
func (h *header) writeProperties(w *rangecoder.Encoder, s *rangecoder.States) {
	w.Number(s, int32(h.coder), false)
	if h.coder == coderCustom {
		for i := 1; i < len(h.transitions); i++ {
			w.Number(s, int32(h.transitions[i])-int32(rangecoder.Default[i]), true)
		}
	}
	w.Number(s, int32(h.colors), false)
	if h.version > 0 {
		w.Number(s, int32(h.depth), false)
	}
	w.Bit(&s[0], h.hasChroma)
	w.Number(s, int32(h.shiftX), false)
	w.Number(s, int32(h.shiftY), false)
	w.Bit(&s[0], h.hasAlpha)
}

// extradata returns the header that the streams have since version 2.
func (s *encoderSettings) extradata() []byte {
	var w rangecoder.Encoder
	w.Reset(nil)
	states := rangecoder.NewStates()
	number := func(v int) { w.Number(&states, int32(v), false) }
	flag := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	if number(s.major()); s.major() > 2 {
		number(s.version & 0xFFFF)
	}
	s.writeProperties(&w, &states)
	if s.colors == colorBayer {
		number(0) // The order of the sensor colors.
	}
	number(s.columns - 1)
	number(s.rows - 1)
	number(len(s.tables))
	for i := range s.tables {
		s.tables[i].write(&w)
	}
	s.writeInitialStates(&w, &states)
	if s.major() > 2 {
		number(s.checksums)
		number(flag(s.keyDistance < 2))
		if s.version >= minor(4, 4) {
			number(flag(s.isFloat))
		}
	}
	return appendChecksum(w.Finish(false), 0, s.firstChecksum)
}

// writeInitialStates writes the states of the arithmetic coder at the start of a slice. Refer to [header.readInitialStates].
//
// Parameters:
//   - w: gets the numbers.
//   - s: the states.
func (h *header) writeInitialStates(w *rangecoder.Encoder, s *rangecoder.States) {
	differences := make([]rangecoder.States, len(s))
	for i := range differences {
		differences[i].Reset()
	}
	for i := range h.tables {
		t := &h.tables[i]
		if w.Bit(&s[0], t.initial != nil); t.initial == nil {
			continue
		}
		previous := rangecoder.NewStates()
		for c := range t.initial {
			for k, v := range t.initial[c] {
				w.Number(&differences[k], int32(int8(v-previous[k])), true)
			}
			previous = t.initial[c]
		}
	}
}

// writeKeyHeader writes the properties in a key frame. Since version 3, a key frame has no such properties.
//
// Parameters:
//   - w: gets the numbers.
func (e *encoder) writeKeyHeader(w *rangecoder.Encoder) {
	s := rangecoder.NewStates()
	switch e.major() {
	case 0, 1:
		w.Number(&s, int32(e.major()), false)
		e.writeProperties(w, &s)
		e.tables[e.context].write(w)
	case 2:
		w.Number(&s, int32(len(e.slices)), false)
		width, height := e.stream.Width, e.stream.Height
		for i := range e.slices {
			p := &e.slices[i]
			for _, v := range []int{
				(p.x + 1) * e.columns / width, (p.y + 1) * e.rows / height, (p.width+1)*e.columns/width - 1, (p.height+1)*e.rows/height - 1,
			} {
				w.Number(&s, int32(v), false)
			}
			for range e.contextPlanes() {
				w.Number(&s, int32(e.context), false)
			}
		}
	}
}

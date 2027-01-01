// The units of the stream in the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder/nal.h and encoder/nal.cpp in x265 4.2, commit e444744c.

package x265

// nalUnspecified is the type of a unit with data that the H.265 specification does not describe.
const nalUnspecified = 62

// unit is one unit of the stream. The bytes have the start code or the size at the start.
type unit struct {
	kind       int
	first, end int // The position in the buffer of the list.
}

// size returns the number of bytes.
func (u *unit) size() int { return u.end - u.first }

// unitList collects the units of a picture.
type unitList struct {
	units  []unit
	buffer []byte
	rows   []byte // The data of the rows, which the next unit gets after its header.
	annexB bool   // Put a start code before each unit. If not, put its size.
}

// reset removes all units.
func (l *unitList) reset() { l.units, l.buffer = l.units[:0], l.buffer[:0] }

// add puts a unit at the end of the list.
//
// Parameters:
//   - kind: The type of the unit.
//   - payload: The data.
//   - layer: The number of the temporal layer plus 1.
func (l *unitList) add(kind int, payload []byte, layer int) {
	first := len(l.buffer)
	out := l.buffer
	switch {
	case !l.annexB || len(l.units) == 0 || kind == nalVPS || kind == nalSPS || kind == nalPPS || kind == nalUnspecified:
		out = append(out, 0, 0, 0, 1)
	default:
		out = append(out, 0, 0, 1)
	}
	out = append(out, byte(kind)<<1, byte(layer))
	// Three bytes with the values 0, 0 and a value from 0 to 3 must not occur. The encoder puts the byte 3 between them.
	for i, b := range payload {
		if n := len(out); i > 2 && out[n-2] == 0 && out[n-3] == 0 && out[n-1] <= 3 && kind != nalUnspecified {
			last := out[n-1]
			out[n-1] = 3
			out = append(out, last)
		}
		out = append(out, b)
	}
	out = append(out, l.rows...)
	l.rows = l.rows[:0]
	if out[len(out)-1] == 0 {
		out = append(out, 3)
	}
	if !l.annexB {
		size := len(out) - first - 4
		out[first], out[first+1], out[first+2], out[first+3] = byte(size>>24), byte(size>>16), byte(size>>8), byte(size)
	}
	l.buffer = out
	l.units = append(l.units, unit{kind: kind, first: first, end: len(out)})
}

// addRows keeps the data of the rows for the next unit. It returns the number of bytes in each row but the last one.
// The second result is the largest of these numbers.
//
// Parameters:
//   - rows: The data of the rows.
func (l *unitList) addRows(rows []bitstream) (sizes []int, largest int) {
	out := l.rows[:0]
	for i := range rows {
		first := len(out)
		for _, b := range rows[i].bytes {
			if n := len(out); n >= 2 && out[n-2] == 0 && out[n-1] == 0 && b <= 3 {
				out = append(out, 3)
			}
			out = append(out, b)
		}
		if i < len(rows)-1 {
			sizes = append(sizes, len(out)-first)
			largest = max(largest, len(out)-first)
		}
	}
	l.rows = out
	return sizes, largest
}

// take returns copies of the units, and removes them from the list.
func (l *unitList) take() []Unit {
	units, data := make([]Unit, len(l.units)), append([]byte(nil), l.buffer...)
	for i, u := range l.units {
		units[i] = Unit{Type: u.kind, Data: data[u.first:u.end:u.end]}
	}
	l.reset()
	return units
}

// Groups of equal pixels
// Copyright (c) 2007 Bobby Bingham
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

// Ported to Go from libavcodec/rle.c in FFmpeg 9.1.

package picture

// mostInRun is the largest number of pixels in a group of [AppendRuns].
const mostInRun = 127

// AppendRuns compresses a row. The result has groups of equal pixels, with only one of them, and groups of different pixels.
//
// Parameters:
//   - out: the function appends the result to it.
//   - row: the pixels.
//   - size: the number of bytes of a pixel.
//   - appendCount: writes the number of pixels before a group.
func AppendRuns(out, row []byte, size int, appendCount func(out []byte, count int, isRun bool) []byte) []byte {
	for len(row) > 0 {
		if count := countEqual(row, size); count > 1 {
			out = append(appendCount(out, count, true), row[:size]...)
			row = row[count*size:]
			continue
		}
		count := countDifferent(row, size)
		out = append(appendCount(out, count, false), row[:count*size]...)
		row = row[count*size:]
	}
	return out
}

// countEqual returns the number of equal pixels at the start of a row.
//
// Parameters: refer to [AppendRuns].
func countEqual(row []byte, size int) int {
	row = row[:min(len(row), mostInRun*size)]
	i := size
	for i < len(row) && row[i] == row[i-size] {
		i++
	}
	return i / size
}

// countDifferent returns the number of pixels until a group of equal pixels starts.
//
// Parameters: refer to [AppendRuns].
func countDifferent(row []byte, size int) int {
	row = row[:min(len(row), mostInRun*size)]
	if size == 1 {
		for i := 1; i < len(row); i++ {
			// Two equal bytes between different ones need less space in the same group.
			if row[i] == row[i-1] && (i+1 == len(row) || row[i] == row[i+1]) {
				return i - 1
			}
		}
		return len(row)
	}
	for i := size; i < len(row); i += size {
		if equal := string(row[i:i+size]) == string(row[i-size:i]); equal {
			return i/size - 1
		}
	}
	return len(row) / size
}

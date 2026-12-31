// Requests to load samples before a decoder uses them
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

// Package prefetch asks the processor to load data into its cache. A video decoder reads each block of samples from a different
// position in a large picture, thus the processor cannot find the subsequent position itself, and waits for the memory. A request some
// blocks before the use removes a large part of this time.
//
// The requests do not change the results. On processors without assembly in this package, the functions do nothing.
package prefetch

import "unsafe"

// Rows asks for one part of the cache, usually 64 bytes, in each of some rows. It ignores rows outside the plane.
//
// Parameters:
//   - plane: the samples.
//   - at: the position of the first sample. It can be outside the plane.
//   - stride: the distance between two rows. It is not negative.
//   - rows: the number of rows. It is not zero.
func Rows[P ~uint8 | ~uint16](plane []P, at, stride, rows int) {
	if !isUsed || at < 0 || at+(rows-1)*stride >= len(plane) {
		return
	}
	load(unsafe.Pointer(&plane[at]), stride*int(unsafe.Sizeof(plane[0])), rows)
}

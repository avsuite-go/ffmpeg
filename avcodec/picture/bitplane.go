// Pictures with bit planes
// Copyright (c) 2011-2012 Paul B Mahol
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

// Ported to Go from libavcodec/cdxl.c in FFmpeg 9.1.

package picture

import "encoding/binary"

// spread has the 8 bits of each byte value as 8 bytes. The high bit is in the first byte.
var spread = func() (table [256]uint64) {
	for v := range table {
		for bit := range 8 {
			table[v] |= uint64(v>>(7-bit)&1) << (8 * bit)
		}
	}
	return table
}()

// AddPlane sets one bit of each pixel in a row. The other bits do not change.
//
// Parameters:
//   - dst: the pixels, with one byte for each.
//   - src: the bits. The high bit of the first byte is for the first pixel.
//   - plane: the number of the bit in the pixels.
func AddPlane(dst, src []byte, plane int) {
	shift := uint(plane) & 7
	for len(dst) >= 8 && len(src) > 0 {
		binary.LittleEndian.PutUint64(dst, binary.LittleEndian.Uint64(dst)|spread[src[0]]<<shift)
		dst, src = dst[8:], src[1:]
	}
	if len(src) > 0 {
		for x := range dst {
			dst[x] |= src[0] >> (7 - x) & 1 << shift
		}
	}
}

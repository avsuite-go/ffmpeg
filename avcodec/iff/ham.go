// Mode "hold and modify" of IFF bitmaps
// Copyright (c) 2010 Peter Ross <pross@xvid.org>
// Copyright (c) 2010 Sebastian Vater <cdgs.basty@googlemail.com>
// Copyright (c) 2016 Paul B Mahol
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

// Ported to Go from libavcodec/iff.c in FFmpeg 9.1.

package iff

import "encoding/binary"

// hamStep tells how a code changes the color of the last pixel.
type hamStep struct{ keep, set uint32 }

// hamTable has the step for each code in the mode "hold and modify".
type hamTable [512]hamStep

// start makes the table. A code selects a color, or it changes the blue, the red or the green component.
//
// Parameters:
//   - colors: the colors. There are 16 or 64.
//   - bits: the number of bits in a color.
func (h *hamTable) start(colors []uint32, bits int) {
	const opaque = 0xFF000000
	count := len(colors)
	for i, color := range colors {
		h[i] = hamStep{set: color}
		value := uint32(i) << (8 - bits)
		value |= value >> bits
		h[i+count] = hamStep{0xFF00FFFF, opaque | value<<16}
		h[i+count*2] = hamStep{0xFFFFFF00, opaque | value}
		h[i+count*3] = hamStep{0xFFFF00FF, opaque | value<<8}
	}
}

// addMask copies the table for the codes that have the bit of the mask.
//
// Parameters:
//   - depth: the number of bit planes with the mask.
//   - isMasked: the picture has a mask. If not, the function does nothing.
func (h *hamTable) addMask(depth int, isMasked bool) {
	if !isMasked {
		return
	}
	count := 256
	if depth <= 7 {
		count = 64
	}
	const opaque = 0xFF000000
	for i := range count {
		// The two parts overlap if the picture has a small number of bit planes. The function then copies steps that it changed before.
		step := h[i]
		h[1<<(depth-1)+i] = hamStep{step.keep | opaque, step.set | opaque}
	}
}

// paint writes the pixels of a row.
//
// Parameters:
//   - dst: the pixels, with 32 bits for each.
//   - codes: the codes.
func (h *hamTable) paint(dst, codes []byte) {
	color := h[0].set
	for x, code := range codes {
		step := h[code]
		color = color&step.keep | step.set
		binary.LittleEndian.PutUint32(dst[4*x:], color)
	}
}

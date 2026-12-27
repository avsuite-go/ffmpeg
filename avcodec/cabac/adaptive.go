// Binary symbols with two estimates of the probability
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/cabac.c in FFmpeg 9.1.

package cabac

import "math/bits"

// Adaptive is the state of a context of VVC. It has two estimates of the probability of a one. The fast estimate follows changes
// quickly, and the slow estimate is more precise.
type Adaptive struct {
	fast, slow           uint16
	fastShift, slowShift uint8
}

// Reset changes the state to the state at the start of a slice.
//
// Parameters:
//   - value: the slope and the offset of the estimate from the specification.
//   - shifts: the speeds of the two estimates from the specification.
//   - qp: the quantizer from 0 to 63.
func (a *Adaptive) Reset(value, shifts uint8, qp int) {
	estimate := uint16(min(max(((int(value>>3)-4)*(qp-16)>>1)+int(value&7)*18+1, 1), 127))
	a.fast, a.slow = estimate<<3, estimate<<7
	a.fastShift = shifts>>2 + 2
	a.slowShift = shifts&3 + 3 + a.fastShift
}

// Adapt reads one binary symbol with a context of VVC.
//
// Parameters:
//   - a: the state of the context.
func (d *Decoder) Adapt(a *Adaptive) int {
	estimate := int32(a.slow) + int32(a.fast)<<4
	expected := -(estimate >> 14) // All bits are ones if a one is more probable.
	low := (d.width>>5*(uint32(estimate^expected&0x7FFF)>>9))>>1 + 4
	width := d.width - low
	scaled := uint64(width) << (uint(d.spare) & 63)
	// The mask has only ones for the less probable symbol.
	mask := int64(scaled-d.value-1) >> 63
	d.value -= scaled & uint64(mask)
	width += (low - width) & uint32(mask)
	shift := bits.LeadingZeros32(width) - 23
	d.width = width << (uint(shift) & 31)
	if d.spare -= shift; d.spare < 0 {
		d.refill()
	}
	symbol := uint16(expected ^ int32(mask))
	a.fast += symbol&1023>>(a.fastShift&15) - a.fast>>(a.fastShift&15)
	a.slow += symbol&16383>>(a.slowShift&15) - a.slow>>(a.slowShift&15)
	return int(symbol & 1)
}

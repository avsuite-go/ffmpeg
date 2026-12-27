// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import "github.com/avsuite-go/ffmpeg/internal/audiodec"

const (
	mostLines   = 2048 // The largest number of spectral lines of a frame.
	mostWindows = 16   // The largest number of transforms in a frame.
	mostBands   = 63   // The largest number of bands of scale factors in a transform.
	halvedFrame = 1536 // If a frame is as long as this, its two halves can have different transforms.
)

// framing divides a frame into transforms. Adjacent transforms with similar sound are a group: they have the same scale factors.
type framing struct {
	isLong  bool // There is only one transform.
	useSide bool // The channel uses sideBands and not bands.

	lengths   [2]int // The lengths of the transforms in the two halves of the frame.
	bands     [2]int // The number of bands that contain lines.
	sideBands [2]int // The number of bands for the second channel of a pair.

	windows   int // The number of transforms.
	groups    int
	second    int // The first group in the second half, if the lengths are different.
	windowsIn [mostWindows]int
}

// part returns the half of the frame to which a group belongs. If the two halves are equal, the result is 0.
//
// Parameters:
//   - g: the index of the group.
func (f *framing) part(g int) int {
	if f.lengths[0] != f.lengths[1] && g >= f.second {
		return 1
	}
	return 0
}

// length returns the length of the transforms of a group.
//
// Parameters:
//   - g: the index of the group.
func (f *framing) length(g int) int { return f.lengths[f.part(g)] }

// bandCount returns the number of bands of a group.
//
// Parameters:
//   - g: the index of the group.
func (f *framing) bandCount(g int) int {
	if f.useSide {
		return f.sideBands[f.part(g)]
	}
	return f.bands[f.part(g)]
}

// bandBits returns the size of the number of bands.
//
// Parameters:
//   - length: the length of the transform.
//   - isSide: the number is for the second channel of a pair.
func bandBits(length int, isSide bool) int {
	switch {
	case !isSide && length >= 384:
		return 6
	case !isSide && length >= 192, isSide && length >= 480:
		return 5
	case !isSide, length >= 240:
		return 4
	}
	return 3
}

// The parts of the framing that depend on the type of the channel.
type channelKind int

const (
	mainChannel channelKind = iota
	sideChannel             // The second channel of a pair, which can have a smaller bandwidth.
	pairChannel             // The first channel of a pair. The framing also contains the number of bands for the second one.
)

// readFraming reads the framing.
//
// Parameters:
//   - r: the reader.
//   - base: the length of the frame.
//   - kind: the type of the channel.
func readFraming(r *reader, base int, kind channelKind) (f framing, err error) {
	f.lengths = [2]int{base, base}
	halves := 1
	if base < halvedFrame {
		shift := r.number(2)
		length := base >> 3 << shift
		if base <= 512 {
			length = base >> 2 << shift
		}
		if length > base {
			return f, audiodec.ErrPacket
		}
		f.lengths = [2]int{length, length}
		f.isLong = length == base
	} else if f.isLong = r.Flag(); !f.isLong {
		first := base >> 4 << r.Bits(2)
		if f.lengths = [2]int{first, base >> 4 << r.Bits(2)}; f.lengths[0] != f.lengths[1] {
			halves = 2
		}
	}
	f.useSide = kind == sideChannel
	for i := range halves {
		if f.useSide {
			f.sideBands[i] = r.number(bandBits(f.lengths[i], true))
		} else if f.bands[i] = r.number(bandBits(f.lengths[i], false)); kind == pairChannel {
			f.sideBands[i] = r.number(bandBits(f.lengths[i], false))
		}
		if most := len(bandOffsets[f.lengths[i]]) - 1; f.bands[i] > most || f.sideBands[i] > most {
			return f, audiodec.ErrPacket
		}
	}

	// A bit tells if a transform belongs to the same group as the one before it. Transforms with different lengths never do.
	inFirst := base / f.lengths[0]
	f.windows = inFirst
	if halves == 2 {
		inFirst /= 2
		f.windows = inFirst + base/2/f.lengths[1]
	}
	f.groups = 1
	f.windowsIn[0] = 1
	for w := 1; w < f.windows; w++ {
		isBorder := halves == 2 && w == inFirst
		if isBorder {
			f.second = f.groups
		}
		if isBorder || !r.Flag() {
			f.groups++
		}
		f.windowsIn[f.groups-1]++
	}
	return f, nil
}

// readLowFraming reads the framing of the channel for low frequencies, which always has one transform.
//
// Parameters:
//   - r: the reader.
//   - base: the length of the frame.
func readLowFraming(r *reader, base int) framing {
	size := 2
	if base >= halvedFrame {
		size = 3
	}
	return framing{
		isLong: true, lengths: [2]int{base, base}, bands: [2]int{r.number(size)}, windows: 1, groups: 1, windowsIn: [mostWindows]int{1},
	}
}

// limited returns the framing for a channel that belongs to a channel with this framing, but that has fewer bands.
//
// Parameters:
//   - longest: the longest transform for which the number of bands is.
//   - bands: the number of bands.
func (f framing) limited(longest, bands int) (framing, error) {
	f.useSide = false
	for i, length := range f.lengths {
		if f.bands[i] = bands; length != longest {
			table := sideBands[[2]int{longest, length}]
			if bands >= len(table) {
				return f, audiodec.ErrPacket
			}
			f.bands[i] = int(table[bands])
		}
		if f.bands[i] >= len(bandOffsets[length]) {
			return f, audiodec.ErrPacket
		}
	}
	return f, nil
}

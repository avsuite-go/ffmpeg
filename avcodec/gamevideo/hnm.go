// HNM 4 video decoder
// Copyright (c) 2012 David Kment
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

// Ported to Go from libavcodec/hnm4video.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// hnm decodes the videos of games from Cryo Interactive. In the version 4 of the format, the pixels of each pair of rows alternate: a
// pixel of the first row, then the pixel below it. The version 4A has normal rows.
type hnm struct {
	screen
	page, last []byte // The current page and the page before it.
	isA        bool   // This is the version 4A.
}

func init() {
	register("hnm4video", "hnm4video", "HNM 4 video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		const versionA = 0x4A
		if len(stream.Extradata) == 0 {
			return nil, picture.Invalid("size of the header")
		}
		if stream.Height&1 != 0 {
			return nil, picture.Invalid("size of the picture")
		}
		d := &hnm{screen: newScreen(stream), isA: stream.Extradata[0] == versionA}
		d.page, d.last = make([]byte, len(d.pixels)), make([]byte, len(d.pixels))
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *hnm) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 8
		palette    = "PL"
		complete   = "IZ"
		change     = "IU"
	)
	data := packet.Data
	if len(data) < headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	r := bitio.NewBytes(data[headerSize:])
	switch string(data[4:6]) {
	case palette:
		d.readPalette(&r, d.isA && data[7]&0x80 != 0)
		return nil, nil
	case complete:
		if r.Left() < 4 {
			return nil, picture.Invalid("size of the packet")
		}
		r.Skip(4)
		d.readComplete(&r)
		copy(d.last, d.page)
		d.draw()
		return d.showAs(true)
	case change:
		if d.isA {
			d.readChangesA(&r)
		} else if !d.readChanges(&r) {
			return nil, picture.Invalid("data of the picture")
		}
		d.draw()
		d.page, d.last = d.last, d.page
		return d.showAs(false)
	}
	return nil, picture.Invalid("type of the packet")
}

// draw makes the picture from the current page.
func (d *hnm) draw() {
	if d.isA {
		copy(d.pixels, d.page)
		return
	}
	for y := 0; y < d.Stream.Height; y += 2 {
		pairs := d.page[y*d.stride:][:2*d.stride]
		top, bottom := d.row(y), d.row(y+1)
		for x := range top {
			top[x], bottom[x] = pairs[2*x], pairs[2*x+1]
		}
	}
}

// readPalette changes some colors.
//
// Parameters:
//   - r: the data.
//   - isEightBits: each component of a color has 8 bits, and not 6 bits.
func (d *hnm) readPalette(r *bitio.Bytes, isEightBits bool) {
	const end = 255
	for r.Left() > 0 {
		first, count := int(r.Byte()), int(r.Byte())
		if first == end && count == end {
			return
		}
		if count == 0 {
			count = len(d.palette)
		}
		for i := range count {
			color := r.Big24()
			if !isEightBits {
				color <<= 2
			}
			d.palette[(first+i)%len(d.palette)] = color | picture.Opaque
		}
	}
}

// readComplete reads a page that does not depend on the last one. An error only stops the function.
//
// Parameters:
//   - r: the data. There are groups of 32 flags between the bytes.
func (d *hnm) readComplete(r *bitio.Bytes) {
	var flags uint32
	left := 0 // The number of flags in the group.
	flag := func() int {
		if left == 0 {
			flags, left = r.Little32(), 32
		}
		v := flags >> 31
		flags <<= 1
		left--
		return int(v)
	}
	for at := 0; r.Left() > 0; {
		if flag() != 0 {
			if at >= len(d.page) {
				return
			}
			d.page[at] = r.Byte()
			at++
			continue
		}
		var count, from int
		if flag() != 0 {
			v := int(r.Little16())
			from = at + v>>3 - 0x2000
			if count = v & 7; count == 0 {
				if count = int(r.Byte()); count == 0 {
					return
				}
			}
		} else {
			count = 2 * flag()
			count += flag()
			from = at + int(r.Byte()) - 0x100
		}
		count += 2
		if from < 0 || max(from, at)+count >= len(d.page) {
			return
		}
		repeat(d.page, at, at-from, count)
		at += count
	}
}

// readChanges reads the differences from the last page of the version 4. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *hnm) readChanges(r *bitio.Bytes) bool {
	const (
		counts     = 0x1F // If this is 0, there is a different command.
		isLast     = 0x20 // The pixels come from the last page.
		isAbove    = 0x40 // The first pixel of each pair comes from the pair of rows above.
		isBackward = 0x80 // The pairs of pixels come from right to left.

		onePair   = 0
		skip      = 1
		longSkip  = 2
		sameColor = 3
	)
	size := len(d.page)
	for at := 0; r.Left() > 0; {
		command := r.PeekByte()
		count := 2 * int(command&counts)
		if count == 0 {
			r.Skip(1)
			switch command >> 5 {
			case onePair:
				if at+2 > size {
					return false
				}
				d.page[at], d.page[at+1] = r.Byte(), r.Byte()
				at += 2
			case skip:
				at += 2 * int(r.Byte())
			case longSkip:
				at += 2 * int(r.Little16())
			case sameColor:
				count = 2 * int(r.Byte())
				if at+count > size {
					return false
				}
				fill(d.page[at:at+count], r.Byte())
				at += count
			default:
				return true
			}
			if at > size {
				return false
			}
			continue
		}
		r.Skip(1)
		v := int(r.Little16())
		from := at + v&^1 - 0x8000
		lowest, step, first := 0, 2, 0
		if command&isAbove != 0 {
			first = 1 - 2*d.stride
			lowest = -first
		}
		last := from + count
		if command&isBackward != 0 {
			step, last = -2, from+2
			lowest += count - 2
		}
		if last > size || at+count > size || from < lowest {
			return false
		}
		src := d.page
		if command&isLast != 0 {
			src = d.last
		}
		second := 1
		if first != 0 {
			second = 0
		}
		dst := d.page[at : at+count]
		for i := 0; i < count; i += 2 {
			dst[i] = src[from+first]
			dst[i+1] = src[from+second]
			from += step
		}
		if v&1 != 0 {
			for i := 0; i < count; i += 2 {
				dst[i], dst[i+1] = dst[i+1], dst[i]
			}
		}
		at += count
	}
	return true
}

// readChangesA reads the differences from the last page of the version 4A. Each command is for two rows. An error only stops the
// function.
//
// Parameters:
//   - r: the data.
func (d *hnm) readChangesA(r *bitio.Bytes) {
	const (
		counts = 0x3F // If this is 0, there is a different command.
		isLast = 0x40 // The pixels come from the last page.
		isBack = 0x80 // The position is before the current one.

		skip     = 0
		onePixel = 1
		skipRow  = 2
	)
	size, width := len(d.page), d.stride
	for at := 0; r.Left() > 0; {
		command := r.Byte()
		count := int(command & counts)
		if count == 0 {
			switch command >> 6 {
			case skip:
				at += int(r.Byte())
			case onePixel:
				if at+width >= size {
					return
				}
				d.page[at] = r.Byte()
				d.page[at+width] = r.Byte()
				at++
			case skipRow:
				at += width
			default:
				return
			}
			if at > size {
				return
			}
			continue
		}
		from := at + int(r.Little16())
		if command&isBack != 0 {
			from -= 1 << 16
		}
		if from < 0 || max(from, at)+width+count >= size {
			return
		}
		src := d.page
		if command&isLast != 0 {
			src = d.last
		}
		for i := range count {
			d.page[at+i] = src[from+i]
			d.page[at+i+width] = src[from+i+width]
		}
		at += count
	}
}

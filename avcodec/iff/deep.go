// RGB pictures of IFF files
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

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// painter writes pixels from the left to the right and from the top to the bottom.
type painter struct {
	*avutil.Frame
	x, y int
}

// next returns the parts of the current row that are at the position, and it moves the position. It returns nil after the end of the
// picture.
//
// Parameters:
//   - count: the largest number of pixels.
//   - size: the number of bytes in a pixel.
func (p *painter) next(count, size int) []byte {
	if p.y >= p.Height {
		return nil
	}
	count = min(count, p.Width-p.x)
	dst := picture.Row(p.Frame, 0, p.y)[p.x*size:][:count*size]
	if p.x += count; p.x == p.Width {
		p.x, p.y = 0, p.y+1
	}
	return dst
}

// repeat writes a pixel again and again. It returns false at the end of the picture.
//
// Parameters:
//   - pixel: the bytes of the pixel.
//   - count: the number of pixels.
func (p *painter) repeat(pixel []byte, count int) bool {
	for count > 0 && p.y < p.Height {
		dst := p.next(count, len(pixel))
		picture.Repeat(dst, pixel)
		count -= len(dst) / len(pixel)
	}
	return p.y < p.Height
}

// readRun returns the length of a run. If the short length is 0, a longer one is in the data.
//
// Parameters:
//   - r: the data.
//   - short: the short length.
func readRun(r *bitio.Bytes, short int) int {
	if short == 0 {
		short = int(r.Byte())
	}
	if short == 0 {
		short = int(r.Big16())
	}
	return short
}

// readRGB8 reads runs of pixels with 24 bits.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
func readRGB8(f *avutil.Frame, r *bitio.Bytes) {
	p := painter{Frame: f}
	for r.Left() >= 4 {
		v := r.Big32()
		pixel := [4]byte{byte(v >> 8), byte(v >> 16), byte(v >> 24), 0xFF}
		if count := readRun(r, int(v&0x7F)); count == 0 || !p.repeat(pixel[:], count) {
			return
		}
	}
}

// readRGBN reads runs of pixels with 12 bits.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
func readRGBN(f *avutil.Frame, r *bitio.Bytes) {
	p := painter{Frame: f}
	for r.Left() >= 2 {
		v := r.Big16()
		pixel := [2]byte{byte(v >> 4), byte(v >> 12)}
		if count := readRun(r, int(v&7)); count == 0 || !p.repeat(pixel[:], count) {
			return
		}
	}
}

// readDeep reads a picture of the type DEEP without compression.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
func readDeep(f *avutil.Frame, r *bitio.Bytes) {
	size := f.PixelFormat.Descriptor().BitsPerPixel() / 8
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:f.Width*size]
		r.Read(row)
		if f.PixelFormat == avutil.PixelFormatRGBA {
			// The alpha value has only 4 bits.
			for x := 3; x < len(row); x += 4 {
				row[x] = row[x]&0xF0 | row[x]>>4
			}
		}
	}
}

// readDeepRuns reads runs of pixels with 32 bits.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
func readDeepRuns(f *avutil.Frame, r *bitio.Bytes) {
	const size = 4
	p := painter{Frame: f}
	for r.Left() > size {
		count := int(int8(r.Byte()))
		if count < 0 {
			if !p.repeat(r.Next(size), 1-count) {
				return
			}
			continue
		}
		// After a part of a row, the C version does not count one pixel. The files depend on this.
		for i := 0; i <= count; i++ {
			dst := p.next(count+1-i, size)
			if dst == nil || r.Left() < len(dst) {
				return
			}
			i += r.Read(dst) / size
		}
		if p.y >= f.Height {
			return
		}
	}
}

// readDeepDeltas reads a picture that has the differences between the pixels. A row has one component after the other one.
//
// Parameters:
//   - f: the picture, with 32 bits in a pixel.
//   - data: the data, with a number of 4 bits for each difference.
//   - deltas: the difference for each number. After the difference 0 there is a number of equal pixels.
func readDeepDeltas(f *avutil.Frame, data []byte, deltas *[16]int16) {
	const components = 4
	at := 0
	next := func() (v int) {
		if at < 2*len(data) {
			v = int(data[at>>1]>>(4*(^at&1))) & 15
		}
		at++
		return v
	}
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:f.Width*components]
		for component := range components {
			value := byte(0)
			for x := component; x < len(row); {
				if at >= 2*len(data) {
					return
				}
				count := 1
				if delta := deltas[next()]; delta != 0 {
					value += byte(delta)
				} else if at >= 2*len(data) {
					return
				} else {
					count = next() + 1
				}
				for ; count > 0 && x < len(row); count-- {
					row[x] = value
					x += components
				}
			}
			at = (at + 1) &^ 1
		}
	}
}

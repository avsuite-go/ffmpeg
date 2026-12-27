// Random packets for the tests of the decoders for screen codecs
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

package screen_test

import (
	"encoding/binary"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) { codectest.CompareRandom(t, "vmnc", "vmnc", 100, 5, makeVMware) }

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"vmnc": makeVMware})
}

// makeVMware makes a picture of the VMware screen recorder.
//
// Parameters:
//   - m: the source of the random numbers.
func makeVMware(m *codectest.Maker) {
	const (
		tiles  = 5
		cursor = 'W'<<24 | 'M'<<16 | 'V'<<8 | 'd'
	)
	count := 0
	m.Big(0, 0)
	rectangle := func(x, y, width, height, kind int) {
		m.Big(x, y, width, height)
		m.Big32(kind)
		count++
	}
	if len(m.Clip.Packets) == 0 {
		m.Clip.BitsPerCodedSample = m.One(8, 16, 24, 32)
		rectangle(0, 0, m.Width, m.Height, cursor+5)
		m.Big(0)
		m.Data = append(m.Data, byte(m.IntN(2)))
		m.Noise(13)
		rectangle(0, 0, m.Width, m.Height, 0)
		m.Noise(m.Width * m.Height * depthOf(m))
	}
	depth := depthOf(m)
	for range m.IntN(5) {
		x, y := m.IntN(m.Width), m.IntN(m.Height)
		width, height := 1+m.IntN(m.Width-x), 1+m.IntN(m.Height-y)
		switch m.IntN(6) {
		case 0:
			rectangle(x, y, width, height, 0)
			m.Noise(width * height * depth)
		case 1, 2:
			rectangle(x, y, width, height, tiles)
			makeTiles(m, width, height, depth)
		case 3:
			width, height = 1+m.IntN(min(20, m.Width)), 1+m.IntN(min(20, m.Height))
			rectangle(m.IntN(m.Width-width+1), m.IntN(m.Height-height+1), width, height, cursor)
			m.Noise(2 + 2*width*height*depth)
		case 4:
			rectangle(x, y, 0, 0, cursor+2)
		case 5:
			kind := m.IntN(4)
			rectangle(x, y, 0, 0, cursor+[]int{1, 3, 4, 6}[kind])
			m.Noise([]int{2, 10, 4, 2}[kind])
		}
	}
	binary.BigEndian.PutUint16(m.Data[2:], uint16(count))
}

// depthOf returns the number of bytes in a pixel.
//
// Parameters:
//   - m: has the stream.
func depthOf(m *codectest.Maker) int {
	return map[int]int{8: 1, 16: 2, 24: 4, 32: 4}[m.Clip.BitsPerCodedSample]
}

// makeTiles makes the tiles of a rectangle.
//
// Parameters:
//   - m: the source of the random numbers.
//   - width, height: the size of the rectangle.
//   - depth: the number of bytes in a pixel.
func makeTiles(m *codectest.Maker, width, height, depth int) {
	for y := 0; y < height; y += 16 {
		for x := 0; x < width; x += 16 {
			columns, rows := min(16, width-x), min(16, height-y)
			flags := m.IntN(32)
			m.Data = append(m.Data, byte(flags))
			if flags&1 != 0 {
				m.Noise(columns * rows * depth)
				continue
			}
			m.Noise((flags>>1&1 + flags>>2&1) * depth)
			if flags&8 == 0 {
				continue
			}
			parts := m.IntN(6)
			m.Data = append(m.Data, byte(parts))
			for range parts {
				if flags&16 != 0 {
					m.Noise(depth)
				}
				left, top := m.IntN(columns), m.IntN(rows)
				m.Data = append(m.Data, byte(left<<4|top), byte(m.IntN(columns-left)<<4|m.IntN(rows-top)))
			}
		}
	}
}

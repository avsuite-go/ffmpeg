// Random packets for the tests of the decoder for IFF bitmaps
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

package iff_test

import (
	"encoding/binary"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// setHeader makes the header of a stream.
//
// Parameters:
//   - m: the first packet.
//   - tag: the type of the file.
//   - compression: the type of compression.
//   - bits: the number of bits in a pixel for the decoder.
//   - depth: the number of bit planes.
//   - hold: the number of bits in a color for the mode "hold and modify", or 0.
//   - mask: the type of transparency.
func setHeader(m *codectest.Maker, tag string, compression, bits, depth, hold, mask int) {
	const size = 41
	m.Clip.Tag = binary.LittleEndian.Uint32([]byte(tag))
	m.Clip.BitsPerCodedSample = bits
	m.Data = []byte{0, size, byte(compression), byte(depth), byte(hold), byte(m.IntN(2)), 0, byte(m.IntN(40)), byte(mask)}
	m.Noise(32)
	if m.IntN(4) != 0 {
		m.Noise(3 * m.One(m.IntN(20), 1<<min(depth, 8), 32))
	}
	m.Clip.Extradata, m.Data = m.Data, nil
}

// makePicture makes a complete picture with random pixels.
//
// Parameters:
//   - m: the packet.
func makePicture(m *codectest.Maker) {
	tag := []string{"ILBM", "ILBM", "ILBM", "PBM ", "ACBM", "RGB8", "RGBN"}[m.IntN(7)]
	compression, depth, hold, mask := m.IntN(2), 1+m.IntN(8), 0, m.One(0, 0, 1, 2)
	bits := depth
	if m.IntN(3) == 0 {
		depth, bits = 5+m.IntN(4), 24
		if hold = 4; depth > 6 {
			hold = 6
		}
	} else if tag == "ILBM" && m.IntN(4) == 0 {
		depth, bits, mask = 24, 24, 0
		if m.IntN(2) == 0 {
			depth, bits = 32, 32
		}
	} else if tag == "ILBM" && mask != 1 && m.IntN(4) == 0 {
		compression = 2
	}
	if tag == "RGB8" || tag == "RGBN" {
		compression, depth, bits, hold, mask = 4, 24, 24, 0, 0
	}
	setHeader(m, tag, compression, bits, depth, hold, mask)
	if mask == 1 {
		depth++
	}
	rowSize := (m.Width + 15) / 16 * 2
	switch {
	case compression == 4:
		for range m.Height * (1 + m.IntN(12)) {
			m.Noise(2)
			if tag == "RGB8" {
				m.Noise(2)
			}
			mask := byte(m.One(0x7F, 7, 3))
			last := &m.Data[len(m.Data)-1]
			if tag == "RGBN" {
				mask = 7
			}
			if *last &= mask | 0x80; *last&mask == 0 {
				count := m.IntN(300)
				if count < 256 {
					m.Data = append(m.Data, byte(count))
				}
				if count == 0 || count >= 256 {
					m.Data = append(m.Data, 0)
					m.Big(count)
				}
			}
		}
	case compression == 2:
		for range depth {
			commands := 1 + m.IntN(100)
			m.Data = append(m.Data, "VDAT\x00\x00\x00\x00"...)
			m.Big(commands + 2)
			var words []byte
			start := len(m.Data)
			m.Noise(commands)
			for i := start; i < start+commands; i++ {
				command := int(int8(m.Data[i]))
				count := max(command, -command)
				if command == 0 || command == 1 {
					count = 1 + m.IntN(20)
					words = binary.BigEndian.AppendUint16(words, uint16(count))
				}
				if command > 0 {
					count = 1
				}
				for range 2 * count {
					words = append(words, byte(m.Uint32()))
				}
			}
			m.Data = append(m.Data, words...)
		}
	case tag == "PBM ":
		for range m.Height {
			if compression == 1 {
				m.PackBits(m.Width, 1)
			} else {
				m.Noise((m.Width + 1) &^ 1)
			}
		}
	default:
		for range m.Height * depth {
			if compression == 1 && tag != "ACBM" {
				m.PackBits(rowSize, 1)
			} else {
				m.Noise(rowSize)
			}
		}
	}
	if m.IntN(6) == 0 {
		m.Data = m.Data[:len(m.Data)-m.IntN(len(m.Data)/2+1)]
	}
}

// makeDeep makes a picture of the type DEEP, and the file for it.
//
// Parameters:
//   - m: the packet.
func makeDeep(m *codectest.Maker) {
	formats := []struct {
		avutil.PixelFormat
		components string
	}{
		{avutil.PixelFormatRGB24, "\x01\x02\x03"},
		{avutil.PixelFormatRGBA, "\x01\x02\x03\x11"},
		{avutil.PixelFormatBGRA, "\x03\x02\x01\x11"},
		{avutil.PixelFormatARGB, "\x11\x01\x02\x03"},
		{avutil.PixelFormatABGR, "\x11\x03\x02\x01"},
	}
	format := formats[1+m.IntN(4)]
	compression := m.One(0, 1, 5)
	if m.IntN(8) == 0 {
		format, compression = formats[0], 0
	}
	setHeader(m, "DEEP", compression, 24, 24, 0, 0)
	m.Clip.PixelFormat = format.PixelFormat
	pixel := len(format.components)
	if size := m.Width * m.Height * pixel; compression == 1 {
		m.PackBits(size, pixel)
	} else {
		m.Noise(size)
	}
	if m.IntN(6) == 0 {
		m.Data = m.Data[:len(m.Data)-m.IntN(len(m.Data)/2+1)]
	}

	picture := m.Data
	m.Data = []byte("DEEP")
	chunk := func(id string, data func()) {
		m.Data = append(m.Data, id...)
		at := len(m.Data)
		m.Big32(0)
		data()
		binary.BigEndian.PutUint32(m.Data[at:], uint32(len(m.Data)-at-4))
		if len(m.Data)&1 != 0 {
			m.Data = append(m.Data, 0)
		}
	}
	chunk("DGBL", func() { m.Big(m.Width, m.Height, compression, 0x0101) })
	chunk("DPEL", func() {
		m.Big32(pixel)
		for _, component := range format.components {
			m.Big(int(component), 8)
		}
	})
	chunk("TVDC", func() { m.Data = append(m.Data, m.Clip.Extradata[9:41]...) })
	chunk("DBOD", func() { m.Data = append(m.Data, picture...) })
	m.Clip.File = append(binary.BigEndian.AppendUint32([]byte("FORM"), uint32(len(m.Data))), m.Data...)
	m.Clip.Format, m.Data = "iff", picture
}

// makeChange makes a picture of an animation. The first one is complete, and the other ones have random changes.
//
// Parameters:
//   - m: the packet.
func makeChange(m *codectest.Maker) {
	m.Clip.HasIndex = true
	isFirst := m.Clip.Extradata == nil
	if isFirst {
		depth, bits, hold := 1+m.IntN(8), 24, 0
		if m.IntN(3) == 0 {
			depth, hold = m.One(6, 8), 4
			if depth == 8 {
				hold = 6
			}
		} else {
			bits = depth
		}
		setHeader(m, "ANIM", m.IntN(2), bits, depth, hold, 0)
	}
	depth := int(m.Clip.Extradata[3])
	rowSize := (m.Width + 15) / 16 * 2
	var data []byte
	if isFirst {
		for range m.Height * depth {
			if m.Clip.Extradata[2] == 1 {
				m.PackBits(rowSize, 1)
			} else {
				m.Noise(rowSize)
			}
		}
	} else {
		makeCommands(m, depth, rowSize)
	}
	data, m.Data = m.Data, []byte("ILBM")
	if m.IntN(3) == 0 {
		count := m.IntN(256)
		m.Data = append(m.Data, "CMAP"...)
		m.Big32(3 * count)
		m.Noise(3*count + count&1)
	}
	if isFirst {
		m.Data = append(m.Data, "BODY"...)
	} else {
		m.Data = append(m.Data, "ANHD"...)
		m.Big32(40)
		m.Data = append(m.Data, []byte{3, 5, 7, 7, 8, 8, 'J', 'd', 'e', 'l'}[m.IntN(10)])
		m.Noise(19)
		m.Big32(m.IntN(3))
		m.Noise(16)
		m.Data = append(m.Data, "DLTA"...)
	}
	m.Big32(len(data))
	m.Data = append(m.Data, data...)
}

// makeCommands makes changes. The tables at the start are correct for all types, and the numbers after them are small.
//
// Parameters:
//   - m: the packet.
//   - depth: the number of bit planes.
//   - rowSize: the number of bytes in one row of a bit plane.
func makeCommands(m *codectest.Maker, depth, rowSize int) {
	const tables = 128
	size := tables + 100 + m.IntN(depth*rowSize*m.Height*2)
	switch m.IntN(4) {
	case 0: // The positions for the type "l" are for words.
		for range tables / 4 {
			m.Big32((tables + m.IntN((size-tables)/2)) / 2)
		}
	case 1: // These are groups for the type "J".
		for len(m.Data) < size {
			kind := 1 + m.IntN(2)
			m.Big(kind, m.IntN(2), 1+m.IntN(4))
			if kind == 2 {
				m.Big(1 + m.IntN(4))
			}
			m.Big(m.IntN(3))
			m.Big(m.IntN(rowSize * m.Height))
			m.Noise(m.IntN(3) * depth * 2)
		}
	default:
		for range tables / 4 {
			m.Big32(tables + m.IntN((size-tables)/2))
		}
	}
	width := m.One(1, 2, 4)
	for len(m.Data) < size {
		v := m.IntN(12)
		if m.IntN(6) == 0 {
			v |= 1 << (8*width - 1)
		}
		switch width {
		case 1:
			m.Data = append(m.Data, byte(v))
		case 2:
			m.Big(v)
		case 4:
			m.Big32(v)
		}
	}
}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	codectest.CompareRandom(t, "iff", "iff_ilbm", 600, 1, makePicture)
	codectest.CompareRandom(t, "iff", "iff_ilbm", 300, 1, makeDeep)
	codectest.CompareRandom(t, "iff", "iff_ilbm", 600, 4, makeChange)
}

// FuzzComplete sends damaged pictures to the decoder.
func FuzzComplete(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"iff_ilbm": makePicture})
}

// FuzzDeep sends damaged pictures of the type DEEP to the decoder.
func FuzzDeep(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"iff_ilbm": makeDeep})
}

// FuzzAnimation sends damaged animations to the decoder.
func FuzzAnimation(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"iff_ilbm": makeChange})
}

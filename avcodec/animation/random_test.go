// Random packets for the tests of the decoders for animation programs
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

package animation_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// makers gives the function that makes a packet for each codec.
var makers = map[avcodec.ID]func(m *codectest.Maker){
	"anm":        makeANM,
	"cdgraphics": makeCDGraphics,
	"cdxl":       makeCDXL,
	"flic":       makeFLIC,
	"pdv":        makePlaydate,
}

// makeANM makes a record of Deluxe Paint with random commands.
//
// Parameters:
//   - m: the packet.
func makeANM(m *codectest.Maker) {
	if m.Clip.Extradata == nil {
		m.Noise(128 + 1024)
		m.Clip.Extradata, m.Data = m.Data, nil
	}
	m.Data = append(m.Data, 0x42, 0, 0, 0)
	for range 4 + m.IntN(m.Height*4) {
		count := m.IntN(128)
		switch kind := m.IntN(7); kind {
		case 0:
			m.Data = append(m.Data, 0)
			m.Noise(2)
		case 1, 2:
			m.Data = append(m.Data, byte(count))
			m.Noise(count)
		case 3:
			m.Data = append(m.Data, byte(0x80|count))
		default:
			m.Data = append(m.Data, 0x80)
			count = m.One(m.IntN(300), 1+m.IntN(20), m.IntN(0x4000))
			if kind == 4 {
				count = m.IntN(300)
			}
			m.Little(count | (kind-3)<<14)
			if kind-3 == 2 {
				m.Noise(count)
			} else if kind-3 == 3 {
				m.Noise(1)
			}
		}
	}
}

// makeCDGraphics makes one instruction of a karaoke disc.
//
// Parameters:
//   - m: the packet.
func makeCDGraphics(m *codectest.Maker) {
	m.Width, m.Height = 300, 216
	command := 9
	if m.IntN(9) == 0 {
		command = m.IntN(256)
	}
	m.Noise(24)
	m.Data[0], m.Data[1] = byte(command|m.IntN(4)<<6), byte(m.One(1, 2, 6, 6, 6, 20, 24, 28, 30, 31, 38, 38, m.IntN(64))|m.IntN(4)<<6)
	m.Data[6] = byte(m.IntN(19)) // The row of a tile, or the vertical movement.
	if m.IntN(5) == 0 {
		m.Data = m.Data[:6+m.IntN(19)]
	}
}

// makeCDXL makes a picture of an Amiga with random pixels.
//
// Parameters:
//   - m: the packet.
func makeCDXL(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width, 16), max(m.Height, 16) // The parser of the C version needs this.
	kind, mode, depth := m.IntN(2), m.IntN(2), 1+m.IntN(8)
	format := m.One(0, 0x80)
	unit := 3 - kind
	colors := 1 + m.IntN(1<<depth)
	columns := (m.Width + 15) &^ 15
	if mode == 1 {
		depth = m.One(6, 8)
		colors = 1 << (depth - 1) / unit
		if kind == 0 && m.IntN(4) != 0 || depth == 6 && unit == 3 {
			kind, unit = 1, 2
			colors = 1 << (depth - 1) / unit
		}
	} else if m.IntN(5) == 0 {
		format, depth, colors, columns = 0x20, 24, 0, m.Width
	}
	m.Data = append(m.Data, byte(kind), byte(mode|format))
	m.Noise(12)
	m.Big(m.Width, m.Height)
	m.Data = append(m.Data, 0, byte(depth))
	m.Big(colors * unit)
	m.Noise(10 + colors*unit + (columns*m.Height*depth+7)/8)
}

// makePlaydate makes a picture with random pixels.
//
// Parameters:
//   - m: the packet.
func makePlaydate(m *codectest.Maker) {
	m.Clip.HasIndex = true
	m.Noise((m.Width + 7) / 8 * m.Height)
	var b bytes.Buffer
	w, _ := zlib.NewWriterLevel(&b, m.IntN(10))
	w.Write(m.Data)
	w.Close()
	m.Data = b.Bytes()
}

// makeFLIC makes a frame with random chunks. The first packet selects the number of bits in a pixel.
//
// Parameters:
//   - m: the packet.
func makeFLIC(m *codectest.Maker) {
	if len(m.Clip.Packets) == 0 && m.IntN(8) != 0 {
		m.Clip.Extradata = make([]byte, 128)
		binary.LittleEndian.PutUint16(m.Clip.Extradata[4:], uint16(m.One(0xAF11, 0xAF12)))
		m.Clip.Extradata[12] = byte(m.One(0, 1, 8, 15, 16, 24))
	}
	depth := 8
	if m.Clip.Extradata != nil {
		depth = int(m.Clip.Extradata[12])
	}
	pixel := map[int]int{15: 2, 16: 2, 24: 3}[depth]
	kinds := []int{4, 7, 11, 12, 13, 15, 16, 18, 7, 12, 15}
	row := (m.Width + 3) &^ 3
	if pixel == 0 {
		pixel = 1
	} else {
		kinds = append(kinds, 25, 26, 27, 25, 26, 27)
		row = (m.Width + 1) &^ 1 * pixel
	}
	if depth == 1 {
		kinds = []int{12, 15}
	}
	var chunks []byte
	count := 1 + m.IntN(3)
	for range count {
		m.Data = nil
		kind := kinds[m.IntN(len(kinds))]
		switch kind {
		case 4, 11:
			m.Little(2)
			for range 2 {
				colors := 1 + m.IntN(20)
				m.Data = append(m.Data, byte(m.IntN(250)), byte(colors))
				m.Noise(3 * colors)
			}
		case 7, 27:
			m.Little(m.Height)
			unit := max(pixel, 2)
			for range m.Height {
				if m.IntN(6) == 0 {
					m.Little(-m.IntN(2))
				}
				// This command changes the last byte of a row in memory. The padding after a row is different for each processor.
				if pixel == 1 && m.Width%16 != 0 && m.IntN(6) == 0 {
					m.Little(0x8000 | m.IntN(256))
				}
				// The parts stay in the row, because the C version permits more pixels on some processors.
				m.Little(2)
				for range 2 {
					m.Data = append(m.Data, byte(m.IntN(min(m.Width/4, 8)+1)))
					addRun(m, unit, m.Width*pixel/unit/4)
				}
			}
		case 12:
			columns := m.Width
			if depth == 1 {
				columns = (m.Width + 7) / 8
			}
			first := m.IntN(m.Height)
			m.Little(first, m.Height-first)
			for range m.Height - first {
				m.Data = append(m.Data, 2)
				for range 2 {
					m.Data = append(m.Data, byte(m.IntN(min(columns/4, 8)+1)))
					addRun(m, 1, columns/4)
				}
			}
		case 15, 25:
			unit, columns := 1, m.Width*pixel
			if depth == 1 {
				columns = (m.Width + 7) / 8
			}
			if kind == 25 {
				unit, columns = pixel, m.Width
			}
			for range m.Height {
				m.Data = append(m.Data, 0)
				for left := columns; left > 0; {
					n := 1 + m.IntN(min(left, 120))
					if left -= n; m.IntN(2) == 0 {
						m.Data = append(m.Data, byte(n))
						m.Noise(unit)
					} else {
						m.Data = append(m.Data, byte(-n))
						m.Noise(n * unit)
					}
				}
			}
		case 16, 26:
			m.Noise(row*m.Height + m.IntN(9)/8)
		case 18:
			m.Noise(20)
		}
		chunk := binary.LittleEndian.AppendUint32(nil, uint32(len(m.Data)+6))
		chunks = append(append(chunks, chunk...), byte(kind), 0)
		chunks = append(chunks, m.Data...)
	}
	m.Data = nil
	m.Little32(len(chunks) + 16)
	m.Little(0xF1FA, count, 0, 0, 0, 0)
	m.Data = append(m.Data, chunks...)
}

// addRun adds a run of equal pixels or of different pixels.
//
// Parameters:
//   - m: the packet.
//   - unit: the number of bytes in a pixel.
//   - most: the largest number of pixels.
func addRun(m *codectest.Maker, unit, most int) {
	count := m.IntN(min(most, 100) + 1)
	if count > 0 && m.IntN(2) == 0 {
		m.Data = append(m.Data, byte(-count))
		m.Noise(unit)
	} else {
		m.Data = append(m.Data, byte(count))
		m.Noise(count * unit)
	}
}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	for id, fill := range makers {
		packets := 3
		if id == "cdxl" {
			packets = 1 // Each packet has a different format.
		}
		codectest.CompareRandom(t, string(id), id, 300, packets, fill)
	}
}

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzRandom(f, makers) }

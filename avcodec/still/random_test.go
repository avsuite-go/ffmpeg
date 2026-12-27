// Random pictures for the tests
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

package still_test

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// makers gives the function that makes a picture for each codec.
var makers = map[avcodec.ID]func(m *codectest.Maker){
	"brender_pix": func(m *codectest.Maker) {
		kinds := []int{3, 4, 5, 6, 7, 8, 18}
		kind := m.IntN(len(kinds))
		size := []int{1, 2, 2, 3, 4, 4, 2}[kind] * m.Width * m.Height
		m.Big32(0x12, 8, 2, 2, m.One(3, 0x3D), 11)
		m.Big(kinds[kind]<<8, 0)
		m.Data = m.Data[:len(m.Data)-1]
		m.Big(m.Width, m.Height)
		m.Noise(4)
		if kind == 0 && m.IntN(2) == 0 {
			m.Big32(3, 11)
			m.Noise(11)
			m.Big32(0x21, 1032, 0, 0)
			m.Noise(1024)
			m.Big32(0, 0)
		}
		m.Big32(0x21, size, 0, 0)
		m.Noise(size)
	},
	"dds": func(m *codectest.Maker) {
		codes := []string{"DXT1", "DXT2", "DXT3", "DXT4", "DXT5", "RXGB", "ATI1", "BC4S", "ATI2", "BC5U", "BC5S", "UYVY", "YUY2", "P8  "}
		m.Data = append(m.Data, "DDS "...)
		m.Little32(124, 0x1007, m.Height, m.Width, 0, 0, 0)
		m.Data = append(m.Data, make([]byte, 44)...)
		bits := m.One(8, 16, 24, 32)
		if m.IntN(3) > 0 {
			m.Little32(32, 4)
			m.Data = append(m.Data, codes[m.IntN(len(codes))]...)
			m.Little32(0, 0, 0, 0, 0)
		} else {
			m.Little32(32, 0x40, 0, bits, 0xFF0000, 0xFF00, 0xFF, 0)
		}
		m.Little32(0x1000, 0, 0, 0, 0)
		m.Noise((m.Width + 3) * (m.Height + 3) * 4)
	},
	"fits": func(m *codectest.Maker) {
		bits, axes := m.One(8, 16, 32, 64, -32, -64), 2
		lines := []string{fmt.Sprintf("BSCALE  = %.3f", 0.5+m.Float64()), fmt.Sprintf("BZERO   = %d", m.One(0, 100, 32768))}
		if m.IntN(3) == 0 {
			lines = append(lines, "BLANK   = 7")
		}
		if m.IntN(3) == 0 {
			lines = append(lines, "DATAMIN = -100.5", "DATAMAX = 20000")
		}
		start := []string{fmt.Sprintf("BITPIX  = %d", bits), "", fmt.Sprintf("NAXIS1  = %d", m.Width), fmt.Sprintf("NAXIS2  = %d", m.Height)}
		values := m.Width * m.Height
		if bits > 0 && bits < 32 && m.IntN(2) == 0 {
			axes = 3
			start, lines = append(start, "NAXIS3  = 3"), append(lines, "CTYPE3  = 'RGB     '")
			values *= 3
		}
		start[1] = fmt.Sprintf("NAXIS   = %d", axes)
		for _, line := range append(append(start, lines...), "END") {
			m.Data = fmt.Appendf(m.Data, "%-80s", line)
		}
		// The first line of the file is not in the packet.
		m.Data = fmt.Appendf(m.Data, "%*s", 2880-80-len(m.Data), "")
		for range values {
			switch v := m.IntN(1000); bits {
			case -32:
				m.Big32(int(math.Float32bits(float32(v) * 1.7)))
			case -64:
				m.Data = binary.BigEndian.AppendUint64(m.Data, math.Float64bits(float64(v)*-1.3))
			case 8:
				m.Noise(1)
			default:
				m.Data = binary.BigEndian.AppendUint64(m.Data, uint64(v-300))
				copy(m.Data[len(m.Data)-8:], m.Data[len(m.Data)-bits/8:])
				m.Data = m.Data[:len(m.Data)-8+bits/8]
			}
		}
	},
	"hdr": func(m *codectest.Maker) {
		m.Data = fmt.Appendf(m.Data, "#?RADIANCE\nPIXASPECT=%.2f\n\n-Y %d +X %d\n", 0.5+m.Float32(), m.Height, m.Width)
		for range m.Height {
			for x := 0; x < m.Width; x++ {
				m.Noise(4)
				if x > 0 && m.IntN(4) == 0 {
					copy(m.Data[len(m.Data)-4:], []byte{1, 1, 1, byte(m.IntN(6))})
				}
			}
		}
	},
	"msp2": func(m *codectest.Maker) {
		var rows []byte
		for range m.Height {
			start := len(rows)
			for x := 0; x < (m.Width+7)/8; {
				count := 1 + m.IntN(5)
				if x += count; m.IntN(2) == 0 {
					rows = append(rows, 0, byte(count), byte(m.Uint32()))
					continue
				}
				rows = append(rows, byte(count))
				for range count {
					rows = append(rows, byte(m.Uint32()))
				}
			}
			if m.IntN(5) == 0 {
				rows = rows[:start]
			}
			m.Little(len(rows) - start)
		}
		m.Data = append(m.Data, rows...)
	},
	"pgx": func(m *codectest.Maker) {
		depth := 1 + m.IntN(16)
		m.Data = fmt.Appendf(m.Data, "PG ML %c %d %d %d\n", "+- "[m.IntN(3)], depth, m.Width, m.Height)
		for range m.Width * m.Height {
			if v := m.IntN(1 << depth); depth > 8 {
				m.Big(v)
			} else {
				m.Data = append(m.Data, byte(v))
			}
		}
	},
	"photocd": func(m *codectest.Maker) {
		m.Width, m.Height = 3072, 2048
		m.Noise(0xC2000)
		copy(m.Data[0x800:], "PCD_IPI")
		var tables [3][16]int // The symbols of each table. All codes have 4 bits.
		for step := range 2 {
			for i := range tables {
				m.Data = append(m.Data, 15)
				for j := range tables[i] {
					m.Data = append(m.Data, 3, byte(j<<4), byte(m.IntN(16)), byte(m.IntN(16)))
				}
			}
			m.Data = append(m.Data, make([]byte, (len(m.Data)+2047)&^1023-len(m.Data))...)
			var w bitio.Writer
			for range 12 {
				plane, row := m.IntN(3), m.IntN(1024<<step)
				w.Bits(24, 0xFFFFFE)
				w.Bits(2, []uint32{0, 2, 3}[plane])
				w.Bits(14, uint32(row)<<1)
				width := 1536 << step
				if plane > 0 {
					width /= 2
				}
				for range width {
					w.Bits(4, uint32(m.IntN(16)))
				}
				w.Bits(8*(1+m.IntN(3)), 0)
			}
			w.Bits(24, 0xFFFFFE)
			w.Bits(16, 0x3FFE)
			w.Align()
			// The next image starts 12 sectors after the end of the last one. The last number has no effect.
			end := (len(m.Data) + len(w.Bytes()) - 2 + 0x6000 + 2047) &^ 2047
			m.Data = append(m.Data, w.Bytes()...)
			m.Data = append(m.Data, make([]byte, end-len(m.Data))...)
		}
	},
	"pictor": func(m *codectest.Maker) {
		bits, planes := m.One(1, 1, 2, 4, 8, 3), m.One(1, 1, 1, 2, 4)
		if bits*planes > 8 {
			planes = 1
		}
		m.Little(0x1234, m.Width, m.Height, 0, 0)
		m.Data = append(m.Data, byte(bits|(planes-1)<<4), 0xFF, 0)
		kind := m.IntN(6)
		m.Little(kind)
		size := []int{0, 2, 16, 16, 768, 768}[kind]
		m.Little(size)
		for range size {
			m.Data = append(m.Data, byte(m.IntN(64)))
		}
		if m.Data[len(m.Data)-size-2:][0] == 2 {
			m.Data[len(m.Data)-size] &= 7
		}
		if bits == 8 && m.IntN(3) == 0 {
			m.Little(0)
			m.Noise(m.Width * m.Height)
			return
		}
		m.Little(1)
		pixels := (m.Width*m.Height*planes*bits + 7) / 8
		for pixels > 0 {
			start := len(m.Data)
			m.Little(0, 0)
			marker := byte(m.Uint32())
			m.Data = append(m.Data, marker)
			for range 1 + m.IntN(40) {
				run := m.One(1, 1, 5, 100, 300)
				pixels -= run
				value := byte(m.Uint32())
				switch {
				case run > 255:
					m.Data = append(m.Data, marker, 0)
					m.Little(run)
				case run > 1 || value == marker:
					m.Data = append(m.Data, marker, byte(run))
				}
				m.Data = append(m.Data, value)
			}
			binary.LittleEndian.PutUint16(m.Data[start:], uint16(len(m.Data)-start))
		}
	},
	"psd": func(m *codectest.Maker) {
		mode, depth := m.One(0, 1, 2, 3, 4, 8), m.One(8, 16)
		if mode == 0 {
			depth = 1
		}
		if mode == 2 {
			depth = 8
		}
		channels := map[int]int{3: 3, 4: 4}[mode] + 1 + m.IntN(2)
		compression := m.IntN(2)
		m.Data = append(m.Data, "8BPS\x00\x01\x00\x00\x00\x00\x00\x00"...)
		m.Big(channels)
		m.Big32(m.Height, m.Width)
		m.Big(depth, mode)
		m.Big32(768)
		m.Noise(768)
		m.Big32(0, 6, 0)
		m.Big(m.One(-1, 0), compression)
		size := (m.Width*depth + 7) / 8
		if compression == 0 {
			m.Noise(size * m.Height * channels)
			return
		}
		m.Data = append(m.Data, make([]byte, 2*channels*m.Height)...)
		for range channels * m.Height {
			m.PackBits(size, 1)
		}
	},
	"qdraw": func(m *codectest.Maker) {
		m.Big(0, 0, 0, m.Height, m.Width, 0x0011, 0x02FF)
		m.Data = append(m.Data, make([]byte, 26)...)
		m.Big(1, 0, 0, 0, 0, 0, 0xA1, 0, 4, 1, 2)
		components, depth, size, unit := 1, m.One(2, 4, 8), 0, 1
		if m.IntN(2) == 0 {
			m.Big(m.One(0x98, 0x99), m.One(0, 0x8000))
			region := m.Data[len(m.Data)-3] == 0x99
			m.Data = append(m.Data, make([]byte, 28)...)
			m.Big(components, depth)
			m.Data = append(m.Data, make([]byte, 18)...)
			m.Big(255)
			for i := range 256 {
				m.Big(i)
				m.Noise(6)
			}
			m.Data = append(m.Data, make([]byte, 18)...)
			if region {
				m.Data = append(m.Data, make([]byte, 10)...)
			}
			size = (m.Width*depth + 7) / 8
		} else {
			components, depth = m.One(3, 4, 2), 8
			m.Big(m.One(0x9A), 0, 0, 1000, 0, 0, m.Height, m.Width, 0, m.One(3, 4))
			m.Data = append(m.Data, make([]byte, 16)...)
			m.Big(components, depth)
			m.Data = append(m.Data, make([]byte, 30)...)
			if size = m.Width * components; components == 2 {
				unit = 2
			}
		}
		for range m.Height {
			start := len(m.Data)
			isShort := depth == 2 && m.Width/4 <= 200
			if m.Big(0); isShort {
				m.Data = m.Data[:start+1]
			}
			first := len(m.Data)
			m.PackBits(size, unit)
			if isShort {
				m.Data[start] = byte(len(m.Data) - first)
			} else {
				binary.BigEndian.PutUint16(m.Data[start:], uint16(len(m.Data)-first))
			}
		}
		m.Big(0xFF, 0xFF, 0xFF)
	},
	"txd": func(m *codectest.Maker) {
		m.Little32(m.One(8, 9))
		m.Data = append(m.Data, make([]byte, 72)...)
		depth := m.One(8, 16, 32)
		switch depth {
		case 8:
			m.Little32(0)
		case 16:
			m.Data = append(m.Data, []string{"DXT1", "DXT3", "\x00\x00\x00\x00"}[m.IntN(3)]...)
		case 32:
			m.Little32(m.One(0x15, 0x16))
		}
		m.Little(m.Width, m.Height)
		m.Data = append(m.Data, byte(depth), 0, 0, 1)
		m.Noise((m.Width+3)*(m.Height+3)*4 + 1100)
	},
	"vbn": func(m *codectest.Maker) {
		m.Width, m.Height = m.Width&^3+4, m.Height&^3+4
		kind, colors := m.One(0, 2, 3), m.One(3, 5)
		size := m.Width * m.Height * 4
		m.Little32(0x900DF11E, 3, 4, m.Width, m.Height, map[int]int{3: 3, 5: 4}[colors], kind, colors, 0, size)
		m.Data = append(m.Data, make([]byte, 192-len(m.Data))...)
		m.Noise(size)
	},
	"xface": func(m *codectest.Maker) {
		m.Width, m.Height = 48, 48
		for range 100 + m.IntN(600) {
			m.Data = append(m.Data, byte(m.One(' ', '!'+m.IntN(94), '!'+m.IntN(94), '!'+m.IntN(94))))
		}
	},
}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	for id, fill := range makers {
		count := 200
		if id == "photocd" {
			count = 2 // The files are large.
		}
		codectest.CompareRandom(t, string(id), id, count, 1, fill)
	}
}

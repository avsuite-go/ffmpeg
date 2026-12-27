// Tests of the decoders for capture cards and graphics workstations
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

package capturecard_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// makers gives the function that makes a packet for each codec.
var makers = map[avcodec.ID]func(m *codectest.Maker){
	"cljr": func(m *codectest.Maker) { m.Noise((m.Width + 3) &^ 3 * m.Height) },
	"cyuv": fillCreative,
	"aura": fillCreative,
	"aura2": func(m *codectest.Maker) {
		m.Width = m.Width&^3 + 4
		m.Noise(48 + m.Width*m.Height)
	},
	"vixl": func(m *codectest.Maker) {
		m.Width = m.Width&^3 + 4
		m.Noise(m.Width * m.Height)
	},
	"vcr1": func(m *codectest.Maker) {
		m.Width, m.Height = m.Width&^7+8, m.Height&^3+4
		m.Noise(32 + m.Height + m.Width*m.Height*5/8)
	},
	"sgirle": func(m *codectest.Maker) {
		for size := m.Width * m.Height; size > 0; {
			count := 1 + m.IntN(min(size, 63))
			if size -= count; m.IntN(2) == 0 {
				m.Data = append(m.Data, byte(count), byte(m.Uint32()))
			} else {
				m.Data = append(m.Data, 0xC0+byte(count))
				m.Noise(count)
			}
		}
	},
	"mvc1": func(m *codectest.Maker) {
		m.Width, m.Height = m.Width&^3+4, m.Height&^3+4
		for range m.Width * m.Height / 16 {
			m.Noise(2)
			long := m.IntN(2)
			m.Big(m.IntN(0x8000)|long<<15, m.IntN(0x10000))
			m.Noise(12 * long)
		}
	},
	"mvc2": func(m *codectest.Maker) {
		m.Width, m.Height = m.Width&^3+4, m.Height&^3+4
		if m.IntN(2) == 0 {
			m.Clip.Extradata = []byte("BottomUp\x00")
		}
		colors := m.IntN(200)
		m.Big(m.Width, m.Height, colors)
		m.Noise(3 * colors)
		for range m.Width * m.Height / 16 {
			color := m.IntN(128)
			switch m.IntN(5) {
			case 0:
				m.Data = append(m.Data, 0xC0|byte(color))
			case 1:
				m.Data = append(m.Data, 0x80|byte(color)&0x3F)
				m.Noise(2)
			case 2:
				m.Data = append(m.Data, byte(color), 0x80|byte(color))
			case 3:
				m.Data = append(m.Data, byte(color), 0x80|byte(color+1))
				m.Noise(2)
			case 4:
				m.Data = append(m.Data, byte(color), byte(m.IntN(128)))
				m.Noise(8)
			}
		}
	},
}

// fillCreative makes a packet with one of the two formats of Creative and Auravision.
//
// Parameters:
//   - m: the packet.
func fillCreative(m *codectest.Maker) {
	if m.Width = m.Width&^3 + 4; m.IntN(4) == 0 {
		m.Noise(2 * m.Width * m.Height)
	} else {
		m.Noise(48 + m.Width*m.Height*3/4)
	}
}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	for id, fill := range makers {
		name := string(id)
		if id == "vixl" {
			name = "xl"
		}
		codectest.CompareRandom(t, name, id, 200, 1, fill)
	}
}

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzRandom(f, makers) }

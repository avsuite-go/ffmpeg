// Random packets for the tests of the SpeedHQ decoder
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

package speedhq_test

import (
	"encoding/binary"
	"math/bits"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	codectest.CompareRandom(t, "speedhq", avcodec.SpeedHQ, 80, 3, makePacket)
}

// FuzzDecoders sends damaged packets to the decoder.
func FuzzDecoders(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){avcodec.SpeedHQ: makePacket})
}

// sliceWriter writes the blocks of a slice.
type sliceWriter struct {
	*codectest.Maker
	bitio.LittleWriter
	means [4]int
}

// code writes a code that has its first bit in the high bit.
//
// Parameters:
//   - c: the code.
func (w *sliceWriter) code(c mpegtables.Code) {
	w.Bits(int(c.Length), uint32(bits.Reverse16(uint16(c.Bits))>>(16-c.Length)))
}

// block writes random coefficients.
//
// Parameters:
//   - plane: the plane.
func (w *sliceWriter) block(plane int) {
	next := w.IntN(2048)
	if w.IntN(3) == 0 {
		next = w.means[plane]
	}
	change := w.means[plane] - next
	w.means[plane] = next
	sizes := mpegtables.LumaSizeCodes[:]
	if plane == 1 || plane == 2 {
		sizes = mpegtables.ChromaSizeCodes[:]
	}
	size := bits.Len(uint(max(change, -change)))
	if w.code(sizes[size]); change < 0 {
		change += 1<<size - 1
	}
	w.Bits(size, uint32(change))
	for i := w.IntN(8); i < 32; {
		run, level := 0, 0
		switch w.IntN(4) {
		case 0:
			run, level = w.IntN(12), w.IntN(40)-20
			w.code(mpegtables.IntraCoefficientCodes[mpegtables.CoefficientCount])
			w.Bits(6, uint32(run))
			w.Bits(12, uint32(level+2048))
		case 1:
			extra := mpegtables.SpeedHQExtras[w.IntN(len(mpegtables.SpeedHQExtras))]
			run = extra.Run
			w.Bits(int(extra.Code.Length), uint32(extra.Code.Bits))
			w.Bits(1, uint32(w.IntN(2)))
		default:
			n := min(w.IntN(mpegtables.CoefficientCount), w.IntN(mpegtables.CoefficientCount))
			run = int(mpegtables.CoefficientRuns[n])
			w.code(mpegtables.IntraCoefficientCodes[n])
			w.Bits(1, uint32(w.IntN(2)))
		}
		i += run + 1
	}
	w.code(mpegtables.IntraCoefficientCodes[mpegtables.CoefficientCount+1])
}

// alpha writes random changes of 16x8 alpha values.
func (w *sliceWriter) alpha() {
	for i := 0; ; i++ {
		switch w.IntN(3) {
		case 0:
			w.Bits(1, 0)
		case 1:
			run := w.IntN(4)
			w.Bits(4, uint32(run<<2|1))
			i += run + 1
		case 2:
			run := w.IntN(60)
			if i+run < 128 {
				w.Bits(10, uint32(run<<3|7))
				i += run
			} else {
				w.Bits(1, 0)
			}
		}
		switch w.IntN(3) {
		case 0:
			w.Bits(2, uint32(w.IntN(2)<<1|1))
		case 1:
			w.Bits(5, uint32(w.IntN(8)<<2|2))
		case 2:
			w.Bits(10, uint32(w.IntN(256)<<2))
		}
		if i > 120 || w.IntN(30) == 0 {
			w.Bits(3, 3)
			return
		}
	}
}

// makePacket makes a random picture.
//
// Parameters:
//   - m: the source of the random numbers.
func makePacket(m *codectest.Maker) {
	layouts := []struct {
		tag       string
		perColor  int // The number of blocks for one color in a macroblock.
		hasBlocks bool
		hasRuns   bool
	}{
		{"SHQ0", 1, false, false}, {"SHQ1", 1, false, true}, {"SHQ2", 2, false, false}, {"SHQ3", 2, false, true},
		{"SHQ4", 4, false, false}, {"SHQ5", 4, false, true}, {"SHQ7", 2, true, false}, {"SHQ9", 4, true, false},
	}
	if len(m.Clip.Packets) == 0 {
		m.Clip.Tag = binary.LittleEndian.Uint32([]byte(layouts[m.IntN(len(layouts))].tag))
		m.Width, m.Height = 8*(1+m.IntN(10)), 8*(1+m.IntN(20))
	}
	layout := layouts[0]
	for _, l := range layouts {
		if binary.LittleEndian.Uint32([]byte(l.tag)) == m.Clip.Tag {
			layout = l
		}
	}
	fields := 1 + m.IntN(2)
	border := m.Width % 16
	if layout.perColor == 4 {
		border = 0
	}
	m.Data = append(m.Data, byte(98+m.IntN(2)), 4, 0, 0)
	for field := range fields {
		if field == 1 {
			size := len(m.Data)
			m.Data[1], m.Data[2] = byte(size), byte(size>>8)
			m.Data[3] = byte(size >> 16)
		}
		for number := range 4 {
			w := &sliceWriter{Maker: m, LittleWriter: bitio.NewLittleWriter(make([]byte, 0, 1<<20))}
			macroblock := func() {
				for range 4 {
					w.block(0)
				}
				for i := range 2 * layout.perColor {
					w.block(1 + i%2)
				}
				if layout.hasRuns {
					w.alpha()
					w.alpha()
				}
				for i := 0; i < 4 && layout.hasBlocks; i++ {
					w.block(3)
				}
			}
			for y := number * 16 * fields; y < m.Height; y += 64 * fields {
				w.means = [4]int{1024, 1024, 1024, 1024}
				for x := 0; x < m.Width-border; x += 16 {
					macroblock()
				}
			}
			for y := 0; y < m.Height && border > 0 && number == 3; y += 16 * fields {
				w.means = [4]int{1024, 1024, 1024, 1024}
				macroblock()
			}
			data := append(w.LittleWriter.Bytes(), make([]byte, 16)...)
			size := len(data) + 3
			m.Data = append(append(m.Data, byte(size), byte(size>>8), byte(size>>16)), data...)
		}
	}
}

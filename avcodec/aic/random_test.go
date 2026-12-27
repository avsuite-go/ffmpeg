// Random packets for the tests of the Apple Intermediate Codec decoder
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

package aic_test

import (
	"encoding/binary"
	"math/bits"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) { codectest.CompareRandom(t, "aic", "aic", 60, 3, makePacket) }

// FuzzDecoders sends damaged packets to the decoder.
func FuzzDecoders(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"aic": makePacket})
}

// numberWriter writes numbers with one type of code.
type numberWriter struct {
	*bitio.Writer
	isGolomb bool
	bits     int
}

// write writes a number.
//
// Parameters:
//   - v: the number. It is less than 32.
func (w numberWriter) write(v int) {
	first := v >> w.bits
	if w.isGolomb {
		w.Bits(2*bits.Len(uint(first+1))-1, uint32(first+1))
	} else if first == 31 {
		w.Bits(31, 0)
	} else {
		w.Bits(first+1, 1)
	}
	w.Bits(w.bits, uint32(v&(1<<w.bits-1)))
}

// newNumberWriter writes the type of a code.
//
// Parameters:
//   - m: the source of the random numbers.
//   - w: gets the data.
func newNumberWriter(m *codectest.Maker, w *bitio.Writer) numberWriter {
	n := numberWriter{w, m.IntN(2) == 1, m.IntN(8)}
	v := uint32(n.bits)
	if n.isGolomb {
		v |= 8
	}
	w.Bits(4, v)
	return n
}

// makePacket makes a random picture.
//
// Parameters:
//   - m: the source of the random numbers.
func makePacket(m *codectest.Maker) {
	if len(m.Clip.Packets) == 0 {
		m.Width = 1 + m.IntN(m.One(60, 700))
	}
	columns, rows := (m.Width+15)/16, (m.Height+15)/16
	sliceWidth, slices := 16, (columns+15)/16
	for i := 1; i < columns; i++ {
		if columns%i == 0 && columns/i <= 32 {
			sliceWidth, slices = columns/i, i
			break
		}
	}
	header := make([]byte, (24+slices*rows*2+3)&^3)
	header[0], header[1], header[15], header[16] = 1, 22, byte(1+m.IntN(3)), byte(m.One(1, 3))<<4
	binary.BigEndian.PutUint16(header[6:], uint16(m.Width))
	binary.BigEndian.PutUint16(header[8:], uint16(m.Height))
	m.Data = header
	for i := range slices * rows {
		width := min(sliceWidth, columns-i%slices*sliceWidth)
		w := bitio.NewWriter(make([]byte, 0, 1<<20))
		for _, size := range [4]int{64, 32, 192, 96} {
			if m.IntN(4) == 0 {
				w.Bits(1, 0)
				levels := newNumberWriter(m, &w)
				for range size * width {
					levels.write(m.IntN(8))
				}
				continue
			}
			w.Bits(1, 1)
			levels, runs := newNumberWriter(m, &w), newNumberWriter(m, &w)
			for range width {
				for at := 0; at < size; at++ {
					run := m.IntN(32)
					runs.write(run)
					if at += run; at < size {
						levels.write(m.IntN(12))
					}
				}
			}
		}
		data := w.Bytes()
		data = append(data, make([]byte, 4-len(data)%4)...)
		binary.LittleEndian.PutUint16(m.Data[24+2*i:], uint16(len(data)/4))
		m.Data = append(m.Data, data...)
	}
	binary.BigEndian.PutUint32(m.Data[2:], uint32(len(m.Data)))
}

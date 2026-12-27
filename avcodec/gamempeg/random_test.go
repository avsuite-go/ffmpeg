// Random packets for the tests of the decoders for game videos with a part of MPEG-1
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

package gamempeg_test

import (
	"encoding/binary"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// makers gives the function that makes a packet for each codec.
var makers = map[avcodec.ID]func(m *codectest.Maker){"mad": makeMAD, "mdec": makeMDEC, "tgq": makeTGQ, "tqi": makeTQI}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	for id, name := range map[avcodec.ID]string{"mad": "eamad", "mdec": "mdec", "tgq": "eatgq", "tqi": "eatqi"} {
		codectest.CompareRandom(t, name, id, 60, 4, makers[id])
	}
}

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzRandom(f, makers) }

// blockWriter writes random blocks with the codes of MPEG-1.
type blockWriter struct {
	*codectest.Maker
	bitio.Writer
	writeEscape func(run, level int) // Writes a coefficient without a code.
	mostLevel   int                  // The largest value of a coefficient without a code.
}

// newBlockWriter starts the data.
//
// Parameters:
//   - m: the source of the random numbers.
//   - mostLevel: refer to [blockWriter].
func newBlockWriter(m *codectest.Maker, mostLevel int) *blockWriter {
	return &blockWriter{Maker: m, Writer: bitio.NewWriter(make([]byte, 0, 1<<16)), mostLevel: mostLevel}
}

// macroblocks returns the number of macroblocks in a picture.
//
// Parameters:
//   - m: the packet.
func macroblocks(m *codectest.Maker) int { return (m.Width + 15) / 16 * ((m.Height + 15) / 16) }

// addMean writes the difference of a mean value.
//
// Parameters:
//   - number: the number of the block in the macroblock.
//   - mostBits: the largest number of bits.
func (w *blockWriter) addMean(number, mostBits int) {
	size, codes := w.IntN(mostBits+1), &mpegtables.LumaSizeCodes
	if number > 3 {
		codes = &mpegtables.ChromaSizeCodes
	}
	codes[size].Write(&w.Writer)
	w.Bits(size, w.Uint32()&(1<<size-1))
}

// addCoefficients writes the coefficients of a block after the first one.
func (w *blockWriter) addCoefficients() {
	const mostRun = 32
	for position := 0; w.IntN(8) != 0; {
		code := w.IntN(mpegtables.CoefficientCount)
		run := int(mpegtables.CoefficientRuns[code]) + 1
		isEscape := w.IntN(4) == 0
		if isEscape {
			run = 1 + w.IntN(mostRun)
		}
		if position += run; position > 63 {
			break
		}
		if isEscape {
			mpegtables.CoefficientCodes[mpegtables.CoefficientCount].Write(&w.Writer)
			w.writeEscape(run, w.IntN(2*w.mostLevel+1)-w.mostLevel)
			continue
		}
		mpegtables.CoefficientCodes[code].Write(&w.Writer)
		w.Bits(1, uint32(w.IntN(2)))
	}
	mpegtables.CoefficientCodes[mpegtables.CoefficientCount+1].Write(&w.Writer)
}

// makeMAD makes a packet of the Madcow format.
func makeMAD(m *codectest.Maker) {
	if len(m.Clip.Packets) == 0 {
		m.Width, m.Height = max(m.Width, 16), max(m.Height, 16)&^1
	}
	kind := m.IntN(3)
	m.Data = append(m.Data, "MAD"+string("kme"[kind])...)
	m.Noise(10)
	m.Little(40, m.Width, m.Height)
	m.Data = append(m.Data, 0, byte(m.IntN(256)), 0, 0)
	w := newBlockWriter(m, 511)
	w.writeEscape = func(run, level int) { w.Bits(10, uint32(level)&0x3FF); w.Bits(6, uint32(run-1)) }
	// writeVector writes a number from -16 to 16.
	writeVector := func(v int) {
		switch {
		case v == 0:
			w.Bits(1, 0)
		case v > 0:
			w.Bits(6, 2<<4|uint32(v-1))
		default:
			w.Bits(6, 3<<4|uint32(v+16))
		}
	}
	columns := (m.Width + 15) / 16
	for number := range macroblocks(m) {
		copied := uint32(0)
		// addVector writes a vector to a source in the picture.
		addVector := func() {
			x, y := number%columns*16, number/columns*16
			writeVector(min(max(m.IntN(33)-16, -x), columns*16-16-x))
			writeVector(min(max(m.IntN(33)-16, -y), m.Height-16-y))
		}
		if kind > 0 {
			switch m.IntN(3) {
			case 0:
				w.Bits(1, 1)
				copied = 63
				addVector()
			case 1:
				copied = uint32(m.IntN(64))
				w.Bits(8, 1<<6|copied)
				addVector()
			default:
				w.Bits(2, 0)
			}
		}
		for i := range 6 {
			if copied>>i&1 != 0 {
				writeVector(m.IntN(33) - 16)
				continue
			}
			w.Bits(8, uint32(m.IntN(256)))
			w.addCoefficients()
		}
	}
	w.Bits(32, 0)
	m.Data = append(m.Data, losslessvideo.SwapPairs(nil, w.Bytes())...)
}

// makeTQI makes a packet of the TQI format.
func makeTQI(m *codectest.Maker) {
	m.Little(m.Width, m.Height)
	m.Noise(4)
	w := newBlockWriter(m, 255)
	w.writeEscape = func(run, level int) {
		w.Bits(6, uint32(run-1))
		switch {
		case level > 127:
			w.Bits(16, uint32(level))
		case level < -127:
			w.Bits(16, 0x8000|uint32(level+256))
		default:
			w.Bits(8, uint32(level)&0xFF)
			if level == 0 {
				w.Bits(8, 0)
			}
		}
	}
	for range macroblocks(m) {
		for i := range 6 {
			w.addMean(i, 8)
			w.addCoefficients()
		}
	}
	w.Bits(32, 0)
	data := w.Bytes()
	m.Data = append(m.Data, losslessvideo.SwapWords(nil, append(data, make([]byte, -len(data)&3)...))...)
}

// makeMDEC makes a packet of the MDEC format. The coefficients are small, because the result of the transform is not known for others.
func makeMDEC(m *codectest.Maker) {
	w := newBlockWriter(m, 60)
	w.writeEscape = func(run, level int) { w.Bits(16, uint32(run-1)<<10|uint32(level)&0x3FF) }
	version := 2 + m.IntN(2)
	w.Bits(32, m.Uint32())
	w.Bits(16, uint32(1+m.IntN(3)))
	w.Bits(16, uint32(version))
	for range macroblocks(m) {
		for _, i := range [6]int{5, 4, 0, 1, 2, 3} {
			if version == 2 {
				w.Bits(10, uint32(m.IntN(1024)))
			} else {
				w.addMean(i, 5)
			}
			w.addCoefficients()
		}
	}
	w.Bits(32, 0)
	m.Data = losslessvideo.SwapPairs(nil, w.Bytes())
}

// makeTGQ makes a packet of the TGQ format.
func makeTGQ(m *codectest.Maker) {
	order, size := binary.AppendByteOrder(binary.LittleEndian), uint32(m.IntN(1<<20))
	if m.IntN(2) == 0 {
		order, size = binary.BigEndian, 1<<20+uint32(m.IntN(1<<20))
	}
	m.Noise(4)
	m.Data = binary.LittleEndian.AppendUint32(m.Data, size)
	m.Data = order.AppendUint16(order.AppendUint16(m.Data, uint16(m.Width)), uint16(m.Height))
	m.Noise(4)
	columns := (m.Width + 15) / 16
	for number := range macroblocks(m) {
		x, y := number%columns*16, number/columns*16
		kind := m.IntN(5)
		if kind == 0 && (len(m.Clip.Packets) == 0 || m.Width < 16 || m.Height < 16) {
			kind = 1
		}
		switch kind {
		case 0:
			// The source is in the picture. The vector goes from the source to the macroblock.
			vectorX, vectorY := min(max(m.IntN(16)-8, x+16-m.Width), x), min(max(m.IntN(16)-8, y+16-m.Height), y)
			if vectorX > 7 || vectorY > 7 {
				m.Data = append(m.Data, 6)
				m.Noise(6)
				continue
			}
			m.Data = append(m.Data, 1, byte(vectorX<<4|vectorY&15))
		case 1:
			m.Data = append(m.Data, 3)
			m.Noise(3)
		case 2:
			m.Data = append(m.Data, 6)
			m.Noise(6)
		case 3:
			m.Data = append(m.Data, 12)
			m.Noise(12)
		default:
			data := makeTGQBlocks(m)
			m.Data = append(append(m.Data, byte(len(data))), data...)
		}
	}
}

// makeTGQBlocks makes the coefficients of a macroblock.
//
// Parameters:
//   - m: the source of the random numbers.
func makeTGQBlocks(m *codectest.Maker) []byte {
	const smallest = 13 // The number of bytes that shows that there are coefficients.
	w := bitio.NewLittleWriter(make([]byte, 0, 256))
	for range 6 {
		w.Bits(8, m.Uint32())
		position := 1
		for range m.IntN(12) {
			switch kind := uint32(m.IntN(6)); kind {
			case 0, 2:
				w.Bits(3, kind)
				position++
			case 1:
				run := m.IntN(5)
				w.Bits(2, 1)
				w.Bits(6, uint32(run))
				position += run
			case 3:
				w.Bits(8, 3|uint32(m.IntN(63))<<2)
				position++
			case 4:
				w.Bits(3, kind)
				position += 2
			default:
				w.Bits(16, 0xFF|m.Uint32()<<8)
				position++
			}
		}
		w.Bits(8, 1|uint32(64-position)<<2)
	}
	data := w.Bytes()
	return append(data, make([]byte, max(smallest-len(data), 0))...)
}

// Random packets for the tests of the CineForm decoder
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

package cineform

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) { codectest.CompareRandom(t, "cfhd", "cfhd", 100, 4, makePacket) }

// FuzzDecoders sends damaged packets to the decoder.
func FuzzDecoders(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"cfhd": makePacket})
}

// packetMaker makes a packet.
type packetMaker struct {
	*codectest.Maker
	codes [2][]bitio.Code // The codes for the runs without a sign.
}

// newPacketMaker calculates the codes.
//
// Parameters:
//   - m: the source of the random numbers.
func newPacketMaker(m *codectest.Maker) *packetMaker {
	p := &packetMaker{Maker: m}
	for i, runs := range [][]run{smallRuns[:], largeRuns[:]} {
		var lengths []int8
		for _, r := range runs {
			lengths = append(lengths, r.length)
		}
		p.codes[i] = bitio.CodesFromLengths[int8](lengths, nil)
	}
	return p
}

// clipFormat has the parameters of all packets of a clip. The clip has them in the extradata, which the codec does not use.
type clipFormat struct{ transform, depth, format, isProgressive int }

// makePacket makes a random picture, or a group of two pictures.
//
// Parameters:
//   - m: the source of the random numbers.
func makePacket(m *codectest.Maker) {
	number := len(m.Clip.Packets)
	if number == 0 {
		m.Width, m.Height = 48+16*m.IntN(5), 48+16*m.IntN(3)
		m.Clip.Extradata = []byte{byte(m.One(oneTransform, groupTransform)), byte(m.One(10, 12)), byte(1 + m.IntN(4)), byte(m.IntN(2))}
	}
	m.Arguments = []string{"-cpuflags", "0"} // The assembly functions have different results for very large coefficients.
	e := m.Clip.Extradata
	format := clipFormat{int(e[0]), int(e[1]), int(e[2]), int(e[3])}
	if format.transform == groupTransform && number%2 == 1 {
		m.Big(tagSampleFlags, format.isProgressive, tagSampleType, secondSample, tagFrameType, 2, tagPrecision, format.depth)
		m.Big(tagFrameIndex, 1)
		return
	}
	newPacketMaker(m).write(format)
}

// write makes a packet with coefficients.
//
// Parameters:
//   - f: the format.
func (p *packetMaker) write(f clipFormat) {
	const bayer = 2
	width, height := p.Width, p.Height
	channels := []int{3, 4, 3, 4}[f.format-1]
	p.Big(tagSampleFlags, f.isProgressive, tagTransformType, f.transform, tagFrameIndex, p.IntN(2))
	if f.format == bayer {
		width, height = width/2, height/2
	}
	p.Big(tagWidth, width, tagHeight, height, tagFormat, f.format, tagPrecision, f.depth, tagChannelCount, channels)
	if p.IntN(3) == 0 {
		p.Big(tagInputFormat, p.One(30, 100, 122, 1), tagFormat, f.format)
	}
	if p.IntN(3) == 0 {
		p.Big(tagIndexTable, 2, 1, 2, 3, 4, tagDisplayHeight, height)
	}
	for channel := range channels {
		columns, rows := width/8, height/8
		if f.format == 1 && channel > 0 {
			columns /= 2
		}
		p.Big(tagChannel, channel, tagLowWidth, columns, tagLowHeight, rows, tagMarker, markerCoefficients)
		for range columns * rows {
			p.Big(p.IntN(2000) >> ((f.depth - 10) / 2))
		}
		if len(p.Data)%4 != 0 {
			p.Big(0)
		}
		band := 0
		step := func(count, shift int) {
			for i := range count {
				band++
				p.Big(tagBandInStep, i+1, tagBand, band)
				p.writeBand(columns<<shift, rows<<shift)
			}
		}
		step(3, 0)
		step(3, 1)
		if f.transform == groupTransform {
			step(1, 1)
			step(3, 1)
			step(3, 2)
		}
		step(3, 2)
	}
}

// writeBand writes the coefficients of a band.
//
// Parameters:
//   - width, height: the size of the band.
func (p *packetMaker) writeBand(width, height int) {
	size := (width + 7) / 8 * 8 * height
	if p.IntN(2) == 0 {
		p.Big(tagHighWidth, width, tagHighHeight, height)
	} else {
		p.Big(tagBandWidth, width, tagBandHeight, height)
	}
	set, encoding, quantizer := p.IntN(3), p.One(1, 3, lossless), 1+p.IntN(3)
	p.Big(tagBandEncoding, encoding, tagQuantizer, quantizer, tagBandCoding, set|p.One(0, 0, 0, 16))
	hasPeaks := p.IntN(4) == 0
	if hasPeaks {
		// The table is after the header of a block that the decoder ignores.
		const words = 300
		p.Big(tagPeakOffsetHigh, 0, tagPeakOffsetLow, 8, -tagChunks, words/2)
		for range words {
			p.Little(p.IntN(400) - 200)
		}
		p.Big(tagPeakLevel, 1+p.IntN(20))
	}
	p.Big(tagBandHeader, 0)
	p.writeRuns(size, min(set, 1), 30)
	if hasPeaks {
		p.Big(tagPeakChunk, 0)
	}
	if p.IntN(6) == 0 {
		p.Big(tagQuantizer, 1, tagSecondPass, 0)
		p.writeRuns(size, 0, 0)
	}
}

// writeRuns writes the codes of a band.
//
// Parameters:
//   - size: the number of coefficients.
//   - set: the set of the codes.
//   - most: the largest level.
func (p *packetMaker) writeRuns(size, set int, most int32) {
	w := bitio.NewWriter(make([]byte, 0, 1<<20))
	runs := [][]run{smallRuns[:], largeRuns[:]}[set]
	isShort := p.IntN(8) == 0
	end := 0
	for i, r := range runs {
		if r.count == 0 {
			end = i
		}
	}
	for size > 0 && (!isShort || p.IntN(50) > 0) {
		i := p.IntN(len(runs))
		if p.IntN(2) == 0 {
			i = 0
		}
		r := runs[i]
		if r.count == 0 || int(r.count) > size || r.level > most {
			continue
		}
		if w.Bits(p.codes[set][i].Length, p.codes[set][i].Bits); r.level != 0 {
			w.Bits(1, uint32(p.IntN(2)))
		}
		size -= int(r.count)
	}
	w.Bits(p.codes[set][end].Length, p.codes[set][end].Bits)
	data := w.Bytes()
	p.Data = append(p.Data, data...)
	for len(p.Data)%4 != 0 {
		p.Data = append(p.Data, 0)
	}
}

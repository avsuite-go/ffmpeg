// Random tests of the Snow decoder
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

package snow

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) { codectest.CompareRandom(t, "snow", "snow", 120, 8, newStreamMaker()) }

// FuzzDecoder sends damaged packets to the decoder.
func FuzzDecoder(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"snow": newStreamMaker()})
}

// newStreamMaker returns a function that makes the packets of streams.
func newStreamMaker() func(m *codectest.Maker) {
	var s *streamMaker
	return func(m *codectest.Maker) {
		isFirst := len(m.Clip.Packets) == 0
		if isFirst {
			m.Width, m.Height = 16+m.IntN(80), 16+m.IntN(50)
			m.Arguments = []string{"-cpuflags", "0"}
			s = &streamMaker{format: m.IntN(4)}
			s.d.Stream.Width, s.d.Stream.Height = m.Width, m.Height
		}
		s.Maker = m
		s.picture(isFirst || m.IntN(8) == 0)
	}
}

// streamMaker makes random pictures. The headers and the motion data are correct, and the coefficients are noise.
type streamMaker struct {
	*codectest.Maker
	rangecoder.Encoder
	d      decoder // It has the parameters and the states.
	format int     // The number of times that the chroma planes are smaller, or 3 for no chroma planes.
	count  int     // The number of pictures after the last independent one.
}

// value writes a random number to the header and returns it.
//
// Parameters:
//   - v: the number.
func (s *streamMaker) value(v int) int {
	s.Number(&s.d.header, int32(v), false)
	return v
}

// flag writes a random flag to the header and returns it.
//
// Parameters:
//   - n: the flag is true with the probability 1/n.
func (s *streamMaker) flag(n int) bool {
	v := s.IntN(n) == 0
	s.Bit(&s.d.header[0], v)
	return v
}

// levels writes the number of levels.
func (s *streamMaker) levels() {
	limit := 1
	for shift := s.d.chromaShift; min(s.Width>>shift, s.Height>>shift)>>limit > 1 && limit < maxLevels; {
		limit++
	}
	s.d.levels = s.value(1 + s.IntN(limit))
}

// bandScales writes the scales of the bands.
func (s *streamMaker) bandScales() {
	for range min(s.d.planeCount, 2) {
		for range 1 + 2*s.d.levels {
			s.Number(&s.d.header, int32(s.IntN(60)-20), true)
		}
	}
}

// filter writes random factors for the filter.
func (s *streamMaker) filter() {
	s.flag(2)
	if s.IntN(2) == 0 { // These are the usual factors.
		s.value(1)
		s.value(2)
		s.value(10)
		return
	}
	count := 1 + s.value(s.IntN(reach))
	for range count {
		s.value(s.IntN(s.One(8, 128)))
	}
}

// block writes random motion data. The parameters are those of [decoder.readBlock].
func (s *streamMaker) block(level, x, y int) {
	n, states := s.d.findNeighbors(level, x, y), &s.d.motion
	if level != s.d.depth {
		isWhole := s.IntN(2) == 0
		if s.Bit(states.splitState(&n), isWhole); !isWhole {
			for i := range 4 {
				s.block(level+1, 2*x+i&1, 2*y+i>>1)
			}
			return
		}
	}
	b := block{color: n.left.color, level: uint8(level), isIntra: s.IntN(4) == 0}
	s.Bit(states.kindState(&n), b.isIntra)
	if b.isIntra {
		b.x, b.y = s.d.predictVector(0, &n)
		for i := range b.color[:s.d.planeCount] {
			change := s.IntN(101) - 50
			s.Number(&states.colors[i], int32(change), true)
			b.color[i] += uint8(change)
		}
	} else {
		if s.d.referenceCount > 1 {
			b.reference = uint8(s.IntN(s.d.referenceCount))
			s.Number(states.referenceStates(&n), int32(int(b.reference)), false)
		}
		b.x, b.y = s.d.predictVector(b.reference, &n)
		change := func(v *int16, left, top int16) {
			difference := s.IntN(41) - 20
			if s.IntN(3) == 0 {
				difference = -int(*v) // The vectors do not become too large.
			}
			s.Number(states.vectorStates(b.reference, left, top), int32(difference), true)
			*v += int16(difference)
		}
		change(&b.x, n.left.x, n.top.x)
		change(&b.y, n.left.y, n.top.y)
	}
	s.d.setBlock(&n, b)
}

// change writes the difference between a parameter and its new value.
//
// Parameters:
//   - v: the parameter.
//   - to: the new value.
func (s *streamMaker) change(v *int32, to int) {
	s.Number(&s.d.header, int32(to-int(*v)), true)
	*v = int32(to)
}

// picture writes a random picture.
//
// Parameters:
//   - isKey: the picture has no references.
func (s *streamMaker) picture(isKey bool) {
	d := &s.d
	s.Encoder.Reset(nil)
	state := uint8(rangecoder.Middle)
	s.Bit(&state, isKey)
	if isKey || d.alwaysResets {
		d.reset()
		d.wavelet, d.scale, d.offset, d.vectorScale, d.depth = 0, 0, 0, 0, 0
	}
	if isKey {
		s.count = 0
		s.value(0)
		d.alwaysResets = s.flag(3)
		s.value(s.IntN(3))
		s.value(s.IntN(3))
		d.chromaShift, d.planeCount = s.format%3, 3
		if s.format == 3 {
			d.planeCount = 1
		}
		s.levels()
		if s.format == 3 {
			s.value(1)
		} else {
			s.value(0)
			s.value(s.format)
			s.value(s.format)
		}
		s.flag(2)
		d.maxReferences = 1 + s.value(s.IntN(s.One(2, maxReferences)))
		s.bandScales()
	} else {
		if s.count++; s.flag(s.One(1, 3)) {
			for range min(d.planeCount, 2) {
				s.filter()
			}
		}
		if s.flag(4) {
			s.levels()
			s.bandScales()
		}
	}
	d.referenceCount = min(s.count, d.maxReferences)
	wavelet, vectorScale, depth := int32(d.wavelet), int32(d.vectorScale), int32(d.depth)
	s.change(&wavelet, s.IntN(2))
	s.change(&d.scale, [3]int{losslessScale, s.IntN(100), s.IntN(400)}[s.IntN(3)])
	s.change(&vectorScale, [4]int{1, 2, 4, s.IntN(257)}[s.IntN(4)])
	s.change(&d.offset, s.IntN(255)-127)
	s.change(&depth, s.IntN(2))
	d.wavelet, d.vectorScale, d.depth = uint32(wavelet), uint32(vectorScale), int(depth)
	if !isKey {
		d.setBlocks()
		for y := range d.rows >> d.depth {
			for x := range d.columns >> d.depth {
				s.block(0, x, y)
			}
		}
	}
	s.Data = append(append(s.Data, s.Finish(false)...), 0) // Without the zero, the noise can change the last decision.
	s.Noise(16 + s.IntN(s.Width*s.Height/s.One(2, 20)+1))
}

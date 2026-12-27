// Tests of Dirac with random pictures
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

package dirac

import (
	"math/bits"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) { codectest.CompareRandom(t, "dirac", ID, 120, 8, newStreamMaker()) }

// FuzzDecoder sends damaged packets to the decoder.
func FuzzDecoder(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){ID: newStreamMaker()})
}

// streamMaker makes the packets of one stream.
type streamMaker struct {
	*codectest.Maker
	w              bitio.Writer
	shiftX, shiftY uint
	depth          int
	isSimple       bool     // All pictures use slices, and there are no references.
	kept           []uint32 // The numbers of the pictures that others can use.
	mode           int      // A value of 1 lets each block change the quantizer.
	number         uint32
}

// newStreamMaker returns a function that makes the packets of streams.
func newStreamMaker() func(m *codectest.Maker) {
	var s *streamMaker
	return func(m *codectest.Maker) {
		isFirst := len(m.Clip.Packets) == 0
		if isFirst {
			s = &streamMaker{Maker: m}
			m.Arguments = []string{"-cpuflags", "0"}
			s.sequence()
		}
		s.Maker = m
		s.picture(isFirst)
	}
}

// unsigned writes interleaved Exp-Golomb codes.
//
// Parameters:
//   - values: the numbers.
func (s *streamMaker) unsigned(values ...int) {
	for _, v := range values {
		v++
		for i := bits.Len(uint(v)) - 2; i >= 0; i-- {
			s.w.Bits(2, uint32(v>>i&1))
		}
		s.w.Bits(1, 1)
	}
}

// signed writes an interleaved Exp-Golomb code and its sign.
//
// Parameters:
//   - v: the number.
func (s *streamMaker) signed(v int) {
	s.unsigned(max(v, -v))
	if v != 0 {
		s.w.Bits(1, uint32(v)>>31)
	}
}

// flag writes one random bit and returns it.
//
// Parameters:
//   - chance: the flag is true in one of this number of pictures.
func (s *streamMaker) flag(chance int) bool {
	is := s.IntN(chance) == 0
	s.w.Flag(is)
	return is
}

// noise writes random bytes.
//
// Parameters:
//   - size: the number of bytes.
func (s *streamMaker) noise(size int) {
	for range size {
		s.w.Bits(8, uint32(s.IntN(256)))
	}
}

// unit adds a data unit with the data of the writer to the packet.
//
// Parameters:
//   - kind: the type of the data unit.
func (s *streamMaker) unit(kind int) {
	s.w.Align()
	content := s.w.Bytes()
	s.Data = append(s.Data, "BBCD"...)
	s.Data = append(s.Data, uint8(kind))
	s.Big32(unitHeader+len(content), 0)
	s.Data = append(s.Data, content...)
	s.w = bitio.Writer{}
}

// sequence writes the header of a sequence.
func (s *streamMaker) sequence() {
	chroma := s.IntN(3)
	s.shiftX, s.shiftY = uint(min(chroma, 1)), uint(chroma/2)
	s.Width, s.Height = 2*(5+s.IntN(30)), 2*(5+s.IntN(24))
	s.depth = s.One(1, 1, 2, 2, 3, 4)
	s.isSimple = s.depth > 2 || s.IntN(3) == 0
	s.unsigned(2, s.One(0, 2), 0, 0, 0) // The version, the profile, the level and the usual format.
	s.w.Flag(true)
	s.unsigned(s.Width, s.Height)
	s.w.Flag(true)
	s.unsigned(chroma)
	s.w.Bits(4, 0) // The scan format, the frame rate, the shape of the pixels and the visible area.
	s.w.Flag(true)
	s.unsigned(s.depth)
	s.w.Flag(false) // The colors.
	s.unsigned(0)
	s.unit(unitSequence)
}

// picture writes a picture.
//
// Parameters:
//   - isFirst: the picture is the first one.
func (s *streamMaker) picture(isFirst bool) {
	s.w.Bits(32, s.number)
	references, kind := 0, unitPicture
	if !s.isSimple && !isFirst {
		references = s.IntN(3)
	}
	for range references {
		s.signed(int(int32(s.kept[s.IntN(len(s.kept))] - s.number)))
	}
	if isFirst || s.IntN(3) != 0 {
		kind |= 4
		old := 0
		if len(s.kept) > 3 && s.IntN(3) != 0 {
			old = int(int32(s.kept[0] - s.number))
			s.kept = s.kept[1:]
		}
		s.signed(old)
		s.kept = append(s.kept, s.number)
	}
	switch {
	case !s.isSimple:
		kind |= references | s.One(0, 0x40)
	case s.IntN(2) == 0:
		kind = 0xE8 | kind&4
	default:
		kind = 0xC8 | kind&4
	}
	s.number++
	if references > 0 {
		s.prediction(references)
		s.w.Align()
		if s.flag(12) { // There are no coefficients.
			s.unit(kind)
			return
		}
	} else {
		s.w.Align()
	}
	kinds, levels := s.IntN(len(wavelets)), 1+s.IntN(4)
	for s.Width>>s.shiftX <= 1<<levels {
		levels-- // FFmpeg reads before the start of a row if a level has only two columns.
	}
	s.unsigned(kinds, levels)
	if s.isSimple {
		s.slices(kind&0x20 != 0, levels)
	} else {
		s.bands(levels)
	}
	s.unit(kind)
}

// bands writes the coefficients with the core syntax.
//
// Parameters:
//   - levels: the number of levels.
func (s *streamMaker) bands(levels int) {
	if s.flag(2) {
		for level := range levels + 1 {
			shift := levels - level
			s.unsigned(1+s.IntN(min(max(s.Width>>shift, 1), 6)), 1+s.IntN(min(max(s.Height>>shift, 1), 6)))
		}
		s.mode = s.IntN(2)
		s.unsigned(s.mode)
	}
	for i := range 3 {
		// A random change of a quantizer can be an error. FFmpeg does not draw the plane if most bands have errors.
		left := 3*levels + 1
		if s.mode != 0 {
			left /= 2
		}
		width, height := s.Width, s.Height
		if i > 0 {
			width, height = width>>s.shiftX, height>>s.shiftY
		}
		for level := range levels {
			for range 4 - min(level, 1) {
				s.w.Align()
				if left == 0 || s.IntN(3) == 0 {
					s.unsigned(0)
					continue
				}
				left--
				size := 64 + pad(width, levels)*pad(height, levels)>>(2*(levels-level))*s.One(1, 2)
				s.unsigned(size, s.IntN(24))
				s.w.Align()
				s.noise(size)
			}
		}
	}
}

// slices writes the coefficients with one of the syntaxes for slices.
//
// Parameters:
//   - isHighQuality: use the high-quality syntax.
//   - levels: the number of levels.
func (s *streamMaker) slices(isHighQuality bool, levels int) {
	columns, rows := 1+s.IntN(min(s.Width, 8)), 1+s.IntN(min(s.Height, 8))
	s.unsigned(columns, rows)
	first, second := s.IntN(3), 1+s.IntN(3)
	if !isHighQuality {
		first = second * (8 + s.IntN(120))
	}
	s.unsigned(first, second)
	if s.flag(2) {
		for range 3*levels + 1 {
			s.unsigned(s.IntN(12))
		}
	}
	s.w.Align()
	for range columns * rows {
		if !isHighQuality {
			s.w.Bits(7, uint32(s.IntN(40)))
			s.w.Align() // This bit starts the size of the luma.
			s.noise(first/second - 1)
			continue
		}
		s.noise(first)
		s.w.Bits(8, uint32(s.IntN(40)))
		for range 3 {
			size := s.IntN(80)
			s.w.Bits(8, uint32(size))
			s.noise(size * second)
		}
	}
}

// prediction writes the parameters of the prediction and the motion data.
//
// Parameters:
//   - references: the number of references.
func (s *streamMaker) prediction(references int) {
	s.w.Align()
	index, size, columns := 0, blockSize{}, 0
	for {
		index = s.IntN(len(blockSizes))
		if size = blockSizes[index]; index == 0 {
			size.stepX, size.stepY = 4*(1+s.IntN(4)), 4*(1+s.IntN(4))
			size.width, size.height = size.stepX+2*s.IntN(size.stepX/2+1), size.stepY+2*s.IntN(size.stepY/2+1)
		}
		columns = (s.Width + 4*size.stepX - 1) / (4 * size.stepX)
		// FFmpeg adds pixels that are far to the right of the picture to the start of the next row.
		if 4*columns*size.stepX+size.width-size.stepX <= s.Width+32 {
			break
		}
	}
	if s.unsigned(index); index == 0 {
		s.unsigned(size.width, size.height, size.stepX, size.stepY)
	}
	s.unsigned(s.IntN(4)) // The precision.
	if s.flag(4) {
		for range references {
			if s.flag(2) {
				s.signed(s.IntN(41) - 20)
				s.signed(s.IntN(41) - 20)
			}
			if s.flag(2) {
				shift := s.IntN(8)
				s.unsigned(shift)
				for range 4 {
					s.signed(s.IntN(8<<shift+1) - 4<<shift)
				}
			}
			if s.flag(2) {
				shift := s.IntN(10)
				s.unsigned(shift)
				s.signed(s.IntN(21) - 10)
				s.signed(s.IntN(21) - 10)
			}
		}
	}
	s.unsigned(0)
	if s.flag(3) {
		s.unsigned(1 + s.IntN(6))
		for range references {
			s.signed(s.IntN(60) - 20)
		}
	}
	s.w.Align()
	rows := (s.Height + 4*size.stepY - 1) / (4 * size.stepY)
	s.splits(columns, rows)
	s.w.Align()
	count := columns * rows * 16
	for range 1 + 2*references + 3 {
		s.unsigned(count * 4)
		s.w.Align()
		s.noise(count * 4)
	}
}

// splits writes random sizes of the blocks. It tries random bytes, because not all numbers are correct.
//
// Parameters:
//   - columns, rows: the number of superblocks.
func (s *streamMaker) splits(columns, rows int) {
	data := make([]byte, 4+columns*rows)
	for {
		for i := range data {
			data[i] = uint8(s.IntN(256))
		}
		r := bitio.NewReader(data)
		var a arithmetic
		a.start(&r, uint32(len(data)))
		if _, err := readSplits(&a, columns, rows); err == nil {
			break
		}
	}
	s.unsigned(len(data))
	s.w.Align()
	for _, b := range data {
		s.w.Bits(8, uint32(b))
	}
}

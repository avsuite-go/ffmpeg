// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	largestLevel   = 8191 // The largest quantized line.
	escapeLevel    = 16   // A larger number follows in the stream.
	escapeBook     = 11   // The codebook that has such numbers.
	middleFactor   = 100  // The scale factor for the gain 1.
	noNoise        = -17  // There is no noise in the band.
	noLevel        = -1000
	octaveOfEnergy = 1.44269504
)

// powers contains the levels of the lines before the scale factor. The index is the quantized line.
var powers [largestLevel + 1]float32

// scales contains the gain for each scale factor.
var scales [256]float32

func init() {
	for i := range powers {
		powers[i] = float32(libm.Pow(float64(i), 4.0/3))
	}
	for i := range scales {
		scales[i] = float32(libm.Exp2(float64(i-middleFactor) / 4))
	}
}

// bookShape contains the properties of a codebook for spectral lines.
type bookShape struct {
	count    int // The number of lines in a code.
	size     int // The number of levels of a line.
	offset   int // The symbol for the level zero.
	unsigned bool
}

// bookShapes contains the shape of each codebook. The first one is codebook 1.
var bookShapes = [len(spectrumBooks)]bookShape{
	{4, 3, 1, false}, {4, 3, 1, false}, {4, 3, 0, true}, {4, 3, 0, true}, {2, 9, 4, false}, {2, 9, 4, false},
	{2, 8, 0, true}, {2, 8, 0, true}, {2, 13, 0, true}, {2, 13, 0, true}, {2, 17, 0, true},
}

// track is the spectrum of one channel, or of a combination of channels.
type track struct {
	framing
	lines [mostLines]float32 // The lines of all transforms, in sequence.
}

// spectrumReader reads the lines of the tracks. Its memory is only for the time of one call.
type spectrumReader struct {
	levels [mostLines]int16                  // The quantized lines in the sequence of the stream.
	books  [mostWindows][mostBands + 1]uint8 // The codebook of each band.
	filled [mostWindows][mostBands + 1]bool  // The bands that have lines.
}

// read reads the lines of a track.
//
// Parameters:
//   - r: the reader.
//   - t: the track. Its framing is known.
//   - sequence: the number of the frame. It selects the random numbers.
func (s *spectrumReader) read(r *reader, t *track, sequence int) error {
	clear(t.lines[:])
	if err := s.readSections(r, t); err != nil {
		return err
	}
	if err := s.readLevels(r, t); err != nil {
		return err
	}
	if err := s.scale(r, t); err != nil {
		return err
	}
	if r.Flag() {
		s.fill(r, t, sequence)
	}
	if r.Left() < 0 {
		return audiodec.ErrPacket
	}
	return nil
}

// readSections reads the codebooks of the bands. A section is a sequence of bands with the same codebook.
//
// Parameters:
//   - r, t: refer to [spectrumReader.read].
func (s *spectrumReader) readSections(r *reader, t *track) error {
	for g := range t.groups {
		size := 5
		if t.length(g) <= 512 {
			size = 3
		}
		most := t.bandCount(g)
		for band := 0; band < most; {
			book := uint8(r.Bits(4))
			end := band + 1
			for {
				n := r.number(size)
				if end += n; n != 1<<size-1 || end > most {
					break
				}
			}
			if book > escapeBook || end > most {
				return audiodec.ErrPacket
			}
			for ; band < end; band++ {
				s.books[g][band] = book
			}
		}
	}
	return nil
}

// readLevels reads the quantized lines.
//
// Parameters:
//   - r, t: refer to [spectrumReader.read].
func (s *spectrumReader) readLevels(r *reader, t *track) error {
	position := 0
	for g := range t.groups {
		offsets := bandOffsets[t.length(g)]
		count := t.windowsIn[g]
		for band := range t.bandCount(g) {
			end := position + (offsets[band+1]-offsets[band])*count
			levels := s.levels[position:end]
			position = end
			if book := s.books[g][band]; book == 0 {
				clear(levels)
			} else if !readBand(r, levels, int(book)) {
				return audiodec.ErrPacket
			}
			s.filled[g][band] = false
			for _, v := range levels {
				if v != 0 {
					s.filled[g][band] = true
					break
				}
			}
		}
		if r.Left() < 0 {
			return audiodec.ErrPacket
		}
	}
	return nil
}

// readBand reads the quantized lines of one band. The result is false if a line is too large.
//
// Parameters:
//   - r: the reader.
//   - levels: the function writes the lines here.
//   - number: the number of the codebook.
func readBand(r *reader, levels []int16, number int) bool {
	codes, shape := spectrumCodes[number-1].VLC, &bookShapes[number-1]
	for ; len(levels) >= shape.count; levels = levels[shape.count:] {
		symbol := int(r.VLC(codes))
		for i := shape.count - 1; i >= 0; i-- {
			levels[i] = int16(symbol%shape.size - shape.offset)
			symbol /= shape.size
		}
		if !shape.unsigned {
			continue
		}
		var negative [4]bool
		for i, v := range levels[:shape.count] {
			negative[i] = v != 0 && r.Flag()
		}
		for i := range shape.count {
			if number == escapeBook && levels[i] == escapeLevel {
				size := r.Ones(16) + 4
				level := 1<<size + r.number(size)
				if level > largestLevel {
					return false
				}
				levels[i] = int16(level)
			}
			if negative[i] {
				levels[i] = -levels[i]
			}
		}
	}
	return true
}

// scale reads the scale factors and calculates the lines. The stream has the lines of the transforms of a group band by band. The
// function moves them to their transforms.
//
// Parameters:
//   - r, t: refer to [spectrumReader.read].
func (s *spectrumReader) scale(r *reader, t *track) error {
	factor := r.number(8)
	isFirst := true
	position, start := 0, 0
	for g := range t.groups {
		length := t.length(g)
		offsets := bandOffsets[length]
		for band := range t.bandCount(g) {
			width := offsets[band+1] - offsets[band]
			if !s.filled[g][band] {
				position += width * t.windowsIn[g]
				continue
			}
			if !isFirst {
				factor += r.difference(scaleFactorCodes)
			}
			if isFirst = false; factor < 0 || factor >= len(scales) {
				return audiodec.ErrPacket
			}
			gain := scales[factor]
			for w := range t.windowsIn[g] {
				dequantize(t.lines[start+w*length+offsets[band]:][:width], s.levels[position:], gain)
				position += width
			}
		}
		start += length * t.windowsIn[g]
	}
	return nil
}

// dequantize calculates the lines from the quantized lines.
//
// Parameters:
//   - lines: the function writes the lines here.
//   - levels: the quantized lines.
//   - gain: the gain for the scale factor.
func dequantize(lines []float32, levels []int16, gain float32) {
	levels = levels[:len(lines)]
	for i, level := range levels {
		if level < 0 {
			lines[i] = -powers[-level] * gain
		} else {
			lines[i] = powers[level] * gain
		}
	}
}

// fill puts noise in the bands without lines. The level of the noise is a difference from the band before it.
//
// Parameters:
//   - r, t, sequence: refer to [spectrumReader.read].
func (s *spectrumReader) fill(r *reader, t *track, sequence int) {
	generator := newRandom(sequence)
	level := float32(noLevel)
	start := 0
	for g := range t.groups {
		length := t.length(g)
		offsets := bandOffsets[length]
		for band := range t.bandCount(g) {
			area := bandArea{t.lines[:], start + offsets[band], offsets[band+1] - offsets[band], length, t.windowsIn[g]}
			if s.filled[g][band] {
				level = area.level()
				continue
			}
			if level == noLevel {
				level = s.firstLevel(t)
			}
			delta := r.difference(noiseFillCodes) + noiseFillCodes.middle + noNoise
			if delta == noNoise {
				continue
			}
			level += float32(delta)
			gain := libm.Pow32(2, 0.5*level)
			for w := range area.windows {
				for i := range area.window(w) {
					area.window(w)[i] = generator.noise() * gain
				}
			}
		}
		start += length * t.windowsIn[g]
	}
}

// firstLevel returns the level of the first band that has lines.
//
// Parameters:
//   - t: the track.
func (s *spectrumReader) firstLevel(t *track) float32 {
	start := 0
	for g := range t.groups {
		length := t.length(g)
		offsets := bandOffsets[length]
		for band := range t.bandCount(g) {
			if s.filled[g][band] {
				return bandArea{t.lines[:], start + offsets[band], offsets[band+1] - offsets[band], length, t.windowsIn[g]}.level()
			}
		}
		start += length * t.windowsIn[g]
	}
	return noLevel
}

// bandArea is one band in all transforms of a group.
type bandArea struct {
	lines   []float32 // The lines of all transforms of the frame.
	start   int       // The first line in the first transform.
	width   int       // The number of lines in one transform.
	stride  int       // The distance between two transforms.
	windows int
}

// window returns the lines of one transform.
//
// Parameters:
//   - w: the index of the transform in the group.
func (a bandArea) window(w int) []float32 { return a.lines[a.start+w*a.stride:][:a.width] }

// level returns the mean energy of the lines as a logarithm with the base 2.
func (a bandArea) level() float32 {
	sum := float32(0)
	for w := range a.windows {
		for _, v := range a.window(w) {
			sum += float32(v * v)
		}
	}
	return octaveOfEnergy * libm.Log32(sum/float32(a.windows*a.width))
}

// Slices of the H.264 decoder
// Copyright (c) 2003 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/h264_slice.c in FFmpeg 9.1.

package h264

import (
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/h264tables"
	"github.com/avsuite-go/ffmpeg/internal/progress"
)

// sliceSetup has the data of a slice that does not change while the decoder reads its macroblocks. The decoder makes a copy for
// each slice, because it reads the headers before the macroblocks.
type sliceSetup struct {
	header
	picture    *picture
	motion     *motion // The data of the picture.
	references [2][48]reference
	quantizers *quantizers
	direct     directState

	number        uint16 // The number of the slice in the picture.
	adaptive      bool   // Each pair of macroblocks can be from a frame or from fields.
	x264Build     int    // The version of the encoder x264, or -1.
	countsAreZero bool   // The stream uses a rule of the reference decoder for slices with partitions.
}

// slice has the state of the decoder in a slice. The type is the hub of the package: the parts of the decoder add their
// functions to it.
type slice struct {
	sliceSetup
	*grid
	neighbors
	cache caches

	symbols    symbols
	arithmetic arithmeticSymbols
	runs       runSymbols

	// These fields are for the current macroblock.
	mb, x, y                                 int
	field                                    bool // The macroblock is from a field.
	previousSkipped, nextSkipped             bool // Only for pairs of macroblocks.
	quarters                                 [4]blockType
	lumaMode, chromaMode                     int
	codedParts                               int
	raw                                      []byte // The samples of a macroblock without compression.
	residue                                  [768]int32
	emptyBits                                uint // The number of bits in residue that have no information. Refer to [wrap].
	means                                    [3][16]int32
	hasTopLeft, hasTop, hasLeft, hasTopRight int
	topCoded, leftCoded, largeNeighbors      int

	qp         int
	chromaQP   [2]int
	lastChange int // The last change of the quantizer.

	painter painter
	rows    *progress.Rows // The complete rows of the current picture or field.
	// finishRow is called after each row of macroblocks, or pair of rows.
	finishRow func()
}

// newSlice makes the state.
func newSlice() *slice {
	s := &slice{}
	s.arithmetic.slice, s.runs.slice = s, s
	for list := range s.cache.references {
		// The prediction of vectors must not use the positions at the right side of the macroblock.
		for y := 2; y <= 4; y++ {
			s.cache.references[list][y*cacheWidth] = partNotKnown
		}
	}
	return s
}

// position returns the column and the row of the first macroblock. The result ok is false if it is not in the picture.
//
// Parameters:
//   - l: the size of the picture.
func (s *sliceSetup) position(l *layout) (x, y int, ok bool) {
	shift := uint(boolInt(s.adaptive || s.structure != fullFrame))
	x, y = s.firstBlock%l.width, s.firstBlock/l.width<<shift
	ok = s.firstBlock<<shift < l.width*l.height && y < l.height
	if s.structure == bottomField {
		y++
	}
	return x, y, ok
}

// finish completes the setup. The header and the references must be complete.
//
// Parameters:
//   - l: the size of the picture.
func (s *sliceSetup) finish(l *layout) error {
	if _, _, ok := s.position(l); !ok {
		return invalid("position of a slice")
	}
	if s.pps.WeightedBipred == 2 && s.kind == bidirectionalSlice {
		s.setImplicitWeights(-1)
		if s.adaptive {
			s.setImplicitWeights(0)
			s.setImplicitWeights(1)
		}
	}
	s.startDirect()
	return nil
}

// start prepares the state for the data of a slice.
//
// Parameters:
//   - setup: the data from the header.
func (s *slice) start(setup *sliceSetup) {
	s.sliceSetup = *setup
	s.x, s.y, _ = s.position(&s.layout)
	s.field = s.structure != fullFrame
	s.previousSkipped, s.nextSkipped = false, false
	s.lastChange = 0
	s.qp = s.startQP
	s.updateChromaQP()
}

// decode reads and paints all macroblocks of the slice.
//
// Parameters:
//   - partitions: the readers for the data. Refer to [runSymbols].
//   - size: the number of bits in the unit of the slice.
func (s *slice) decode(partitions [3]*bitio.Reader, size int) error {
	if s.pps.Arithmetic {
		return s.decodeArithmetic(partitions[0], size)
	}
	return s.decodeRuns(partitions, size)
}

// decodeArithmetic is [slice.decode] for arithmetic coding.
//
// Parameters:
//   - r: the reader for the data.
//   - size: refer to [slice.decode].
func (s *slice) decodeArithmetic(r *bitio.Reader, size int) error {
	a := &s.arithmetic
	r.Align()
	// FFmpeg reads pairs of bytes before it needs them. It finds an error after more than four additional bytes.
	last := (size+7)>>3 - r.Position()>>3 + 4
	if !a.open(r.Rest()) {
		return invalid("start of the data")
	}
	table := 0
	if s.kind != intraSlice {
		table = s.contextSet + 1
	}
	a.setStates(&h264tables.ContextStart[table], max(s.qp-6*(int(s.sps.BitDepth)-8), 0))
	s.symbols = a
	for {
		if err := s.decodeUnit(); err != nil {
			return err
		}
		end := a.end()
		if a.position()>>4*2+2 > last {
			return invalid("size of the data")
		}
		if s.advance() || end {
			return nil
		}
	}
}

// decodeRuns is [slice.decode] for variable-length codes.
//
// Parameters:
//   - partitions, size: refer to [slice.decode].
func (s *slice) decodeRuns(partitions [3]*bitio.Reader, size int) error {
	r := &s.runs
	r.partitions, r.run = partitions, -1
	s.symbols = r
	for {
		if err := s.decodeUnit(); err != nil {
			return err
		}
		if s.advance() {
			return nil
		}
		if left := size - partitions[0].Position(); left <= 0 && r.run <= 0 {
			if left < 0 {
				return invalid("size of the data")
			}
			return nil
		}
	}
}

// decodeUnit decodes one macroblock, or the two macroblocks of a pair.
func (s *slice) decodeUnit() error {
	if err := s.decodeMacroblock(); err != nil || !s.adaptive {
		return err
	}
	s.y++
	err := s.decodeMacroblock()
	s.y--
	return err
}

// decodeMacroblock decodes one macroblock.
func (s *slice) decodeMacroblock() error {
	if err := s.readMacroblock(); err != nil {
		return err
	}
	s.painter.paint(s)
	return nil
}

// advance goes to the next macroblock. It returns true at the end of the picture.
func (s *slice) advance() bool {
	s.x++
	if s.x < s.width {
		return false
	}
	s.x = 0
	s.y++
	if s.adaptive || s.structure != fullFrame {
		s.y++
	}
	s.finishRow()
	if s.y >= s.height {
		return true
	}
	if s.adaptive {
		// Without data, a pair has the same type as the pair above it.
		above := s.at(s.x, s.y) - s.stride
		s.field = s.owned(above) && s.motion.types[above].has(typeField)
	}
	return false
}

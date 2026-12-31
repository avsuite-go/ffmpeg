// WMA compatible codec
// Copyright (c) 2002-2007 The FFmpeg Project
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

// Ported to Go from libavcodec/wma.c in FFmpeg 9.1.

package wma

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// errCoefficients is the error for coefficients that are outside a block.
var errCoefficients = fmt.Errorf("too many WMA coefficients: %w", avutil.ErrInvalidData)

// run is the meaning of a code for coefficients: some zeros, and then a number.
type run struct {
	zeros uint16
	level float32
}

// These symbols of a table for coefficients have a different meaning.
const (
	symbolEscape = 0
	symbolEnd    = 1
	firstRun     = 2 // The first symbol for a run.
)

// coefficientBook has the codes for coefficients.
type coefficientBook struct {
	codes *bitio.VLC
	runs  []run

	// These fields are for the encoder.
	lengths []uint8
	bits    []uint32
	levels  []levelCodes // The first entry is for level 1.
}

// levelCodes has the codes for one level.
type levelCodes struct {
	first int32 // The symbol for the level without zeros before it.
	count int32 // The number of symbols. Each one has one zero more.
}

// newCoefficientBook makes a table.
//
// Parameters:
//   - lengths, codes: the variable-length codes.
//   - counts: the number of codes for each level. The first code of a level has no zeros, the second one has one zero.
func newCoefficientBook(lengths []uint8, codes []uint32, counts []uint16) coefficientBook {
	b := coefficientBook{
		codes: bitio.MustVLC(9, bitio.Codes(lengths, codes)), runs: make([]run, firstRun, len(codes)), lengths: lengths, bits: codes,
	}
	for i, count := range counts {
		b.levels = append(b.levels, levelCodes{int32(len(b.runs)), int32(count)})
		for zeros := range min(count, uint16(len(codes)-len(b.runs))) {
			b.runs = append(b.runs, run{zeros, float32(i + 1)})
		}
	}
	return b
}

// readEscape reads a number and the number of zeros before it, for coefficients that have no code.
type readEscape func(r *bitio.Reader) (zeros int, level int32, err error)

// read reads the coefficients of a block.
//
// Parameters:
//   - r: the reader.
//   - dst: the function writes the coefficients here. It does not change the values that are zero. The length is a power of two.
//   - start, count: the first position, and the position after the last one.
//   - escape: reads the other coefficients.
func (b *coefficientBook) read(r *bitio.Reader, dst []float32, start, count int, escape readEscape) error {
	mask := len(dst) - 1
	i := start
	for ; i < count; i++ {
		symbol := r.VLC(b.codes)
		if symbol == symbolEnd {
			break
		}
		var level float32
		if symbol >= firstRun {
			v := b.runs[symbol]
			i += int(v.zeros)
			level = v.level
		} else {
			zeros, v, err := escape(r)
			if err != nil {
				return err
			}
			i += zeros
			level = float32(v)
		}
		if !r.Flag() {
			level = -level
		}
		dst[i&mask] = level
	}
	if i > count {
		return errCoefficients
	}
	return nil
}

// write writes the coefficients of a block. It returns false if a coefficient is too large.
//
// Parameters:
//   - w: the writer.
//   - values: the coefficients.
//   - levelBits, zeroBits: the size of a coefficient without a code, and of the number of zeros before it.
func (b *coefficientBook) write(w *bitio.Writer, values []int32, levelBits, zeroBits int) bool {
	zeros := int32(0)
	for _, v := range values {
		if v == 0 {
			zeros++
			continue
		}
		symbol, level := int32(symbolEscape), max(v, -v)
		if int(level) <= len(b.levels) {
			if c := b.levels[level-1]; zeros < c.count {
				symbol = c.first + zeros
			}
		}
		w.Bits(int(b.lengths[symbol]), b.bits[symbol])
		if symbol == symbolEscape {
			if level>>levelBits != 0 {
				return false
			}
			w.Bits(levelBits, uint32(level))
			w.Bits(zeroBits, uint32(zeros))
		}
		w.Flag(v < 0)
		zeros = 0
	}
	if zeros > 0 {
		w.Bits(int(b.lengths[symbolEnd]), b.bits[symbolEnd])
	}
	return true
}

// frameBits returns the binary logarithm of the number of samples in a frame.
//
// Parameters:
//   - rate: the sample rate.
//   - version: 1 or 2, or 3 for WMA Pro, WMA Lossless and WMA Voice.
//   - flags: the flags in the header of the stream, for version 3.
func frameBits(rate, version int, flags uint32) int {
	var size int
	switch {
	case rate <= 16000:
		size = 9
	case rate <= 22050 || rate <= 32000 && version == 1:
		size = 10
	case rate <= 48000 || version < 3:
		size = 11
	case rate <= 96000:
		size = 12
	default:
		size = 13
	}
	if version == 3 {
		size += [4]int{0, 1, -1, -2}[flags>>1&3]
	}
	return size
}

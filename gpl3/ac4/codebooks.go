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

import "github.com/avsuite-go/ffmpeg/internal/bitio"

// book is a codebook in the form of the standard. The symbol is the index.
type book struct {
	lengths []uint8
	codes   []uint32
}

// codebook is a codebook that the decoder can use.
type codebook struct {
	*bitio.VLC
	middle int // The symbol for the difference zero.
}

// table makes the codebook.
func (b book) table() codebook {
	return codebook{bitio.MustVLC(9, bitio.Codes(b.lengths, b.codes)), len(b.lengths) / 2}
}

// The types of differences between parameters. They are the last index of a group of codebooks.
const (
	firstValue      = iota // There is no difference. This is a value.
	frequencyChange        // The difference from the adjacent band.
	timeChange             // The difference from the last time.
)

// The codebooks. Refer to the tables with similar names.
var (
	spectrumCodes    [len(spectrumBooks)]codebook
	scaleFactorCodes = scaleFactorBook.table()
	noiseFillCodes   = noiseFillBook.table()
	envelopeCodes    [len(envelopeBooks)][len(envelopeBooks[0])][3]codebook
	noiseCodes       [len(noiseBooks)][3]codebook
	couplingCodes    [len(couplingBooks)][len(couplingBooks[0])][3]codebook
)

func init() {
	for i, b := range spectrumBooks {
		spectrumCodes[i] = b.table()
	}
	for i := range envelopeBooks {
		for j, set := range envelopeBooks[i] {
			envelopeCodes[i][j] = tables(set)
		}
	}
	for i, set := range noiseBooks {
		noiseCodes[i] = tables(set)
	}
	for i := range couplingBooks {
		for j, set := range couplingBooks[i] {
			couplingCodes[i][j] = tables(set)
		}
	}
}

// tables makes the codebooks for the three types of differences.
//
// Parameters:
//   - set: the codebooks in the form of the standard.
func tables(set [3]book) (result [3]codebook) {
	for i, b := range set {
		result[i] = b.table()
	}
	return result
}

// reader reads the numbers of a stream.
type reader struct{ bitio.Reader }

// newReader returns a reader for data.
//
// Parameters:
//   - data: the data.
func newReader(data []byte) *reader { return &reader{bitio.NewReader(data)} }

// variable reads a number that has a variable number of bits.
//
// Parameters:
//   - bits: the number of bits in each part of the number.
func (r *reader) variable(bits int) int {
	for value := 0; ; value = (value + 1) << bits {
		value += int(r.Bits(bits))
		if !r.Flag() || value > largestNumber {
			return min(value, largestNumber)
		}
	}
}

// largestNumber is the limit for a number in the stream. Such a number is never correct.
const largestNumber = 1 << 24

// extended reads a number. If all of its bits are one, a variable number follows, and the result is the sum.
//
// Parameters:
//   - bits: the number of bits.
//   - more: refer to [reader.variable].
func (r *reader) extended(bits, more int) int {
	value := int(r.Bits(bits))
	if value == 1<<bits-1 {
		value += r.variable(more)
	}
	return value
}

// number reads a number of the given size as an int.
//
// Parameters:
//   - bits: the number of bits.
func (r *reader) number(bits int) int { return int(r.Bits(bits)) }

// difference reads a code and returns its distance from the middle of the codebook.
//
// Parameters:
//   - c: the codebook.
func (r *reader) difference(c codebook) int { return int(r.VLC(c.VLC)) - c.middle }

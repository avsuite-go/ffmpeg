// Coefficients of Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavsdec.c in FFmpeg 9.1.

package cavs

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// errCode shows that a code is too long.
var errCode = picture.Invalid("Exp-Golomb code")

// readCode reads an unsigned Exp-Golomb code. The result is negative if the code has more than 12 zeros.
//
// Parameters:
//   - r: the data.
//   - order: the number of extra bits after the code.
func readCode(r *bitio.Reader, order int) int {
	window := r.Window()
	zeros := bits.LeadingZeros64(window)
	if zeros > 12 {
		r.Skip(2*min(zeros, 31) + 1)
		return -1
	}
	size := 2*zeros + 1 + order
	r.Skip(size)
	return int(window>>(64-size)) - 1<<order
}

// readSigned reads a signed Exp-Golomb code: 0, 1, -1, 2, -2 and so on.
//
// Parameters:
//   - r: the data.
func readSigned(r *bitio.Reader) int32 {
	zeros := min(bits.LeadingZeros64(r.Window()), 31)
	r.Skip(zeros)
	v := r.Bits(zeros + 1)
	if v&1 != 0 {
		return -int32(v >> 1)
	}
	return int32(v >> 1)
}

// residualState has the memory for the coefficients of a block.
type residualState struct {
	// block has the coefficients. It is zero before each block, unless the last block had an error. This is the same in FFmpeg.
	block blocks.Block
}

// escapeCode is the first code that does not have a level.
const escapeCode = 59

// addResidual reads the coefficients of a block, and adds the differences to the pixels.
//
// Parameters:
//   - sets: the codes. The first set is for the first coefficient.
//   - order: the number of extra bits in the codes of the levels after an escape code.
//   - quantizer: the quantizer of the block.
//   - pix, stride: the pixels.
func (d *decoder) addResidual(sets []codeSet, order, quantizer int, pix []byte, stride int) error {
	const most = 65
	var levels [most]int16
	var runs [most]uint8
	count := 0
	for ; count < most; count++ {
		set := &sets[0]
		code := readCode(&d.r, set.order)
		if code < 0 {
			return errCode
		}
		if code < escapeCode {
			c := set.codes[code]
			if c.level == 0 {
				break
			}
			levels[count], runs[count] = int16(c.level), uint8(c.run)
			sets = sets[c.next:]
			continue
		}
		run := (code-escapeCode)/2 + 1
		if run > 64 {
			return picture.Invalid("number of zeros")
		}
		number := readCode(&d.r, order)
		if number < 0 || number > 32767 {
			return errCode
		}
		level := int32(number) + 1
		if run <= set.longest {
			level += int32(set.added[run]) - 1
		}
		for level > sets[0].limit {
			sets = sets[1:]
		}
		if code&1 != 0 {
			level = -level
		}
		levels[count], runs[count] = int16(level), uint8(run)
	}
	// The last coefficient is first in the stream.
	scale, shift := int32(scales[quantizer]), scaleShifts[quantizer]
	at := -1
	for i := count - 1; i >= 0; i-- {
		if at += int(runs[i]); at > 63 {
			return picture.Invalid("position of a coefficient")
		}
		d.block[mpegtables.ZigzagOrder[at]] = int16((int32(levels[i])*scale + 1<<(shift-1)) >> shift)
	}
	addBlock.Best(pix, stride, &d.block)
	d.block = blocks.Block{}
	return nil
}

// addChromaResidual reads the differences of the two chroma blocks.
//
// Parameters:
//   - pattern: the blocks with coefficients.
func (d *decoder) addChromaResidual(pattern uint8) error {
	for i := 1; i <= 2; i++ {
		if pattern&(8<<i) == 0 {
			continue
		}
		pix, stride := d.target(i)
		if err := d.addResidual(chromaSets, 0, int(chromaQuantizers[d.quantizer]), pix, stride); err != nil {
			return err
		}
	}
	return nil
}

// readPattern reads the number of the blocks with coefficients, and the change of the quantizer.
//
// Parameters:
//   - patterns: the table of the patterns.
//   - code: the number of the pattern, or a negative number if it is in the stream.
func (d *decoder) readPattern(patterns *[64]uint8, code int) (uint8, error) {
	if code < 0 {
		code = readCode(&d.r, 0)
	}
	if uint(code) > 63 {
		return 0, picture.Invalid("pattern of the blocks")
	}
	pattern := patterns[code]
	if pattern != 0 && !d.hasQuantizer {
		d.quantizer = (d.quantizer + int(readSigned(&d.r))) & 63
	}
	return pattern, nil
}

// addInterResidual reads the differences of a macroblock with motion.
func (d *decoder) addInterResidual() error {
	pattern, err := d.readPattern(&interPatterns, -1)
	if err != nil {
		return err
	}
	pix, stride := d.target(0)
	for i := range 4 {
		if pattern&(1<<i) == 0 {
			continue
		}
		if err := d.addResidual(interSets, 0, d.quantizer, pix[i&1*8+i>>1*8*stride:], stride); err != nil {
			return err
		}
	}
	return d.addChromaResidual(pattern)
}

// target returns the pixels of the current macroblock in a plane, and the distance between two rows.
//
// Parameters:
//   - plane: the number of the plane.
func (d *decoder) target(plane int) ([]byte, int) {
	p := &d.current.planes[plane]
	return p.Pix[d.pixels[plane]:], p.Stride
}

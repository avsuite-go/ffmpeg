// Microsoft Video 1 encoder
// Copyright (c) 2009 Konstantin Shishkov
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

// Ported to Go from libavcodec/msvideo1enc.c in FFmpeg 9.1.

package msvideo1

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/elbg"
	"github.com/avsuite-go/ffmpeg/internal/lfg"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "msvideo1", LongName: "Microsoft Video-1", Options: []string{"keyint_min"}},
		picture.Formats(avutil.PixelFormatRGB555LE), openCoder)
}

const (
	blockPixels = picture.BlockSize * picture.BlockSize
	components  = 3 // The number of values in a color: red, green and blue.
)

// colors has some colors. Each value has 5 bits.
type colors []int32

// code returns a color with 15 bits.
//
// Parameters:
//   - i: the index of the color.
func (c colors) code(i int) uint16 {
	c = c[components*i:][:components]
	return uint16(c[0]<<10 | c[1]<<5 | c[2])
}

// pixels has the colors of a block. The first row is the lowest one.
type pixels [blockPixels * components]int32

// difference returns the sum of the squared differences between two blocks.
//
// Parameters:
//   - other: the other block.
func (p *pixels) difference(other *pixels) (sum int32) {
	for i, v := range p {
		d := v - other[i]
		sum += d * d
	}
	return sum
}

// coder makes Microsoft Video 1 packets. It compares four methods for each block: no change, one color, two colors, and two colors
// for each quarter of the block.
type coder struct {
	keyDistance int
	sinceKey    int
	previous    []pixels // The blocks of the last picture that a decoder shows.
	one, two    *elbg.Codebook
	data        []byte
	skips       int // The number of blocks before the current block that do not change.
}

// openCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	e.Parameters.BitsPerCodedSample = 16
	if frames.Width%picture.BlockSize != 0 || frames.Height%picture.BlockSize != 0 {
		return e, picture.Unsupported("size that is not a multiple of 4")
	}
	random := lfg.New(1)
	c := &coder{
		keyDistance: options.Int("keyint_min", 25, math.MinInt32, math.MaxInt32),
		previous:    make([]pixels, frames.Width*frames.Height/blockPixels),
		one:         elbg.New(1, components, &random), two: elbg.New(2, components, &random),
	}
	c.sinceKey = c.keyDistance
	e.New = func() picture.Coder { return c }
	return e, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	isKey, hasSkips := c.sinceKey >= c.keyDistance, false
	c.data = out.Data
	samples, stride := avutil.View[uint16](f.Data[0]), f.Linesize[0]/2
	previous := c.previous
	for y := f.Height - picture.BlockSize; y >= 0; y -= picture.BlockSize {
		for x := 0; x < f.Width; x += picture.BlockSize {
			var block pixels
			for i := range blockPixels {
				at := position(i)
				v := samples[(y+at/picture.BlockSize)*stride+x+at%picture.BlockSize]
				for k := range components {
					block[components*i+k] = int32(v >> (10 - 5*k) & 0x1F)
				}
			}
			if !c.addBlock(&block, &previous[0], isKey) {
				hasSkips = true
			}
			previous = previous[1:]
		}
	}
	c.addSkips()
	out.Data = append(c.data, 0, 0)
	c.sinceKey++
	if !hasSkips || isKey {
		c.sinceKey = 0
	}
	out.Dependent = hasSkips && !isKey
	return nil
}

// addSkips writes the instruction for the blocks that do not change.
func (c *coder) addSkips() {
	if c.skips > 0 {
		c.data = binary.LittleEndian.AppendUint16(c.data, uint16(c.skips|skipBlocks))
		c.skips = 0
	}
}

// addBlock writes the best instruction for a block. The result is false if the block does not change.
//
// Parameters:
//   - block: the block.
//   - previous: the block that the decoder shows. The function changes it.
//   - isKey: the packet must have all blocks.
func (c *coder) addBlock(block, previous *pixels, isKey bool) bool {
	const quality = 24 // A larger number makes smaller packets with larger errors.
	best := int32(math.MaxInt32)
	if !isKey {
		best = block.difference(previous) / quality
	}
	var result pixels
	var code [2 + 16]byte
	size := 0
	// try makes the candidate the best one if the sum of its error and its number of bytes is the smallest one.
	try := func(candidate *pixels, bytes int32) bool {
		if score := block.difference(candidate)/quality + bytes; score < best {
			best, result, size = score, *candidate, int(bytes)
			return true
		}
		return false
	}
	var candidate pixels
	if color := c.findOne(block, &candidate); try(&candidate, 2) {
		binary.LittleEndian.PutUint16(code[:], color|highBit)
	}
	if flags, both := c.findTwo(block, &candidate); try(&candidate, 6) {
		putCode(code[:], flags, both[:])
	}
	if flags, all := c.findEight(block, &candidate); try(&candidate, 18) {
		all[0] |= highBit
		putCode(code[:], flags, all[:])
	}
	if size == 0 {
		if c.skips++; c.skips == mostSkips {
			c.addSkips()
		}
		return false
	}
	c.addSkips()
	c.data = append(c.data, code[:size]...)
	*previous = result
	return true
}

// putCode writes an instruction with more than one color.
//
// Parameters:
//   - dst: the memory for the instruction.
//   - flags: a flag for each pixel.
//   - list: the colors.
func putCode(dst []byte, flags uint16, list []uint16) {
	binary.LittleEndian.PutUint16(dst, flags)
	for i, color := range list {
		binary.LittleEndian.PutUint16(dst[2+2*i:], color)
	}
}

// findOne finds the best single color for a block, and returns it.
//
// Parameters:
//   - block: the block.
//   - result: receives the block that the decoder makes.
func (c *coder) findOne(block, result *pixels) uint16 {
	c.one.Find(block[:], 1)
	color := colors(c.one.Entries)
	if color[0] == 1 { // The code would be the instruction that skips blocks.
		color[0] = 0
	}
	for i := range blockPixels {
		copy(result[components*i:], color)
	}
	return color.code(0)
}

// findTwo finds the best two colors for a block. It returns the flags and the colors.
//
// Parameters: refer to [coder.findOne].
func (c *coder) findTwo(block, result *pixels) (flags uint16, list [2]uint16) {
	c.two.Find(block[:], 1)
	both, first := c.sortTwo(blockPixels - 1)
	for i := range blockPixels {
		index := c.two.Nearest[i] ^ first
		copy(result[components*i:], both[components*index:][:components])
		flags |= uint16(index^1) << i
	}
	return flags, [2]uint16{both.code(0), both.code(1)}
}

// findEight finds the best two colors for each quarter of a block. It returns the flags and the colors.
//
// Parameters: refer to [coder.findOne].
func (c *coder) findEight(block, result *pixels) (flags uint16, list [8]uint16) {
	const quarterPixels = blockPixels / 4
	for quarter := range 4 {
		var positions [quarterPixels]int // The indexes of the pixels in the block.
		var part [quarterPixels * components]int32
		for i := range positions {
			positions[i] = quarter&1*2 + i&1 + (quarter&2+i>>1)*picture.BlockSize
			copy(part[components*i:], block[components*positions[i]:][:components])
		}
		c.two.Find(part[:], 1)
		both, first := colors(c.two.Entries), int32(0)
		if quarter == 3 {
			both, first = c.sortTwo(quarterPixels - 1)
		}
		for i, at := range positions {
			index := c.two.Nearest[i] ^ first
			copy(result[components*at:], both[components*index:][:components])
			flags |= uint16(index^1) << at
		}
		list[2*quarter], list[2*quarter+1] = both.code(0), both.code(1)
	}
	return flags, list
}

// sortTwo puts the last two colors in the order in which the flag of a pixel is zero. The highest bit of the flags must be zero.
//
// Parameters:
//   - last: the index of the pixel.
//
// The result is the colors, and the number to combine with the index of each pixel by an exclusive-or operation.
func (c *coder) sortTwo(last int) (both colors, first int32) {
	both = colors(c.two.Entries)
	if c.two.Nearest[last] == 1 {
		return both, 0
	}
	return colors{both[3], both[4], both[5], both[0], both[1], both[2]}, 1
}

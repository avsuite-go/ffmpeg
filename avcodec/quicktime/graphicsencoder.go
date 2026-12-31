// QuickTime Graphics (SMC) encoder
// Copyright (c) 2021 The FFmpeg project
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

// Ported to Go from libavcodec/smcenc.c in FFmpeg 9.1.

package quicktime

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "smc", LongName: "QuickTime Graphics (SMC)", Options: []string{"g"}},
		picture.Formats(avutil.PixelFormatPAL8), openGraphicsCoder)
}

// palettes has the last groups of 2, 4 or 8 colors.
type palettes struct {
	size    int // The number of colors in a group.
	bits    int // The number of bits in the index of a color.
	code    byte
	next    byte // The index for the next new group.
	entries [256][8]byte
}

// find returns the index of the first group that has all colors.
//
// Parameters:
//   - colors: the colors.
func (p *palettes) find(colors []byte) (index int, found bool) {
	var needed [256]bool
	for _, color := range colors {
		needed[color] = true
	}
	count := 0
	for _, isNeeded := range needed {
		if isNeeded {
			count++
		}
	}
	index = slices.IndexFunc(p.entries[:], func(entry [8]byte) bool {
		equal := 0
		for i, color := range entry[:p.size] {
			if needed[color] && !slices.Contains(entry[:i], color) {
				equal++
			}
		}
		return equal == count
	})
	return index, index >= 0
}

// smallBlock has the pixels of a block. A block at the edge of a picture can be smaller than the others.
type smallBlock[T picture.Value] struct {
	pixels        picture.Block[T] // The pixels that are not in the picture are zero.
	width, height int
}

// load reads a block.
//
// Parameters:
//   - src: the picture.
//   - at: the position of the block. The field stride is that of src.
//   - height: the height of the picture.
func (b *smallBlock[T]) load(src []T, at *cursor, height int) {
	*b = smallBlock[T]{width: min(picture.BlockSize, at.width-at.column), height: min(picture.BlockSize, height-at.row/at.stride)}
	for y := range b.height {
		copy(b.pixels[y*picture.BlockSize:][:b.width], src[at.at()+y*at.stride:])
	}
}

// contains tells if a position in the block is in the picture.
//
// Parameters:
//   - i: the index of the pixel.
func (b *smallBlock[T]) contains(i int) bool {
	return i%picture.BlockSize < b.width && i/picture.BlockSize < b.height
}

// graphicsCoder makes QuickTime Graphics packets. A packet has all pixels without loss.
type graphicsCoder struct {
	keyDistance int
	sinceKey    int
	previous    *avutil.Frame
	blocks      []smallBlock[byte]
	last        []smallBlock[byte] // The blocks of the previous picture, or nothing if the packet must be independent.
	columns     int
	groups      [3]palettes // For 2, 4 and 8 colors.

	// The different colors of a block. The entries after the number of colors keep their old values, and FFmpeg uses one or more of
	// them if a group has more colors than the block.
	colors, nextColors [blockPixels]byte
	data               []byte
}

const blockPixels = picture.BlockSize * picture.BlockSize

// openGraphicsCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openGraphicsCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	e.Parameters.BitsPerCodedSample = 8
	c := &graphicsCoder{keyDistance: options.Int("g", 12, math.MinInt32, math.MaxInt32), columns: (frames.Width + 3) / 4}
	for i, code := range [...]byte{twoColors, fourColors, eightColors} {
		c.groups[i] = palettes{size: 2 << i, bits: 1 + i, code: code}
	}
	e.New = func() picture.Coder { return c }
	return e, options.Err()
}

// These are the kinds of an instruction. The low bits are the number of blocks minus one.
const (
	keepBlocks   = 0x00
	copyBlocks   = 0x20 // The blocks are equal to the block before them.
	oneColor     = 0x60
	twoColors    = 0x80
	fourColors   = 0xA0
	eightColors  = 0xC0
	allColors    = 0xE0 // The pixels have no compression.
	isLong       = 0x10 // The number of blocks is in the next byte.
	usesOldGroup = 0x10
)

// These are the largest numbers of blocks in one instruction.
const (
	mostBlocks     = 256
	mostShort      = 16
	mostCompressed = 16 // This is for blocks with more than one color.
)

// EncodePicture implements [picture.Coder].
func (c *graphicsCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	c.blocks, c.last = c.last, c.blocks
	if c.sinceKey == 0 {
		c.last = c.last[:0]
	}
	out.Dependent = c.sinceKey > 0
	if c.sinceKey++; c.keyDistance == 0 || c.sinceKey%c.keyDistance == 0 {
		c.sinceKey = 0
	}
	out.SideData.Set(avcodec.SidePalette, bytes.Clone(avutil.Bytes(picture.Palette(f)[:256])))
	at := newCursor(f.Width, f.Height)
	at.stride = f.Linesize[0]
	c.blocks = slices.Grow(c.blocks[:0], at.left)[:at.left]
	for i := range c.blocks {
		c.blocks[i].load(f.Data[0], &at, f.Height)
		at.skip(1)
	}
	for i := range c.groups {
		c.groups[i].next = 0
	}
	c.data = append(out.Data, make([]byte, 4)...)
	for i := 0; i < len(c.blocks); {
		i += c.addBlocks(i)
	}
	out.Data = c.data
	binary.BigEndian.PutUint32(out.Data, uint32(len(out.Data)))
	return nil
}

// addBlocks writes one instruction, and returns the number of its blocks.
//
// Parameters:
//   - first: the index of the first block.
func (c *graphicsCoder) addBlocks(first int) int {
	same := 0 // The number of blocks that are the same as in the previous picture.
	for i := first; i < len(c.last) && same < mostBlocks && c.blocks[i] == c.last[i]; i++ {
		same++
	}
	repeated := c.countRepeated(first)
	similar, count := c.countSimilar(first)

	const mostColors = 8
	size := similar
	if count > mostColors {
		size = 0
	}
	switch {
	case same > 0 && same >= max(size, repeated+1):
		c.addSize(keepBlocks, same)
		return same
	case repeated > 0 && repeated >= max(size, same):
		c.addSize(copyBlocks, repeated)
		return repeated
	}
	blocks := c.blocks[first:][:similar]
	switch {
	case count == 1:
		c.addSize(oneColor, similar)
		c.data = append(c.data, blocks[0].pixels[0])
	case count > mostColors:
		c.data = append(c.data, allColors|byte(similar-1))
		for _, b := range blocks {
			c.data = append(c.data, b.pixels[:]...)
		}
	default:
		c.addIndexes(blocks, count)
	}
	return similar
}

// countRepeated returns the number of blocks that are equal to the block before them.
//
// Parameters:
//   - first: the index of the first block.
func (c *graphicsCoder) countRepeated(first int) (count int) {
	if first == 0 {
		return 0
	}
	previous := &c.blocks[first-1]
	if first%c.columns == 0 && previous.width < picture.BlockSize {
		return 0 // Decoders do not agree about the position of the previous block.
	}
	for _, b := range c.blocks[first:min(first+mostBlocks, len(c.blocks))] {
		for i, v := range b.pixels {
			if b.contains(i) && v != previous.pixels[i] {
				return count
			}
		}
		count++
	}
	return count
}

// countSimilar returns the number of blocks that have the same colors, and the number of these colors. It puts the colors in the
// field colors.
//
// Parameters:
//   - first: the index of the first block.
func (c *graphicsCoder) countSimilar(first int) (blocks, colors int) {
	for i := range c.blocks[first:min(first+mostBlocks, len(c.blocks))] {
		n := c.findColors(&c.blocks[first+i])
		if blocks == 0 {
			c.colors, colors = c.nextColors, n
		} else if n != colors || !bytes.Equal(c.colors[:n], c.nextColors[:n]) {
			break
		}
		if blocks++; colors > 1 && blocks >= mostCompressed {
			break
		}
	}
	return blocks, colors
}

// findColors puts the different colors of a block in the field nextColors, and returns their number.
//
// Parameters:
//   - b: the block.
func (c *graphicsCoder) findColors(b *smallBlock[byte]) (count int) {
	var values [blockPixels]byte
	n := 0
	for i, v := range b.pixels {
		if b.contains(i) {
			values[n] = v
			n++
		}
	}
	slices.Sort(values[:n])
	return copy(c.nextColors[:], slices.Compact(values[:n]))
}

// addSize writes an instruction for a number of blocks.
//
// Parameters:
//   - code: the kind of the instruction.
//   - count: the number of blocks.
func (c *graphicsCoder) addSize(code byte, count int) {
	if count > mostShort {
		c.data = append(c.data, code|isLong, byte(count-1))
	} else {
		c.data = append(c.data, code|byte(count-1))
	}
}

// addIndexes writes blocks with 2 to 8 colors.
//
// Parameters:
//   - blocks: the blocks.
//   - count: the number of colors.
func (c *graphicsCoder) addIndexes(blocks []smallBlock[byte], count int) {
	group := &c.groups[0]
	for group.size < count {
		group = &c.groups[(group.bits)]
	}
	colors := c.colors[:group.size]
	index, found := group.find(colors)
	if found {
		c.data = append(c.data, group.code|usesOldGroup|byte(len(blocks)-1), byte(index))
	} else {
		index = int(group.next)
		group.next++
		copy(group.entries[index][:], colors)
		c.data = append(append(c.data, group.code|byte(len(blocks)-1)), colors...)
	}
	entry := group.entries[index][:group.size]
	for _, b := range blocks {
		flags := uint64(0)
		for i, v := range b.pixels {
			flags <<= group.bits
			if b.contains(i) {
				flags |= uint64(max(slices.Index(entry, v), 0))
			}
		}
		switch group.size {
		case 2:
			c.data = binary.BigEndian.AppendUint16(c.data, uint16(flags))
		case 4:
			c.data = binary.BigEndian.AppendUint32(c.data, uint32(flags))
		default:
			c.data = appendOctets(c.data, flags)
		}
	}
}

// appendOctets writes 16 indexes with three bits. It is the opposite of [readOctets].
//
// Parameters:
//   - dst: the function adds the result to it.
//   - flags: the indexes.
func appendOctets(dst []byte, flags uint64) []byte {
	for i := range 3 {
		dst = binary.BigEndian.AppendUint16(dst, uint16(flags>>(32-12*i)&0xFFF0|flags>>(8-4*i)&15))
	}
	return dst
}

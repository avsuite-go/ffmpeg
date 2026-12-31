// Flash Screen Video encoders
// Copyright (c) 2004 Alex Beregszaszi
// Copyright (c) 2006 Benjamin Larsson
// Copyright (c) 2009 Joshua Warner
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

// Ported to Go from libavcodec/flashsvenc.c libavcodec/flashsv2enc.c in FFmpeg 9.1.

package screen

import (
	"bytes"
	"encoding/binary"
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

func init() {
	support := picture.Formats(avutil.PixelFormatBGR24)
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "flashsv", LongName: "Flash Screen Video", Options: []string{"compression_level", "g"},
	}, support, openFlashCoder)
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "flashsv2", LongName: "Flash Screen Video Version 2", Options: []string{"compression_level", "g", "q", "global_quality"},
	}, support, openSecondFlashCoder)
}

const (
	flashBlockSize = 64   // The width and the height of a block.
	flashLargest   = 4095 // The largest width and height of a picture.
)

// flashEncoder has the parts that the encoders for the two versions have in common.
type flashEncoder struct {
	packer      *deflate.Packer
	keyDistance int // The largest number of packets from one independent packet to the next, or zero if there is only one.
	sinceKey    int // The number of packets since the last independent packet, or -1 at the start.
	pixels      []byte
}

// newFlashEncoder makes the common part.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
//   - level: the compression level.
//   - room: the size of the memory that FFmpeg has for a compressed block.
func newFlashEncoder(frames *avcodec.Parameters, options *avutil.Options, level, room int) (flashEncoder, error) {
	e := flashEncoder{
		packer: deflate.NewPacker(level, room), keyDistance: options.Int("g", 12, math.MinInt32, math.MaxInt32), sinceKey: -1,
	}
	if frames.Width > flashLargest || frames.Height > flashLargest {
		return e, picture.Unsupported("size of the picture. The largest width and height are 4095")
	}
	return e, options.Err()
}

// needsKey tells if the next packet must be independent, and counts the packet.
func (e *flashEncoder) needsKey() bool {
	isFirst := e.sinceKey < 0
	e.sinceKey++
	if isFirst || e.keyDistance > 0 && e.sinceKey >= e.keyDistance {
		e.sinceKey = 0
		return true
	}
	return false
}

// appendHeader adds the size of the blocks and of the picture to a packet.
//
// Parameters:
//   - out: the packet.
//   - f: the frame.
func (e *flashEncoder) appendHeader(out []byte, f *avutil.Frame) []byte {
	const size = flashBlockSize/16 - 1
	out = binary.BigEndian.AppendUint16(out, uint16(size<<12|f.Width))
	return binary.BigEndian.AppendUint16(out, uint16(size<<12|f.Height))
}

// eachFlashBlock calls a function for each block, from the lowest row of blocks to the highest one.
//
// Parameters:
//   - f: the frame.
//   - visit: the function. The position of the block is that of [flippedRow].
func eachFlashBlock(f *avutil.Frame, visit func(b flashBlock)) {
	index := 0
	for y := 0; y < f.Height; y += flashBlockSize {
		for x := 0; x < f.Width; x += flashBlockSize {
			visit(flashBlock{index: index, x: x, y: y, width: min(flashBlockSize, f.Width-x), height: min(flashBlockSize, f.Height-y)})
			index++
		}
	}
}

// row returns the pixels of one row of a block.
//
// Parameters:
//   - f: the frame.
//   - y: the number of the row in the block.
func (b *flashBlock) row(f *avutil.Frame, y int) []byte {
	return flippedRow(f, 3*b.x, b.y+y, 3*b.width)
}

// firstFlashCoder makes packets of the first version. A packet contains the blocks that are not the same as in the previous picture.
type firstFlashCoder struct {
	flashEncoder
	previous *avutil.Frame
}

// openFlashCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openFlashCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const room = 3*flashBlockSize*flashBlockSize + 12
	_, level := deflate.ReadLevel(options)
	base, err := newFlashEncoder(frames, options, level, room)
	c := &firstFlashCoder{flashEncoder: base}
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, err
}

// EncodePicture implements [picture.Coder].
func (c *firstFlashCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	isKey := c.needsKey()
	data := c.appendHeader(out.Data, f)
	eachFlashBlock(f, func(b flashBlock) {
		changes := isKey
		c.pixels = c.pixels[:0]
		for y := range b.height {
			row := b.row(f, y)
			c.pixels = append(c.pixels, row...)
			changes = changes || !bytes.Equal(row, b.row(c.previous, y))
		}
		start := len(data)
		data = append(data, 0, 0)
		if changes {
			data = c.packer.Append(data, c.pixels)
			binary.BigEndian.PutUint16(data[start:], uint16(len(data)-start-2))
		} else {
			out.Dependent = true
		}
	})
	if !out.Dependent {
		c.sinceKey = 0 // All blocks are in the packet. Thus it is independent.
	}
	out.Data = data
	c.Close()
	c.previous = f.Share()
	return nil
}

// Close implements [avcodec.Closer].
func (c *firstFlashCoder) Close() {
	if c.previous != nil {
		c.previous.Release()
		c.previous = nil
	}
}

// secondFlashCoder makes packets of the second version. A packet contains the rows of a block that are not the same as in the last
// independent picture. The compression can continue after the data of this block.
type secondFlashCoder struct {
	flashEncoder
	hasColors     bool          // Pixels with a color that is near a color of the palette have one byte, and the others have two.
	previous, key *avutil.Frame // The previous picture, and the last independent picture.
	keyData       [][]byte      // The data of all blocks of the independent picture before the compression.
	continued     []byte        // The compressed data of a block if the compression continues after a different block.
}

// openSecondFlashCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openSecondFlashCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const best, smallest, room = 9, 16, 6 * flashBlockSize * flashBlockSize
	level := options.Int("compression_level", best, -1, best)
	if level < 0 {
		level = best
	}
	hasColors := avcodec.ReadQuality(options) == 0
	base, err := newFlashEncoder(frames, options, level, room)
	c := &secondFlashCoder{flashEncoder: base, hasColors: hasColors}
	if err == nil && (frames.Width < smallest || frames.Height < smallest) {
		err = picture.Unsupported("size of the picture. The smallest width and height are 16")
	}
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, err
}

// These are the bits of the first byte of a block.
const (
	flashContinues = 1 << 0 // The compression continues after the data of the independent picture.
	flashPart      = 1 << 2 // The block has only some rows.
	flashColors    = 1 << 4 // The block uses the palette.
)

// EncodePicture implements [picture.Coder].
func (c *secondFlashCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	isKey := c.needsKey()
	out.Dependent = !isKey
	if isKey {
		c.keyData = c.keyData[:0]
	}
	data := append(c.appendHeader(out.Data, f), 0)
	eachFlashBlock(f, func(b flashBlock) {
		first, count := 0, b.height
		if !isKey {
			first, count = c.findRows(f, &b)
		}
		start := len(data)
		data = append(data, 0, 0)
		if count < 0 {
			return
		}
		flags := byte(0)
		if c.hasColors {
			flags = flashColors
		}
		data = append(data, flags)
		if count != b.height {
			data[start+2] |= flashPart
			data = append(data, byte(first), byte(count))
		}
		part := c.addPixels(f, &b, first, count)
		if count > 0 {
			packed := len(data)
			data = c.packer.Append(data, part)
			if !isKey && c.continues(b.index, part, len(data)-packed) {
				data[start+2] |= flashContinues
				data = append(data[:packed], c.continued...)
			}
		}
		binary.BigEndian.PutUint16(data[start:], uint16(len(data)-start-2))
		if isKey {
			c.keyData = append(c.keyData, bytes.Clone(c.pixels))
		}
	})
	out.Data = data
	c.release(&c.previous)
	c.previous = f.Share()
	if isKey {
		c.release(&c.key)
		c.key = f.Share()
	}
	return nil
}

// findRows returns the rows of a block that are not the same as in the last independent picture. The number of rows is negative if
// the block is the same as in the previous picture.
//
// Parameters:
//   - f: the frame.
//   - b: the block.
func (c *secondFlashCoder) findRows(f *avutil.Frame, b *flashBlock) (first, count int) {
	changes := false
	for y := range b.height {
		row := b.row(f, y)
		changes = changes || !bytes.Equal(row, b.row(c.previous, y))
		if !bytes.Equal(row, b.row(c.key, y)) {
			if count == 0 {
				first = y
			}
			count = y + 1 - first
		}
	}
	if !changes {
		return 0, -1
	}
	return first, count
}

// addPixels converts all pixels of a block, and returns the data of some rows.
//
// Parameters:
//   - f: the frame.
//   - b: the block.
//   - first, count: the rows.
func (c *secondFlashCoder) addPixels(f *avutil.Frame, b *flashBlock, first, count int) []byte {
	c.pixels = c.pixels[:0]
	start, end := 0, 0
	for y := range b.height {
		if y == first {
			start = len(c.pixels)
		}
		if row := b.row(f, y); c.hasColors {
			c.pixels = appendFlashColors(c.pixels, row)
		} else {
			c.pixels = append(c.pixels, row...)
		}
		if y == first+count-1 {
			end = len(c.pixels)
		}
	}
	return c.pixels[start:max(start, end)]
}

// continues compresses data after the data of the independent picture. The result is true if this gives fewer bytes.
//
// Parameters:
//   - index: the number of the block.
//   - part: the data.
//   - size: the number of bytes of the usual compression.
func (c *secondFlashCoder) continues(index int, part []byte, size int) bool {
	c.packer.Out = c.continued[:0]
	c.packer.Sync(c.keyData[index])
	c.continued = c.packer.Append(c.packer.Out[:0], part)
	return len(c.continued) < size
}

// release removes a reference to a frame.
//
// Parameters:
//   - f: the reference.
func (c *secondFlashCoder) release(f **avutil.Frame) {
	if *f != nil {
		(*f).Release()
		*f = nil
	}
}

// Close implements [avcodec.Closer].
func (c *secondFlashCoder) Close() {
	c.release(&c.previous)
	c.release(&c.key)
}

// appendFlashColors converts pixels to the numbers of the palette, or to 15 bits if there is no similar color.
//
// Parameters:
//   - dst: the function adds the result to it.
//   - row: the pixels, with three bytes each.
func appendFlashColors(dst, row []byte) []byte {
	const tolerance, highBits = 15, 0xF8F8F8
	colors := nearestFlashColors()
	for ; len(row) >= 3; row = row[3:] {
		color := uint32(row[0]) | uint32(row[1])<<8 | uint32(row[2])<<16
		short := color>>3&0x1F | color>>6&0x3E0 | color>>9&0x7C00
		index := colors[short]
		if tolerance+flashDistance(color, color&highBits) >= flashDistance(color, flashPalette[index]) {
			dst = append(dst, index)
		} else {
			dst = append(dst, 0x80|byte(short>>8), byte(short))
		}
	}
	return dst
}

// nearestFlashColors returns a table with the nearest color of the palette for each color with 15 bits.
var nearestFlashColors = sync.OnceValue(func() *[1 << 15]uint8 {
	const middle = 4 * 0x010101
	table := new([1 << 15]uint8)
	for short := range uint32(len(table)) {
		color := short&0x1F<<3 | short&0x3E0<<6 | short&0x7C00<<9 | middle
		best := int32(math.MaxInt32)
		for i, candidate := range flashPalette {
			if distance := flashDistance(candidate, color); distance < best {
				best, table[short] = distance, uint8(i)
			}
		}
	}
	return table
})

// flashDistance returns a number that tells how different two colors are.
//
// Parameters:
//   - a, b: the colors.
func flashDistance(a, b uint32) int32 {
	sum, total := int32(0), int32(0)
	for shift := 0; shift < 24; shift += 8 {
		difference := int32(a>>shift&0xFF) - int32(b>>shift&0xFF)
		sum += difference
		total += max(difference, -difference)
	}
	return total + max(sum, -sum)
}

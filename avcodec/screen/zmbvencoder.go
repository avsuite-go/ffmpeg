// Zip Motion Blocks Video (ZMBV) encoder
// Copyright (c) 2006 Konstantin Shishkov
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

// Ported to Go from libavcodec/zmbvenc.c in FFmpeg 9.1.

package screen

import (
	"crypto/subtle"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "zmbv", LongName: "Zip Motion Blocks Video", Options: []string{"compression_level", "keyint_min", "me_range"},
	}, picture.Formats(avutil.PixelFormatPAL8, avutil.PixelFormatRGB555LE, avutil.PixelFormatRGB565LE, avutil.PixelFormatBGR0), openZMBVCoder)
}

const zmbvBlock = 16 // The width and the height of a block.

// zmbvCoder makes ZMBV packets. It finds for each block a similar area in the previous picture and compresses the bits that change.
type zmbvCoder struct {
	packer      *deflate.Packer
	format      byte // The number of the pixel format in the stream.
	size        int  // The number of bytes in a pixel.
	keyDistance int
	number      int // The number of packets since the last independent packet.
	before      int // The largest vector to the left and to the top.
	after       int // The largest vector to the right and to the bottom.

	previous       []byte // The previous picture with a black border.
	origin, stride int    // The position of its first pixel, and the distance between two rows.

	palette *[256]uint32
	colors  [768]byte // The palette, with a red, a green and a blue value for each color.
	work    []byte    // The data before the compression.
	scores  []int32   // The approximate size of the information if a byte value is in a block some times.
}

// openZMBVCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openZMBVCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const best, headerSpace, usualRange, longestBefore, longestAfter = 9, 1024, 8, 64, 63
	e := picture.Encoding{Parameters: *frames, Threads: 1}
	c := &zmbvCoder{before: usualRange, after: usualRange, keyDistance: options.Int("keyint_min", 25, math.MinInt32, math.MaxInt32)}
	switch frames.PixelFormat {
	case avutil.PixelFormatPAL8:
		c.format, c.size = 4, 1
	case avutil.PixelFormatRGB555LE:
		c.format, c.size = 5, 2
	case avutil.PixelFormatRGB565LE:
		c.format, c.size = 6, 2
	default:
		c.format, c.size = 8, 4
	}
	if distance := options.Int("me_range", 0, math.MinInt32, math.MaxInt32); distance > 0 {
		c.before, c.after = min(distance, longestBefore), min(distance, longestAfter)
	}
	level := options.Int("compression_level", best, math.MinInt32, best)
	if level < 0 {
		level = best
	}
	width, height := frames.Width, frames.Height
	blocks := (width + zmbvBlock - 1) / zmbvBlock * ((height + zmbvBlock - 1) / zmbvBlock)
	room := width*c.size*height + headerSpace + 2*blocks + 4
	c.packer = deflate.NewPacker(level, room+(room+7)>>3+(room+63)>>6+11)

	c.stride = (c.before + width + c.after) * c.size
	c.origin = c.before*c.stride + c.before*c.size
	c.previous = make([]byte, (c.before+height+c.after)*c.stride)
	count := zmbvBlock * zmbvBlock * c.size
	c.scores = make([]int32, count+1)
	for i := 1; i <= count; i++ {
		c.scores[i] = int32(float64(-i) * math.Log2(float64(i)/float64(count)) * 256)
	}
	e.New = func() picture.Coder { return c }
	return e, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *zmbvCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	out.Dependent = c.number > 0
	if c.number++; c.number == c.keyDistance {
		c.number = 0
	}
	flags := byte(0)
	c.work = c.work[:0]
	if f.PixelFormat == avutil.PixelFormatPAL8 && c.addPalette((*[256]uint32)(picture.Palette(f)), out.Dependent) {
		flags = changesPalette
	}
	if out.Dependent {
		c.addBlocks(f)
		out.Data = append(out.Data, flags)
	} else {
		c.work = picture.AppendRows(c.work, f, f.Width*c.size, f.Width*c.size, false)
		c.packer.Reset()
		out.Data = append(out.Data, independent, 0, 1, 1, c.format, zmbvBlock, zmbvBlock) // The version is 0.1.
	}
	for y := range f.Height {
		copy(c.previous[c.origin+y*c.stride:], picture.Row(f, 0, y)[:f.Width*c.size])
	}
	c.packer.Out = out.Data
	c.packer.Sync(c.work)
	out.Data = c.packer.Out
	return nil
}

// addPalette adds the palette to the data. The result is false if the data does not contain it.
//
// Parameters:
//   - palette: the palette.
//   - isDependent: the data has only the bits that change, and only if the palette is not the same as before.
func (c *zmbvCoder) addPalette(palette *[256]uint32, isDependent bool) bool {
	if isDependent && c.palette != nil && *palette == *c.palette {
		return false
	}
	last := c.colors
	saved := *palette
	c.palette = &saved
	for i, color := range palette {
		c.colors[3*i], c.colors[3*i+1], c.colors[3*i+2] = byte(color>>16), byte(color>>8), byte(color)
	}
	c.work = append(c.work, c.colors[:]...)
	if isDependent {
		subtle.XORBytes(c.work, c.work, last[:])
	}
	return true
}

// zmbvArea is a block, or an area in the previous picture.
type zmbvArea struct {
	data   []byte // It starts at the first pixel of the area.
	stride int
}

// addBlocks adds the vectors of all blocks, and the bits that change, to the data.
//
// Parameters:
//   - f: the frame.
func (c *zmbvCoder) addBlocks(f *avutil.Frame) {
	columns, rows := (f.Width+zmbvBlock-1)/zmbvBlock, (f.Height+zmbvBlock-1)/zmbvBlock
	vector := len(c.work)
	c.work = append(c.work, make([]byte, (2*columns*rows+3)&^3)...)
	var dx, dy int
	for y := 0; y < f.Height; y += zmbvBlock {
		height := min(zmbvBlock, f.Height-y)
		for x := 0; x < f.Width; x += zmbvBlock {
			width := min(zmbvBlock, f.Width-x) * c.size
			block := zmbvArea{f.Data[0][y*f.Linesize[0]+x*c.size:], f.Linesize[0]}
			at := c.origin + y*c.stride + x*c.size
			var changes bool
			dx, dy, changes = c.findVector(block, at, width, height, dx, dy)
			c.work[vector], c.work[vector+1] = byte(2*dx), byte(2*dy)
			if changes {
				c.work[vector] |= 1
				old := c.area(at, dx, dy)
				for i := range height {
					n := len(c.work)
					c.work = append(c.work, block.data[i*block.stride:][:width]...)
					subtle.XORBytes(c.work[n:], c.work[n:], old.data[i*old.stride:][:width])
				}
			}
			vector += 2
		}
	}
}

// area returns an area of the previous picture.
//
// Parameters:
//   - at: the position of the block.
//   - dx, dy: the vector from the block to the area.
func (c *zmbvCoder) area(at, dx, dy int) zmbvArea {
	return zmbvArea{c.previous[at+dy*c.stride+dx*c.size:], c.stride}
}

// findVector finds the most similar area in the previous picture.
//
// Parameters:
//   - block: the block.
//   - at: the position of the block in the previous picture.
//   - width, height: the size of the block. The width is in bytes.
//   - lastX, lastY: the vector of the block before.
//
// The result is the vector, and false if the area is equal to the block.
func (c *zmbvCoder) findVector(block zmbvArea, at, width, height, lastX, lastY int) (dx, dy int, changes bool) {
	best := c.compare(block, c.area(at, 0, 0), width, height)
	try := func(x, y int) {
		if score := c.compare(block, c.area(at, x, y), width, height); score.score < best.score {
			dx, dy, best = x, y, score
		}
	}
	if best.score != 0 && (lastX != 0 || lastY != 0) {
		try(lastX, lastY)
	}
	for y := -c.before; y <= c.after; y++ {
		for x := -c.before; x <= c.after; x++ {
			if best.score == 0 {
				return dx, dy, best.changes
			}
			if (x != 0 || y != 0) && (x != lastX || y != lastY) {
				try(x, y)
			}
		}
	}
	return dx, dy, best.changes
}

// zmbvScore is the result of a comparison.
type zmbvScore struct {
	score   int32 // The approximate size of the bits that change. It is also zero if all bytes change in the same way.
	changes bool  // The areas are not equal.
}

// compare compares a block with an area of the previous picture.
//
// Parameters:
//   - block, area: the block and the area.
//   - width, height: their size. The width is in bytes.
func (c *zmbvCoder) compare(block, area zmbvArea, width, height int) (result zmbvScore) {
	var counts [256]uint16
	for y := range height {
		a, b := block.data[y*block.stride:][:width], area.data[y*area.stride:][:width]
		for i, v := range a {
			counts[v^b[i]]++
		}
	}
	if int(counts[0]) == width*height {
		return result
	}
	result.changes = true
	for _, n := range counts {
		result.score += c.scores[n]
	}
	return result
}

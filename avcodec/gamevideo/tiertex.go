// Tiertex SEQ video decoder
// Copyright (c) 2006 Gregory Montoir (cyx@users.sourceforge.net)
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

// Ported to Go from libavcodec/tiertexseqv.c in FFmpeg 9.1.

package gamevideo

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the sizes in a video of [tiertex].
const (
	tiertexWidth  = 256
	tiertexHeight = 128
	tiertexBlock  = 8 // The number of rows and columns in a block.
)

// tiertex decodes the videos of the game "Flashback".
type tiertex struct{ screen }

func init() {
	register("tiertexseqvideo", "tiertexseqvideo", "Tiertex Limited SEQ video", tiertexWidth, tiertexHeight,
		func(stream *avcodec.Parameters) (picture.Reader, error) { return &tiertex{newScreen(stream)}, nil })
}

// ReadPicture implements [picture.Reader].
func (d *tiertex) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		hasPalette = 1
		hasBlocks  = 2
		typesSize  = tiertexWidth * tiertexHeight / (tiertexBlock * tiertexBlock) / 4
		packed     = 1
		plain      = 2
		change     = 3
	)
	r := bitio.NewBytes(packet.Data)
	flags := r.Byte()
	if flags&hasPalette != 0 {
		if r.Left() < 3*len(d.palette) {
			return nil, picture.Invalid("size of the palette")
		}
		for i := range d.palette {
			color := r.Big24()
			d.palette[i] = sixBits(color&0x3F3F3F) | color>>4&0x0C0C0C
		}
	}
	if flags&hasBlocks == 0 {
		return d.show()
	}
	if r.Left() < typesSize {
		return nil, picture.Invalid("size of the packet")
	}
	types := bitio.NewLittleReader(r.Next(typesSize))
	for y := 0; y < tiertexHeight; y += tiertexBlock {
		for x := 0; x < tiertexWidth; x += tiertexBlock {
			dst, isCorrect := d.pixels[y*tiertexWidth+x:], true
			switch types.Bits(2) {
			case packed:
				isCorrect = readTiertexBlock(&r, dst)
			case plain:
				if isCorrect = r.Left() >= tiertexBlock*tiertexBlock; isCorrect {
					for i := range tiertexBlock {
						r.Read(dst[i*tiertexWidth:][:tiertexBlock])
					}
				}
			case change:
				for position := byte(0); position < 0x80 && isCorrect; {
					if isCorrect = r.Left() >= 2; isCorrect {
						position = r.Byte()
						dst[int(position>>3&7)*tiertexWidth+int(position&7)] = r.Byte()
					}
				}
			}
			if !isCorrect {
				return nil, picture.Invalid("block")
			}
		}
	}
	return d.show()
}

// readTiertexBlock reads a block with a palette or with runs of equal pixels. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - dst: the pixels, from the first one of the block.
func readTiertexBlock(r *bitio.Bytes, dst []byte) bool {
	const (
		isRuns = 0x80
		types  = 3
		rows   = 1
		column = 2
	)
	if r.Left() == 0 {
		return false
	}
	code := r.Byte()
	if code&isRuns != 0 {
		var block [tiertexBlock * tiertexBlock]byte
		kind := code & types
		if kind != rows && kind != column {
			return true
		}
		if !readTiertexRuns(r, block[:]) {
			return false
		}
		for i, v := range block {
			x, y := i%tiertexBlock, i/tiertexBlock
			if kind == column {
				x, y = y, x
			}
			dst[y*tiertexWidth+x] = v
		}
		return true
	}
	count := int(code)
	size := max(bits.Len(uint(count-1)), 1) // The number of bits for each pixel.
	if count == 0 || r.Left() < count+size*tiertexBlock {
		return false
	}
	// A pixel can refer to a color after the end of the palette. Then its color comes from the data after the palette.
	var colors [128]byte
	copy(colors[:], r.Rest())
	r.Skip(count)
	numbers := bitio.NewLittleReader(r.Next(size * tiertexBlock))
	for y := range tiertexBlock {
		for x := range tiertexBlock {
			dst[y*tiertexWidth+x] = colors[numbers.Bits(size)]
		}
	}
	return true
}

// readTiertexRuns reads pixels, or runs of equal pixels. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data. The numbers of pixels are first. A negative number shows a run.
//   - dst: the pixels.
func readTiertexRuns(r *bitio.Bytes, dst []byte) bool {
	const numberSize = 4 // The number of bits.
	numbers := bitio.NewLittleReader(r.Rest())
	var counts [64]int
	total, used := 0, 0
	for ; used < len(counts) && total < len(dst); used++ {
		if used*numberSize+numberSize > 8*r.Left() {
			return false
		}
		counts[used] = int(int8(numbers.Bits(numberSize)<<4) >> 4)
		total += abs(counts[used])
	}
	r.Skip((used*numberSize + 7) / 8)
	for _, count := range counts[:used] {
		if count < 0 {
			if r.Left() == 0 {
				return false
			}
			count = min(-count, len(dst))
			fill(dst[:count], r.Byte())
		} else {
			if r.Left() < count {
				return false
			}
			copy(dst, r.Next(count))
			count = min(count, len(dst))
		}
		dst = dst[count:]
	}
	return len(dst) == 0
}

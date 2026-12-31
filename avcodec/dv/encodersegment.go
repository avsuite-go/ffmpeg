// Encoder for the video segments of DV
// Copyright (c) 2002 Fabrice Bellard
// Copyright (c) 2004 Roman Shaposhnik
// Copyright (c) 2006 Daniel Maas <dmaas@maasdigital.com>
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

// Ported to Go from libavcodec/dvenc.c in FFmpeg 9.1.

package dv

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// segmentWriter encodes a video segment.
type segmentWriter struct {
	*coder
	frame      *avutil.Frame
	blocks     [segmentSize * mostBlocks]codedBlock // The blocks of all macroblocks, without a space between them.
	quantizers [segmentSize]int
}

// list returns the blocks of a macroblock.
//
// Parameters:
//   - m: the number of the macroblock.
func (w *segmentWriter) list(m int) []codedBlock {
	n := w.profile.Blocks
	return w.blocks[m*n:][:n]
}

// encode encodes a video segment.
//
// Parameters:
//   - data: gets the frame.
//   - s: the segment.
func (w *segmentWriter) encode(data []byte, s *segment) {
	for m, place := range s.places {
		if w.profile.Height == 720 && data[1]&0x0c == 0 {
			place = place.inSecondHalf()
		}
		w.load(m, place)
	}
	if w.profile.isHD() {
		w.quantizeHigh()
	} else {
		w.quantize()
	}
	w.write(data[s.offset*blockSize:][:segmentSize*blockSize])
}

// load transforms the pixels of a macroblock.
//
// Parameters:
//   - m: the number of the macroblock.
//   - place: its position.
func (w *segmentWriter) load(m int, place position) {
	const pixels = 8 // The width and the height of a block.
	p, f, list := w.profile, w.frame, w.list(m)
	is411 := p.Format == avutil.PixelFormatYUV411P
	isRight411 := is411 && place.x >= 88 // The macroblock has two rows of blocks, and not one.

	stride := f.Linesize[0]
	src := f.Data[0][(place.y*stride+place.x)*pixels:]
	hasFields := p.Height == 1080 && place.y < lastRow1080 && w.prefersFields(src, stride)
	// below returns the distance to the second row of blocks. In a macroblock with fields, that row has the second field.
	below := func(stride int) int {
		if hasFields {
			return stride
		}
		return stride * pixels
	}
	if p.Format == avutil.PixelFormatYUV422P && !p.isHD() {
		w.loadBlock(&list[0], src, stride, false, 0)
		w.loadEmpty(&list[1])
		w.loadBlock(&list[2], src[pixels:], stride, false, 0)
		w.loadEmpty(&list[3])
	} else {
		second := 2 * pixels
		if p.Format == avutil.PixelFormatYUV420P || isRight411 || p.isHD() && place.y != lastRow1080 {
			second = below(stride)
		}
		for i, at := range [4]int{0, pixels, second, second + pixels} {
			w.loadBlock(&list[i], src[at:], stride, hasFields, 0)
		}
	}

	x, y := place.x>>1, place.y
	if is411 {
		x = place.x >> 2
	} else if p.Format == avutil.PixelFormatYUV420P {
		y >>= 1
	}
	count := (p.Blocks - 4) / 2
	for i, plane := range [2]int{2, 1} {
		stride := f.Linesize[plane]
		src, group := f.Data[plane][(y*stride+x)*pixels:], list[4+i*count:]
		if isRight411 {
			var joined [pixels * pixels]byte
			joinRight411(&joined, src, stride)
			src, stride = joined[:], pixels
		}
		w.loadBlock(&group[0], src, stride, hasFields, 1)
		if count == 2 {
			second := pixels
			if place.y != lastRow1080 {
				second = below(stride)
			}
			w.loadBlock(&group[1], src[second:], stride, hasFields, 1)
		}
	}
}

// joinRight411 makes a chroma block at the right side of a picture with 4:1:1 sampling. It is the opposite of [writeRight411].
//
// Parameters:
//   - block: gets the pixels.
//   - src: the pixels of the picture.
//   - stride: the distance between two rows of the picture.
func joinRight411(block *[64]byte, src []byte, stride int) {
	const size, half = 8, 4
	for y := range size {
		row := block[y*size:][:size]
		copy(row[:half], src[y*stride:])
		copy(row[half:], src[(y+size)*stride:])
	}
}

// prefersFields tells if the transform for fields is better for a block.
//
// Parameters:
//   - src: the pixels.
//   - stride: the distance between two rows.
func (w *segmentWriter) prefersFields(src []byte, stride int) bool {
	const size, preference = 8, 400
	if w.compare == nil {
		return false
	}
	whole := w.compare(src, stride, size, size) - preference
	return whole > 0 && whole > w.compare(src, 2*stride, size, size/2)+w.compare(src[stride:], 2*stride, size, size/2)
}

// loadBlock transforms a block.
//
// Parameters:
//   - b: gets the coefficients.
//   - src: the pixels.
//   - stride: the distance between two rows.
//   - hasFields: true if the block has only the rows of one field. This is possible only with high resolution.
//   - part: 0 for luma and 1 for chroma.
func (w *segmentWriter) loadBlock(b *codedBlock, src []byte, stride int, hasFields bool, part int) {
	var values blocks.Block
	if w.profile.isHD() {
		b.hasFields = hasFields
		if hasFields {
			stride *= 2
		}
		blocks.Read.Best(&values, src, stride)
		blocks.Forward.Best(&values)
		b.prepareHigh(&values, w.weights[part])
		return
	}
	blocks.Read.Best(&values, src, stride)
	if b.hasFields = w.prefersFields(src, stride); b.hasFields {
		blocks.ForwardFields(&values)
	} else {
		blocks.Forward.Best(&values)
	}
	b.prepare(&values, w.deadZone, w.codes, part)
}

// loadEmpty makes a block without pixels.
//
// Parameters:
//   - b: the block.
func (w *segmentWriter) loadEmpty(b *codedBlock) {
	b.hasFields = false
	b.prepare(new(blocks.Block), w.deadZone, w.codes, 0)
}

// cell collects the bits of a part of a macroblock that has at most 128 bits.
type cell struct {
	high, low  uint64 // The first bit is the highest one.
	used, size int    // The numbers of bits.
}

// add writes the lowest bits of a number. The number must not have other bits.
//
// Parameters:
//   - n: the number of bits. The cell must have space for them.
//   - v: the number.
func (c *cell) add(n int, v uint32) {
	c.used += n
	if c.used <= 64 {
		c.high |= uint64(v) << uint(64-c.used)
		return
	}
	c.high |= uint64(v) >> uint(c.used-64)
	c.low |= uint64(v) << uint(128-c.used)
}

// store writes the bytes of the cell. The bytes that are not used contain only ones.
//
// Parameters:
//   - to: gets the bytes.
func (c *cell) store(to []byte) {
	const all = ^uint64(0)
	if used := uint(c.used+7) &^ 7; used <= 64 {
		c.high |= all >> used
		c.low = all
	} else {
		c.low |= all >> (used - 64)
	}
	var whole [16]byte
	binary.BigEndian.PutUint64(whole[:], c.high)
	binary.BigEndian.PutUint64(whole[8:], c.low)
	copy(to, whole[:])
}

// write writes the data of the segment. Each block uses its own cell first. Then it uses the free space of the other blocks in the
// macroblock, and at last the free space of the segment.
//
// Parameters:
//   - data: gets the macroblocks.
func (w *segmentWriter) write(data []byte) {
	const header = 4
	var cells [segmentSize * mostBlocks]cell
	n, isHD := w.profile.Blocks, w.profile.isHD()
	for m := range segmentSize {
		data[m*blockSize+header-1] = byte(w.quantizers[m])
		list, own := w.list(m), cells[m*n:][:n]
		for i := range list {
			b, c := &list[i], &own[i]
			c.size = w.profile.BlockBits[i]
			c.add(9, uint32((int(b.levels[0])>>3-1024+2)>>2)&0x1ff)
			mode := uint32(0)
			if b.hasFields || isHD && i != 0 {
				mode = 1
			}
			c.add(3, mode<<2|uint32(b.class))
			b.write(own[i:][:1], w.codes)
		}
		fill(list, own, w.codes)
	}
	fill(w.blocks[:segmentSize*n], cells[:segmentSize*n], w.codes)
	for m := range segmentSize {
		to := data[m*blockSize+header:][:blockSize-header]
		for i := range n {
			c := &cells[m*n+i]
			c.store(to[:c.size/8])
			to = to[c.size/8:]
		}
	}
}

// fill writes the remaining bits of blocks into the free space of cells.
//
// Parameters:
//   - list: the blocks.
//   - cells: the cells.
//   - codes: the codes for the coefficients.
func fill(list []codedBlock, cells []cell, codes *levelCodes) {
	for i := range list {
		if b := &list[i]; b.pendingSize != 0 {
			cells = cells[b.write(cells, codes):]
		}
	}
}

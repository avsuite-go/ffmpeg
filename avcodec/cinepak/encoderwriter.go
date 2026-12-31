// Cinepak encoder
// Copyright (c) 2011 Tomas Härdin
// Copyright (c) 2013, 2014 Rl, Aetey Global Technologies AB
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

// Ported to Go from libavcodec/cinepakenc.c in FFmpeg 9.1.

package cinepak

import (
	"encoding/binary"
	"slices"
)

// The types of the chunks in a strip. A codebook for gray pictures has a different type.
const (
	detailedChunk = 0x20
	coarseChunk   = 0x22
	grayBook      = 0x04
	blockChunk    = 0x30 // The chunk has blocks with the layout [twoBooks].
	changedChunk  = 0x31 // The chunk has blocks with the layout [withoutEqual].
	coarseBlocks  = 0x32 // The chunk has blocks with the layout [onlyCoarse].
)

// writeStrip writes a strip to the field with this name.
//
// Parameters:
//   - list: the blocks.
//   - kind: the layout.
//   - height: the number of rows.
func (c *coder) writeStrip(list []block, kind layout, height int) {
	c.strip = append(c.strip[:0], make([]byte, stripSize)...)
	// Old decoders need the two codebooks in this sequence, and also if they are empty.
	c.writeBook(&c.detailed, detailedChunk)
	c.writeBook(&c.coarse, coarseChunk)
	start := c.startChunk([layouts]byte{coarseBlocks, blockChunk, changedChunk}[kind])
	w := flagWriter{data: c.strip}
	for i := range list {
		b := &list[i]
		if kind == withoutEqual {
			w.add(b.method != useSkip)
		}
		if kind != onlyCoarse && b.method != useSkip {
			w.add(b.method == useDetailed)
		}
		switch b.method {
		case useCoarse:
			w.data = append(w.data, b.coarse)
		case useDetailed:
			w.data = append(w.data, b.detailed[:]...)
		}
	}
	c.strip = w.data
	c.endChunk(start)
	c.endChunk(0)
	binary.BigEndian.PutUint16(c.strip[8:], uint16(height)) // The position is relative to the end of the strip before this one.
	binary.BigEndian.PutUint16(c.strip[10:], uint16(c.width))
}

// startChunk writes the header of a chunk, and returns its position.
//
// Parameters:
//   - kind: the type of the chunk.
func (c *coder) startChunk(kind byte) (start int) {
	c.strip = append(c.strip, kind, 0, 0, 0)
	return len(c.strip) - 4
}

// endChunk writes the size of a chunk to its header.
//
// Parameters:
//   - start: the position of the header.
func (c *coder) endChunk(start int) {
	size := len(c.strip) - start
	c.strip[start+1], c.strip[start+2], c.strip[start+3] = byte(size>>16), byte(size>>8), byte(size)
}

// writeBook writes a codebook.
//
// Parameters:
//   - b: the codebook.
//   - kind: the type of the chunk for a picture with colors.
func (c *coder) writeBook(b *book, kind byte) {
	if b.count == 0 && c.skipsEmpty {
		return
	}
	if c.values < mostValues {
		kind |= grayBook
	}
	start := c.startChunk(kind)
	c.strip = slices.Grow(c.strip, b.count*c.values)
	for _, g := range b.groups[:b.count] {
		g[4] ^= 0x80 // The color differences have a sign.
		g[5] ^= 0x80
		c.strip = append(c.strip, g[:c.values]...)
	}
	c.endChunk(start)
}

// flagWriter mixes single bits and bytes. A group of 32 bits comes directly before the bytes that need the first of these bits.
type flagWriter struct {
	data  []byte
	at    int // The position of the bits.
	count int // The number of bits at this position.
}

// add writes a bit.
//
// Parameters:
//   - isSet: the bit.
func (w *flagWriter) add(isSet bool) {
	const most = 32
	if w.count%most == 0 {
		w.at, w.count = len(w.data), 0
		w.data = append(w.data, 0, 0, 0, 0)
	}
	if isSet {
		w.data[w.at+w.count/8] |= 0x80 >> (w.count % 8)
	}
	w.count++
}

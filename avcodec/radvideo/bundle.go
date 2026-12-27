// Values of the Bink video decoder
// Copyright (c) 2009 Konstantin Shishkov
// Copyright (C) 2011 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/bink.c in FFmpeg 9.1.

package radvideo

import (
	"math/bits"
	"sync"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// The kinds of values in a picture. The values of one kind come together, in a bundle for each row of blocks.
const (
	blockTypes = iota
	largeTypes // The types of the blocks with 16x16 pixels.
	blockColors
	patterns
	moveX
	moveY
	intraDC
	interDC
	runLengths

	// These kinds occur only in the version b.
	intraFactor
	interFactor
	residueCount

	kinds
)

// regions is the number of regions in the memory for the bundles.
const regions = 10

// trees returns the 16 Huffman trees.
var trees = sync.OnceValue(func() (trees [16]*bitio.VLC) {
	for i := range trees {
		tree, err := bitio.NewLittleVLC(int(treeLengths[i][15]), bitio.Codes(treeLengths[i][:], treeBits[i][:]))
		if err != nil {
			panic(err)
		}
		trees[i] = tree
	}
	return trees
})

// nibbles is a code for values with 4 bits.
type nibbles struct {
	codes   *bitio.VLC
	symbols [16]byte
}

// next reads a value.
//
// Parameters:
//   - r: the data.
func (n *nibbles) next(r *bitio.LittleReader) byte { return n.symbols[r.VLC(n.codes)&15] }

// read reads the number of the tree and the sequence of the symbols. It returns false if there are no more data.
//
// Parameters:
//   - r: the data.
func (n *nibbles) read(r *bitio.LittleReader) bool {
	if r.Left() < 4 {
		return false
	}
	number := r.Bits(4)
	n.codes = trees()[number]
	for i := range n.symbols {
		n.symbols[i] = byte(i)
	}
	if number == 0 {
		return true
	}
	if r.Flag() {
		// Some symbols come first, and the others follow in ascending order.
		var isUsed [16]bool
		count := int(r.Bits(3)) + 1
		for i := range count {
			n.symbols[i] = byte(r.Bits(4))
			isUsed[n.symbols[i]] = true
		}
		for i := 0; i < 16 && count < 16; i++ {
			if !isUsed[i] {
				n.symbols[count] = byte(i)
				count++
			}
		}
		return true
	}
	// The data has the steps of a merge sort.
	for size, last := 1, 1<<r.Bits(2); size <= last; size *= 2 {
		old := n.symbols
		for start := 0; start < 16; start += 2 * size {
			merge(n.symbols[start:start+2*size], old[start:start+size], old[start+size:start+2*size], r)
		}
	}
	return true
}

// merge connects two lists. For each symbol, a bit selects the list.
//
// Parameters:
//   - dst: the result.
//   - a, b: the lists.
//   - r: the data.
func merge(dst, a, b []byte, r *bitio.LittleReader) {
	for i := range dst {
		if len(b) == 0 || len(a) > 0 && !r.Flag() {
			dst[i], a = a[0], a[1:]
		} else {
			dst[i], b = b[0], b[1:]
		}
	}
}

// bundle has the values of one kind. The decoder reads the values for a row of blocks when it needs them.
type bundle struct {
	nibbles
	size          int  // The number of bits in the count of the values.
	start, end    int  // The region in the memory.
	written, read int  // The positions of the next values.
	isComplete    bool // There are no more values.
}

// bundles has all values of a plane.
type bundles struct {
	*bitio.LittleReader
	memory []byte // The old values stay here, because damaged pictures can use them.
	all    [kinds]bundle
	high   [16]nibbles // The codes for the high bits of a color. The last high bits select one of them.
	last   byte        // The last high bits of a color.
}

// newBundles makes the memory for the values.
//
// Parameters:
//   - blocks: the number of blocks in a plane.
//   - sequence: the kinds in the sequence of their regions.
func newBundles(blocks int, sequence []int) *bundles {
	size := 64 * blocks
	b := &bundles{memory: make([]byte, regions*size)}
	for i, kind := range sequence {
		b.all[kind].start, b.all[kind].end = i*size, (i+1)*size
	}
	return b
}

// reset starts a plane.
func (b *bundle) reset() { b.written, b.read, b.isComplete = b.start, b.start, false }

// value returns the next value with 8 bits.
//
// Parameters:
//   - kind: the kind of the value.
func (b *bundles) value(kind int) byte {
	s := &b.all[kind]
	at := s.read
	s.read++
	if at >= len(b.memory) {
		return 0
	}
	return b.memory[at]
}

// wideValue returns the next value with 16 bits.
//
// Parameters:
//   - kind: the kind of the value.
func (b *bundles) wideValue(kind int) int32 {
	low := b.value(kind)
	return int32(int16(uint16(b.value(kind))<<8 | uint16(low)))
}

// colors returns the pixels of a block.
func (b *bundles) colors() (pixels [64]byte) {
	s := &b.all[blockColors]
	copy(pixels[:], b.memory[min(s.read, len(b.memory)):])
	s.read += len(pixels)
	return pixels
}

// setSizes calculates the sizes of the counts from the size of a plane. It does not apply to the version b.
//
// Parameters:
//   - width: the number of columns.
//   - blocks: the number of blocks in a row.
func (b *bundles) setSizes(width, blocks int) {
	const base = 511
	inRow := bits.Len(uint((width+7)>>3 + base))
	for kind := range runLengths {
		b.all[kind].size = inRow
	}
	b.all[largeTypes].size = bits.Len(uint((width+7)&^7>>4 + base))
	b.all[blockColors].size = bits.Len(uint(blocks*64 + base))
	b.all[patterns].size = bits.Len(uint(blocks*8 + base))
	b.all[runLengths].size = bits.Len(uint(blocks*48 + base))
}

// start reads the codes for a plane. It returns false if there are no more data.
func (b *bundles) start() bool {
	for kind := blockTypes; kind <= runLengths; kind++ {
		if kind == blockColors {
			for i := range b.high {
				if !b.high[i].read(b.LittleReader) {
					return false
				}
			}
			b.last = 0
		}
		if kind != intraDC && kind != interDC && !b.all[kind].nibbles.read(b.LittleReader) {
			return false
		}
		b.all[kind].reset()
	}
	return true
}

// readRow reads the values for a row of blocks. It returns false if the data is not correct.
//
// Parameters:
//   - version: the version of the format.
func (b *bundles) readRow(version byte) bool {
	for kind := blockTypes; kind <= runLengths; kind++ {
		s := &b.all[kind]
		if s.isComplete || s.written > s.read {
			continue
		}
		count := int(b.Bits(s.size))
		if count != 0 && version == 'k' && kind <= largeTypes {
			count ^= 0xBB
		}
		if count == 0 {
			s.isComplete = true
			continue
		}
		if kind == intraDC || kind == interDC {
			if !b.readDCs(s, count, kind == interDC) {
				return false
			}
			continue
		}
		if count > s.end-s.written {
			return false
		}
		dst := b.memory[s.written:][:count]
		s.written += count
		if !b.readValues(dst, s, kind, version) {
			return false
		}
	}
	return true
}

// readValues reads values with 8 bits. It returns false if the data is not correct.
//
// Parameters:
//   - dst: the values.
//   - s: the bundle.
//   - kind: the kind of the values.
//   - version: the version of the format.
func (b *bundles) readValues(dst []byte, s *bundle, kind int, version byte) bool {
	r := b.LittleReader
	if kind == patterns {
		for i := range dst {
			if r.Left() < 2 {
				return false
			}
			low := s.next(r)
			dst[i] = low | s.next(r)<<4
		}
		return true
	}
	if r.Left() < 1 {
		return false
	}
	isEqual := r.Flag()
	next := func() byte { return s.next(r) }
	switch kind {
	case blockTypes, largeTypes:
		if !isEqual {
			return readTypes(dst, s, r)
		}
		next = func() byte { return byte(r.Bits(4)) }
	case blockColors:
		if !isEqual {
			for i := range dst {
				if r.Left() < 2 {
					return false
				}
				dst[i] = b.readColor(s, version)
			}
			return true
		}
		next = func() byte { return b.readColor(s, version) }
	case moveX, moveY:
		next = func() (v byte) {
			if isEqual {
				v = byte(r.Bits(4))
			} else {
				v = s.next(r)
			}
			if v != 0 && r.Flag() {
				v = -v
			}
			return v
		}
	case runLengths:
		if isEqual {
			next = func() byte { return byte(r.Bits(4)) }
		}
	}
	if isEqual {
		fill(dst, next())
		return true
	}
	for i := range dst {
		dst[i] = next()
	}
	return true
}

// fill sets all bytes to one value.
//
// Parameters:
//   - dst: the bytes.
//   - v: the value.
func fill(dst []byte, v byte) {
	for i := range dst {
		dst[i] = v
	}
}

// readTypes reads the types of blocks, with runs of equal types. It returns false if a run is too long.
//
// Parameters:
//   - dst: the types.
//   - s: the bundle.
//   - r: the data.
func readTypes(dst []byte, s *bundle, r *bitio.LittleReader) bool {
	const firstRun = 12
	last := byte(0)
	for i := 0; i < len(dst); {
		v := s.next(r)
		if v < firstRun {
			dst[i], last = v, v
			i++
			continue
		}
		run := [4]int{4, 8, 12, 32}[v-firstRun]
		if run > len(dst)-i {
			return false
		}
		fill(dst[i:i+run], last)
		i += run
	}
	return true
}

// readColor reads a color.
//
// Parameters:
//   - s: the bundle.
//   - version: the version of the format.
func (b *bundles) readColor(s *bundle, version byte) byte {
	b.last = b.high[b.last].next(b.LittleReader)
	v := b.last<<4 | s.next(b.LittleReader)
	if version < 'i' {
		// The old versions have a sign and 7 bits.
		if v&0x80 != 0 {
			return -(v & 0x7F) + 0x80
		}
		v += 0x80
	}
	return v
}

// readDCs reads values with 16 bits. They are differences from the value before. It returns false if the data is not correct.
//
// Parameters:
//   - s: the bundle.
//   - count: the number of values.
//   - isSigned: the first value has a sign.
func (b *bundles) readDCs(s *bundle, count int, isSigned bool) bool {
	const (
		firstSize = 11
		group     = 8 // The number of values with the same number of bits.
	)
	r := b.LittleReader
	size := firstSize
	if isSigned {
		size--
	}
	if r.Left() < size {
		return false
	}
	v := int32(r.Bits(size))
	if isSigned && v != 0 && r.Flag() {
		v = -v
	}
	at := s.written
	put := func() {
		b.memory[at], b.memory[at+1] = byte(v), byte(v>>8)
		at += 2
	}
	if s.end-at < 2 {
		return false
	}
	put()
	for left := count - 1; left > 0; left -= group {
		inGroup := min(left, group)
		if (s.end-at)/2 < inGroup {
			return false
		}
		size := int(r.Bits(4))
		for range inGroup {
			if size != 0 {
				change := int32(r.Bits(size))
				if change != 0 && r.Flag() {
					change = -change
				}
				v += change
			}
			put()
			if v != int32(int16(v)) {
				return false
			}
		}
	}
	s.written = at
	return true
}

// readOldRow reads the values for a row of blocks in the version b. The values have a constant number of bits. It returns false if there
// are too many values.
func (b *bundles) readOldRow() bool {
	for _, v := range oldValues {
		s := &b.all[v.kind]
		if s.isComplete || s.written > s.read {
			continue
		}
		count := int(b.Bits(13))
		if count == 0 {
			s.isComplete = true
			continue
		}
		width := 1
		if v.bits > 8 {
			width = 2
		}
		if count*width > s.end-s.written {
			return false
		}
		offset := 0
		if v.isSigned {
			offset = 1 << (v.bits - 1)
		}
		for range count {
			value := int(b.Bits(v.bits)) - offset
			b.memory[s.written] = byte(value)
			if width == 2 {
				b.memory[s.written+1] = byte(value >> 8)
			}
			s.written += width
		}
	}
	return true
}

// oldValues has the kinds of the version b.
var oldValues = [regions]struct {
	kind, bits int
	isSigned   bool
}{
	{blockTypes, 4, false}, {blockColors, 8, false}, {patterns, 8, false}, {moveX, 5, true}, {moveY, 5, true}, {intraDC, 11, false},
	{interDC, 11, true}, {intraFactor, 4, false}, {interFactor, 4, false}, {residueCount, 7, false},
}
